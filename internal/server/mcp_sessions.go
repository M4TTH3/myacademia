package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/sessions"
	"myacademia/internal/syntax"
	"myacademia/internal/vault"
)

// Learning sessions over MCP. The endpoint is stateless, so a session is
// open for a key (its actor), not for an MCP connection: open_session and
// resume_session set it, close_session ends it, and it lapses after
// sessions.IdleTimeout unused. The tools that read or change files record
// them in it.

const (
	maxToolSessions = 100
	maxToolFiles    = 100 // the most files of a session a result names
)

func (s *Server) addSessionTools(srv *mcp.Server, readOnly bool) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_sessions",
		Title:       "List sessions",
		Description: "Learning sessions: list them, most recent first, with course, parent, the last day used, recap path and how many points the recap keeps. Says which is open for your key. Filter by course or status.",
		Annotations: readHints,
	}, s.toolListSessions)
	if readOnly {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "open_session",
		Title:       "Open session",
		Description: "Learning session: start one when the conversation becomes a learning thread or the user asks. Creates its folder with a recap and a notes file, and from then on records every file you read or change in it. Load the session-recap and session-notes skills first.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, s.toolOpenSession)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "resume_session",
		Title:       "Resume session",
		Description: "Learning session: resume an existing one by its name, so the files you read or change are recorded in it again. Gives its recap, the questions in its notes with their numbers and lines, both files' hashes and the files it used.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, s.toolResumeSession)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "close_session",
		Title:       "Close session",
		Description: "Learning session: close the one open for your key (or one by name) when the user is done with the thread. Nothing more is recorded in it. It can be resumed later.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, s.toolCloseSession)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "set_aliases",
		Title:       "Set session aliases",
		Description: "Learning session aliases: show the session's files under names and folders you choose, such as Decks/Graphs deck. The real files never move. An empty alias shows a file under its own name again.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, s.toolSetAliases)
}

type listSessionsIn struct {
	Course string `json:"course,omitempty" jsonschema:"a course code, such as CS451"`
	Status string `json:"status,omitempty" jsonschema:"open, closed, or all (the default)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"most sessions, up to 100. Default 30"`
}

type openSessionIn struct {
	Title  string `json:"title" jsonschema:"a short title in the user's words, such as CS451 questions"`
	Course string `json:"course,omitempty" jsonschema:"the course code, such as CS451"`
	Parent string `json:"parent,omitempty" jsonschema:"the name of the session this one belongs under, such as the course's questions session"`
}

type nameIn struct {
	Name string `json:"name" jsonschema:"the session's title, as list_sessions shows it"`
}

type closeSessionIn struct {
	Name string `json:"name,omitempty" jsonschema:"the session to close. Leave out for the one open for your key"`
}

type aliasIn struct {
	Path  string `json:"path" jsonschema:"vault path of a file the session touched"`
	Alias string `json:"alias" jsonschema:"the name to show it under, with folders split by /, such as Decks/Graphs deck. Empty to use its own name"`
}

type setAliasesIn struct {
	Aliases []aliasIn `json:"aliases" jsonschema:"the files to name"`
	Session string    `json:"session,omitempty" jsonschema:"the session's name. Leave out for the one open for your key"`
}

func (s *Server) toolListSessions(ctx context.Context, req *mcp.CallToolRequest, in listSessionsIn) (*mcp.CallToolResult, any, error) {
	if in.Status != "" && in.Status != "all" && in.Status != sessions.StatusOpen && in.Status != sessions.StatusClosed {
		return nil, nil, errors.New("bad_request: status must be open, closed or all")
	}
	all, err := s.learning.List(ctx)
	if err != nil {
		return nil, nil, s.toolError("list_sessions", err)
	}
	out := []sessions.Session{}
	for _, sess := range all {
		if (in.Course == "" || strings.EqualFold(sess.Course, strings.TrimSpace(in.Course))) &&
			(in.Status == "" || in.Status == "all" || sess.Status == in.Status) {
			out = append(out, sess)
		}
	}
	limit := in.Limit
	if limit < 1 {
		limit = 30
	}
	limit = min(limit, maxToolSessions)
	type row struct {
		Title   string `json:"title"`
		Course  string `json:"course,omitempty"`
		Parent  string `json:"parent,omitempty"`
		Closed  bool   `json:"closed,omitempty"`
		Last    string `json:"last"`
		Points  int    `json:"points"`
		Recap   string `json:"recap"`
		Problem string `json:"problem,omitempty"`
	}
	rows := make([]row, min(len(out), limit))
	for i := range rows {
		x := out[i]
		rows[i] = row{Title: x.Title, Course: x.Course, Parent: x.Parent, Closed: x.Status == sessions.StatusClosed,
			Last: x.LastActive.Format("2006-01-02"), Points: x.Points, Recap: x.Recap, Problem: x.Problem}
	}
	res := map[string]any{"sessions": rows, "current": ""}
	if more := len(out) - len(rows); more > 0 {
		res["note"] = fmt.Sprintf("%d older sessions not shown", more)
	}
	if len(all) == 0 {
		res["note"] = "there are no sessions yet"
	}
	if actor, err := writer(req); err == nil {
		if id, err := s.learning.Current(ctx, actor); err == nil && id != "" {
			res["current"] = id
		}
	}
	return jsonResult(res), nil, nil
}

