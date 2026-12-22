package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/schedule"
	"myacademia/internal/vault"
)

// maxToolItems keeps a query_schedule result well under a page.
const maxToolItems = 150

func (s *Server) addScheduleTools(srv *mcp.Server, readOnly bool) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "query_schedule",
		Title:       "Query schedule",
		Description: "Schedule and deadlines from every Schedule.md: items with course, title, due date and time, start date, the day done and grade weight, filtered by due dates, course or status. Also gives each schedule's hash for edits, and with courses each course's links, grade weight rows and notes.",
		Annotations: readHints,
	}, s.toolQuerySchedule)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "schedule_changes",
		Title:       "Schedule changes",
		Description: "Schedule changes a sync target such as google-calendar has not seen yet: items added, changed or removed since it last synced, with the calendar event each maps to. A target that never synced gets every item. See the schedule-and-calendar skill.",
		Annotations: readHints,
	}, s.toolScheduleChanges)
	if readOnly {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "add_schedule_item",
		Title:       "Add schedule item",
		Description: "Schedule: add a deadline to a course in Schedule.md, in date order, as a task line. Give weight, a row of the course's weights, when it counts toward the grade. Needs baseHash, the schedule's hash from query_schedule.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, s.toolAddItem)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "update_schedule_item",
		Title:       "Update schedule item",
		Description: "Schedule: change or complete a deadline by editing its line in Schedule.md in place: title, due date, time, start date, weight row, or done. Needs the item's id and baseHash, the schedule's hash from query_schedule.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)},
	}, s.toolUpdateItem)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "record_schedule_sync",
		Title:       "Record schedule sync",
		Description: "Schedule sync: record that a target such as google-calendar is up to date to the cursor schedule_changes gave, and which calendar event each item maps to.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, s.toolRecordSync)
}

type queryScheduleIn struct {
	From    string `json:"from,omitempty" jsonschema:"first due date to include, YYYY-MM-DD"`
	To      string `json:"to,omitempty" jsonschema:"last due date to include, YYYY-MM-DD"`
	Course  string `json:"course,omitempty" jsonschema:"a course code, such as CS451"`
	Status  string `json:"status,omitempty" jsonschema:"open (not done), done, or all (the default)"`
	Courses bool   `json:"courses,omitempty" jsonschema:"also return each course's links, grade weight rows and notes"`
}

type changesIn struct {
	Target string `json:"target" jsonschema:"the sync target, such as google-calendar"`
}

type addItemIn struct {
	Path     string `json:"path,omitempty" jsonschema:"the Schedule.md, such as Fall 2026/Schedule.md. Leave out if only one schedule has the course"`
	Course   string `json:"course" jsonschema:"the code of the course to add it to, such as CS451"`
	Title    string `json:"title" jsonschema:"what is due, such as A6 Streaming"`
	Due      string `json:"due,omitempty" jsonschema:"due date, YYYY-MM-DD"`
	Time     string `json:"time,omitempty" jsonschema:"time of day it is due, such as 16:00"`
	Start    string `json:"start,omitempty" jsonschema:"start date, YYYY-MM-DD"`
	Weight   string `json:"weight,omitempty" jsonschema:"the course's weight row it counts toward, such as Assignments, as query_schedule with courses lists them"`
	BaseHash string `json:"baseHash" jsonschema:"the schedule's hash from query_schedule"`
}

type updateItemIn struct {
	ID       string  `json:"id" jsonschema:"the item's id from query_schedule"`
	BaseHash string  `json:"baseHash" jsonschema:"the schedule's hash from query_schedule"`
	Title    *string `json:"title,omitempty" jsonschema:"new title"`
	Due      *string `json:"due,omitempty" jsonschema:"new due date, YYYY-MM-DD, or empty to remove it"`
	Time     *string `json:"time,omitempty" jsonschema:"new time of day, such as 16:00, or empty to remove it"`
	Start    *string `json:"start,omitempty" jsonschema:"new start date, YYYY-MM-DD, or empty to remove it"`
	Weight   *string `json:"weight,omitempty" jsonschema:"the course's weight row it counts toward, or empty to remove it"`
	Done     *bool   `json:"done,omitempty" jsonschema:"true to tick it off, false to reopen it"`
	DoneDate string  `json:"doneDate,omitempty" jsonschema:"the day it was done, YYYY-MM-DD. Defaults to today"`
}

