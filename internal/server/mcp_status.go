package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/auth"
	"myacademia/internal/history"
	"myacademia/internal/schedule"
	"myacademia/internal/sessions"
)

// The status tool says what changed since the key was last here. Last here
// is the key's latest MCP connect (initialize or server/discover) before
// the current visit. Connects less than auth.VisitGap apart are one visit,
// so a client that reconnects mid-conversation keeps its window. Before a
// key's second visit, last here is when it was created. The key's own
// changes are left out.

// maxStatusFiles caps the changed files listed.
const maxStatusFiles = 50

func (s *Server) addStatusTool(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "status",
		Title:       "Status",
		Description: "Status: what changed in the vault since this key was last here, by the user, other keys or outside the app: files created, edited, moved or deleted. Also the open learning session and calendar sync targets that are behind.",
		Annotations: readHints,
	}, s.toolStatus)
}

type statusFile struct {
	Path   string    `json:"path"`
	Change string    `json:"change"`
	To     string    `json:"to,omitempty"`
	At     time.Time `json:"at"`
	Times  int       `json:"times"`
	By     []string  `json:"by"`
}

type statusOut struct {
	LastHere time.Time         `json:"lastHere"`
	Since    string            `json:"since"`
	Changes  int               `json:"changes"`
	Files    int               `json:"files"`
	ByActor  map[string]int    `json:"byActor"`
	Latest   []statusFile      `json:"latest"`
	Note     string            `json:"note,omitempty"`
	Session  *sessions.Session `json:"session,omitempty"`
	Calendar []schedule.Target `json:"calendar"`
}

func (s *Server) toolStatus(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	p, ok := principalFromRequest(req)
	if !ok {
		return nil, nil, errors.New("forbidden: status needs an API key")
	}
	since, first, err := s.keys.LastHere(ctx, p.KeyID)
	if err != nil {
		return nil, nil, s.toolError("status", err)
	}
	out := statusOut{Since: "your previous visit", Latest: []statusFile{}}
	if first {
		out.Since = "this key was created"
	}
	// The log keeps only so much.
	if oldest := time.Now().Add(-history.LogKeep); since.Before(oldest) {
		since, out.Since = oldest, "the start of the change log"
	}
	sum, err := s.history.Changes(ctx, since, p.Actor(), maxStatusFiles)
	if err != nil {
		return nil, nil, s.toolError("status", err)
	}
	out.LastHere, out.Changes, out.Files, out.ByActor = since, sum.Changes, sum.Files, sum.ByActor
	size := 0
	for _, c := range sum.Latest {
		if size += len(c.Path) + len(c.To) + 150; size > maxPageBytes/2 {
			break
		}
		out.Latest = append(out.Latest, statusFile{Path: c.Path, Change: changeWords(c), To: c.To, At: c.At, Times: c.Times, By: c.By})
	}
	if more := sum.Files - len(out.Latest); more > 0 {
		out.Note = fmt.Sprintf("%d more changed files not shown", more)
	}
	if out.Calendar, err = s.schedule.Targets(ctx); err != nil {
		return nil, nil, s.toolError("status", err)
	}

	var text strings.Builder
	when := fmt.Sprintf("%s (%s ago)", since.Local().Format("Mon 2 Jan 15:04 MST"), agoWords(time.Since(since)))
	if sum.Changes == 0 {
		fmt.Fprintf(&text, "Nothing in the vault changed since %s, %s, apart from your own changes.", out.Since, when)
	} else {
		fmt.Fprintf(&text, "Since %s, %s, others made %d changes to %d files: %s. Read a file again before you change it.",
			out.Since, when, sum.Changes, sum.Files, actorCounts(sum.ByActor))
	}
	if !p.ReadOnly {
		if id, err := s.learning.Current(ctx, p.Actor()); err == nil && id != "" {
			if d, err := s.learning.Get(ctx, id); err == nil {
				out.Session = &d.Session
			}
		}
		text.WriteString(s.staleNote(ctx))
		text.WriteString(s.sessionNote(ctx, p.Actor()))
	}
	return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(out), &mcp.TextContent{Text: text.String()}}}, nil, nil
}

// changeWords says what the latest change to a path was.
func changeWords(c history.FileChange) string {
	switch c.Op {
	case "create":
		return "created"
	case "write":
		return "edited"
	case "restore":
		return "restored"
	case "mkdir":
		return "created folder"
	case "move":
		return "moved"
	case "delete":
		if c.To == "" {
			return "deleted for good"
		}
		return "moved to the trash"
	case history.OpOutside:
		return "changed outside the app"
	}
	return c.Op
}

// actorCounts lists who made how many changes, most first.
func actorCounts(by map[string]int) string {
	actors := slices.SortedFunc(maps.Keys(by), func(a, b string) int {
		if by[a] != by[b] {
			return by[b] - by[a]
		}
		return strings.Compare(a, b)
	})
	parts := make([]string, len(actors))
	for i, a := range actors {
		parts[i] = fmt.Sprintf("%s %d", a, by[a])
	}
	return strings.Join(parts, ", ")
}

func principalFromRequest(req *mcp.CallToolRequest) (auth.Principal, bool) {
	if req.Extra == nil {
		return auth.Principal{}, false
	}
	return principalFromToken(req.Extra.TokenInfo)
}

// visitMiddleware records each MCP connect of a key, for the status tool.
func (s *Server) visitMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		switch res.(type) {
		case *mcp.InitializeResult, *mcp.DiscoverResult:
			if extra := req.GetExtra(); extra != nil {
				if p, ok := principalFromToken(extra.TokenInfo); ok {
					if err := s.keys.Connected(ctx, p.KeyID); err != nil {
						s.log.Error("record key connect", "route", "/mcp", "err", err.Error())
					}
				}
			}
		}
		return res, err
	}
}