func (s *Server) toolOpenSession(ctx context.Context, req *mcp.CallToolRequest, in openSessionIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	sess, err := s.learning.Open(ctx, actor, in.Title, in.Course, in.Parent)
	if err != nil {
		return nil, nil, s.sessionToolError("open_session", err)
	}
	recapHash, _ := s.hashOnly(sess.Recap)
	notesHash, _ := s.hashOnly(sess.Notes)
	return &mcp.CallToolResult{Content: []mcp.Content{
		jsonContent(map[string]any{"folder": sess.Folder, "recap": sess.Recap, "recapHash": vault.ShortHash(recapHash),
			"notes": sess.Notes, "notesHash": vault.ShortHash(notesHash)}),
		&mcp.TextContent{Text: "The session is open. Files you read or change are recorded in it from now on. " +
			"As the conversation goes, write each question in full in the notes and a line or two on it in the recap. Demos, pictures and drafts go in artifacts/ in its folder. Follow the session-notes and session-recap skills."},
	}}, nil, nil
}

func (s *Server) toolResumeSession(ctx context.Context, req *mcp.CallToolRequest, in nameIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	sess, err := s.learning.Resume(ctx, actor, in.Name)
	if errors.Is(err, sessions.ErrNotFound) {
		return nil, nil, s.noSuchSession(ctx, in.Name)
	}
	if err != nil {
		return nil, nil, s.sessionToolError("resume_session", err)
	}
	d, err := s.learning.Get(ctx, sess.ID)
	if err != nil {
		return nil, nil, s.sessionToolError("resume_session", err)
	}
	meta := map[string]any{"recap": d.Recap}
	files := []string{}
	for _, f := range d.Files {
		files = append(files, f.Path)
	}
	meta["files"] = files[:min(len(files), maxToolFiles)]
	if more := len(files) - maxToolFiles; more > 0 {
		meta["moreFiles"] = more
	}
	if d.Notes != "" {
		if data, hash, err := s.readAll(d.Notes, maxToolText); err == nil {
			meta["notes"], meta["notesHash"], meta["questions"] = d.Notes, vault.ShortHash(hash), questionList(string(data))
		}
	}
	text := "The recap could not be read"
	if data, hash, err := s.readAll(d.Recap, maxToolText); err == nil {
		meta["recapHash"] = vault.ShortHash(hash)
		var last, total int
		if text, _, last, total, _ = page(string(data), 1, 0); last < total {
			text += fmt.Sprintf("(The recap goes on. Read it from offset %d.)", last+1)
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(meta), &mcp.TextContent{Text: text}}}, nil, nil
}

// questionList names a note's questions, by number and line.
func questionList(text string) []string {
	out := []string{}
	for _, q := range syntax.Parse(text).Questions() {
		out = append(out, fmt.Sprintf("%d. %s (line %d)", q.Number, q.Text, q.Line))
	}
	return out
}

func (s *Server) toolCloseSession(ctx context.Context, req *mcp.CallToolRequest, in closeSessionIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	sess, err := s.learning.Close(ctx, actor, in.Name)
	if errors.Is(err, sessions.ErrNotFound) {
		return nil, nil, s.noSuchSession(ctx, in.Name)
	}
	if err != nil {
		return nil, nil, s.sessionToolError("close_session", err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		jsonContent(map[string]any{"closed": sess.Title, "recap": sess.Recap}),
		&mcp.TextContent{Text: "Closed. Nothing more is recorded in it. Check that its recap keeps the main points."},
	}}, nil, nil
}