type recordSyncIn struct {
	Target string            `json:"target" jsonschema:"the sync target, such as google-calendar"`
	Cursor int64             `json:"cursor" jsonschema:"the cursor schedule_changes gave"`
	Events map[string]string `json:"events,omitempty" jsonschema:"item id to the calendar event id you created or updated for it. Empty string for an item whose event you deleted"`
}

type fileRef struct {
	Path    string            `json:"path"`
	Hash    string            `json:"hash"`
	Courses []schedule.Course `json:"courses,omitempty"`
}

// itemOut is an item less what is empty or said elsewhere in the result.
type itemOut struct {
	ID     string `json:"id"`
	Path   string `json:"path,omitempty"` // with several schedules
	Course string `json:"course,omitempty"`
	Title  string `json:"title"`
	Due    string `json:"due,omitempty"`
	Time   string `json:"time,omitempty"`
	Start  string `json:"start,omitempty"`
	Done   string `json:"done,omitempty"`   // the day, or yes
	Weight string `json:"weight,omitempty"` // the row and its share
}

func outItem(it schedule.Item) itemOut {
	out := itemOut{ID: it.ID, Course: it.Course, Title: it.Title, Due: it.Due, Time: it.Time, Start: it.Start, Weight: cmp.Or(it.WeightRow, it.Weight)}
	if it.WeightRow != "" && it.Weight != "" {
		out.Weight += ", " + it.Weight
	}
	if it.Done {
		out.Done = cmp.Or(it.DoneDate, "yes")
	}
	return out
}

func (s *Server) toolQuerySchedule(ctx context.Context, _ *mcp.CallToolRequest, in queryScheduleIn) (*mcp.CallToolResult, any, error) {
	snap, err := s.schedule.Query(ctx, schedule.Filter{From: in.From, To: in.To, Course: in.Course, Status: in.Status})
	if err != nil {
		return nil, nil, s.toolError("query_schedule", err)
	}
	files := make([]fileRef, len(snap.Schedules))
	var codes []string
	for i, f := range snap.Schedules {
		files[i] = fileRef{Path: f.Path, Hash: vault.ShortHash(f.Hash)}
		if in.Courses {
			files[i].Courses = f.Courses
		}
		for _, c := range f.Courses {
			if !slices.Contains(codes, c.Code) {
				codes = append(codes, c.Code)
			}
		}
	}
	items := []itemOut{}
	for _, it := range snap.Items[:min(len(snap.Items), maxToolItems)] {
		o := outItem(it)
		if len(files) > 1 {
			o.Path = it.Path
		}
		items = append(items, o)
	}
	out := map[string]any{"today": time.Now().Format("2006-01-02"), "schedules": files, "items": items}
	known := slices.ContainsFunc(codes, func(c string) bool { return strings.EqualFold(c, strings.TrimSpace(in.Course)) })
	switch more := len(snap.Items) - len(items); {
	case more > 0:
		out["note"] = fmt.Sprintf("%d more items not shown. Narrow the query with from, to, course or status", more)
	case len(files) == 0:
		out["note"] = "there is no Schedule.md in the vault yet. The schedule-and-calendar skill says how to start one"
	case len(items) == 0 && in.Course != "" && !known:
		out["note"] = "no schedule has that course. The courses are " + strings.Join(codes, ", ")
	}
	return jsonResult(out), nil, nil
}

func (s *Server) toolScheduleChanges(ctx context.Context, _ *mcp.CallToolRequest, in changesIn) (*mcp.CallToolResult, any, error) {
	feed, err := s.schedule.Changes(ctx, in.Target)
	if err != nil {
		return nil, nil, s.toolError("schedule_changes", err)
	}
	next := "Nothing to do: the target is up to date."
	if len(feed.Changes) > 0 {
		next = "Make these changes in the calendar, then call record_schedule_sync with this cursor and, for each item, the event id you created or updated (\"\" for one whose event you deleted)."
	}
	return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(feed), &mcp.TextContent{Text: next}}}, nil, nil
}

func (s *Server) toolAddItem(ctx context.Context, req *mcp.CallToolRequest, in addItemIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	it, file, err := s.addItem(ctx, actor, in.Path, in.Course, schedule.NewItem{Title: in.Title, Due: in.Due, Time: in.Time, Start: in.Start, Weight: in.Weight}, in.BaseHash)
	if errors.Is(err, vault.ErrNotFound) {
		return nil, nil, errors.New("not_found: there is no schedule at that path. The schedule-and-calendar skill says how to start one")
	}
	if err != nil {
		return nil, nil, s.scheduleToolError("add_schedule_item", err)
	}
	return jsonResult(map[string]any{"item": outItem(it), "hash": vault.ShortHash(file.Hash)}), nil, nil
}

func (s *Server) toolUpdateItem(ctx context.Context, req *mcp.CallToolRequest, in updateItemIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	it, file, err := s.updateItem(ctx, actor, in.ID, schedule.Change{
		Title: in.Title, Due: in.Due, Time: in.Time, Start: in.Start, Weight: in.Weight, Done: in.Done, DoneDate: in.DoneDate,
	}, in.BaseHash)
	if err != nil {
		return nil, nil, s.scheduleToolError("update_schedule_item", err)
	}
	return jsonResult(map[string]any{"item": outItem(it), "hash": vault.ShortHash(file.Hash)}), nil, nil
}

func (s *Server) toolRecordSync(ctx context.Context, req *mcp.CallToolRequest, in recordSyncIn) (*mcp.CallToolResult, any, error) {
	if _, err := writer(req); err != nil {
		return nil, nil, err
	}
	t, err := s.schedule.Ack(ctx, in.Target, in.Cursor, in.Events)
	if err != nil {
		return nil, nil, s.toolError("record_schedule_sync", err)
	}
	return jsonResult(t), nil, nil
}

// scheduleToolError says how to recover from a conflict on the schedule.
func (s *Server) scheduleToolError(tool string, err error) error {
	err = s.toolError(tool, err)
	if strings.HasPrefix(err.Error(), "conflict:") {
		return fmt.Errorf("%s. Call query_schedule again for its hash and redo the change", strings.TrimSuffix(err.Error(), ". Read the file again and redo your change on its current text"))
	}
	return err
}

// staleNote tells a new full-access session which sync targets are behind.
func (s *Server) staleNote(ctx context.Context) string {
	ts, err := s.schedule.Targets(ctx)
	if err != nil {
		s.log.Error("sync targets", "route", "/mcp", "err", err.Error())
		return ""
	}
	var behind []string
	for _, t := range ts {
		if t.Pending > 0 {
			behind = append(behind, fmt.Sprintf("%s (%d)", t.Name, t.Pending))
		}
	}
	if len(behind) == 0 {
		return ""
	}
	return "\n\nCalendar: schedule changes not synced yet: " + strings.Join(behind, ", ") +
		". Load the schedule-and-calendar skill and offer the user a sync."
}

// connectMiddleware adds to the instructions a client gets when it
// connects: the sync targets that are behind, and the session open for its key.
func (s *Server) connectMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		note := func() string {
			n := s.staleNote(ctx)
			if extra := req.GetExtra(); extra != nil {
				if p, ok := principalFromToken(extra.TokenInfo); ok && !p.ReadOnly {
					n += s.sessionNote(ctx, p.Actor())
				}
			}
			return n
		}
		switch r := res.(type) {
		case *mcp.InitializeResult:
			if n := note(); n != "" {
				c := *r
				c.Instructions += n
				return &c, nil
			}
		case *mcp.DiscoverResult:
			if n := note(); n != "" {
				c := *r
				c.Instructions += n
				return &c, nil
			}
		}
		return res, err
	}
}