func (s *Server) toolSetAliases(ctx context.Context, req *mcp.CallToolRequest, in setAliasesIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	id := ""
	if strings.TrimSpace(in.Session) != "" {
		sess, err := s.learning.Find(ctx, in.Session)
		if errors.Is(err, sessions.ErrNotFound) {
			return nil, nil, s.noSuchSession(ctx, in.Session)
		}
		if err != nil {
			return nil, nil, s.sessionToolError("set_aliases", err)
		}
		id = sess.ID
	} else if id, err = s.learning.Current(ctx, actor); err != nil {
		return nil, nil, s.sessionToolError("set_aliases", err)
	} else if id == "" {
		return nil, nil, s.sessionToolError("set_aliases", sessions.ErrNone)
	}
	if len(in.Aliases) == 0 {
		return nil, nil, errors.New("bad_request: give at least one path and alias")
	}
	aliases := map[string]string{}
	for _, a := range in.Aliases {
		aliases[a.Path] = a.Alias
	}
	d, err := s.learning.SetAliases(ctx, actor, id, aliases)
	if err != nil {
		return nil, nil, s.sessionToolError("set_aliases", err)
	}
	return jsonResult(map[string]any{"session": d.ID, "files": d.Files}), nil, nil
}

// noSuchSession names sessions whose titles share a word with name. The
// titles are the vault's own, so nothing of the request is echoed.
func (s *Server) noSuchSession(ctx context.Context, name string) error {
	all, _ := s.learning.List(ctx)
	words := strings.Fields(strings.ToLower(name))
	var near []string
	for _, sess := range all {
		t := strings.ToLower(sess.Title)
		if slices.ContainsFunc(words, func(w string) bool { return len(w) > 2 && strings.Contains(t, w) }) {
			near = append(near, fmt.Sprintf("%q", sess.Title))
		}
		if len(near) == 10 {
			break
		}
	}
	msg := "not_found: no session has that name. Call list_sessions to see them"
	if len(near) > 0 {
		msg += ". Similar: " + strings.Join(near, ", ")
	}
	return errors.New(msg)
}

// sessionToolError puts the sessions' own errors into words for the agent.
func (s *Server) sessionToolError(tool string, err error) error {
	var ie *sessions.InputError
	switch {
	case errors.As(err, &ie):
		return errors.New("bad_request: " + ie.Msg)
	case errors.Is(err, sessions.ErrExists):
		return errors.New("exists: a session with that title already exists. Call resume_session with its name, or choose another title")
	case errors.Is(err, sessions.ErrNone):
		return errors.New("no_session: no session is open for this key. Open or resume one, or name the session")
	case errors.Is(err, sessions.ErrNotFound):
		return errors.New("not_found: no such session. Call list_sessions to see them")
	case errors.Is(err, sessions.ErrBroken):
		return errors.New("broken: the session's session.yaml could not be read. Ask the user to fix it or restore an older version")
	}
	return s.toolError(tool, err)
}

// ---- touches ----

// touched records a file the caller read or changed in the session open
// for it. Read-only keys change nothing, so they record nothing.
func (s *Server) touched(ctx context.Context, actor, p string, kind sessions.Touch) {
	if actor == "" || p == "" {
		return
	}
	s.learning.Touch(ctx, actor, p, kind)
}

// touchedWrite records a write, as created or edited.
func (s *Server) touchedWrite(ctx context.Context, actor string, w vault.Written) {
	kind := sessions.Edited
	if w.Created {
		kind = sessions.Created
	}
	s.touched(ctx, actor, w.Path, kind)
}

// moved keeps the sessions with a moved file or folder, and records a
// moved file in the caller's session.
func (s *Server) moved(ctx context.Context, actor, from string, e vault.Entry) {
	from, _ = vault.Clean(from)
	s.learning.FollowMove(ctx, actor, from, e.Path)
	if !e.IsFolder() {
		s.touched(ctx, actor, e.Path, sessions.Moved)
	}
}

// ---- connect-time note ----

// sessionNote tells a client which session is open for its key.
func (s *Server) sessionNote(ctx context.Context, actor string) string {
	id, err := s.learning.Current(ctx, actor)
	if err != nil || id == "" {
		return ""
	}
	d, err := s.learning.Get(ctx, id)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("\n\nSession: %q is open for this key, last active %s ago. "+
		"If this conversation goes on with it, call resume_session for its recap. If not, call close_session.",
		d.Title, agoWords(time.Since(d.LastActive)))
}

func agoWords(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return "a minute"
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}
