package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/pdf"
	"myacademia/internal/syntax"
	"myacademia/internal/vault"
)

// "Show me": Claude opens a file at a place in the user's browser. The event
// to the browsers has an id and the file. The window that claims it gets the
// place, so one window opens it, at where the file and heading are by then.

const (
	showKept = 10 * time.Minute // a browser that comes back later opens nothing
	showWait = 2 * time.Second  // how long the tool waits for a claim
)

// place is a spot in a vault file: a page, or a line of a note.
type place struct {
	Path    string
	Page    int
	Line    int
	Heading string // finds the line again after an edit
}

// showRequest is one call of the show tool.
type showRequest struct {
	id    string
	place place
	at    time.Time
	how   string        // "opened" or "offered" once claimed
	done  chan struct{} // closed when claimed or replaced
}

// showDesk holds the latest request. A newer one replaces it.
type showDesk struct {
	mu  sync.Mutex
	cur *showRequest
}

// put makes p the request to claim, and returns the event for the browsers.
func (d *showDesk) put(p place) (*showRequest, []byte) {
	r := &showRequest{id: rand.Text(), place: p, at: time.Now(), done: make(chan struct{})}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur != nil && d.cur.how == "" {
		close(d.cur.done)
	}
	d.cur = r
	return r, r.event()
}

// open reports whether r still waits for a window. d.mu is held.
func (r *showRequest) open() bool {
	return r != nil && r.how == "" && time.Since(r.at) < showKept
}

// waiting is the event for the request no window has claimed, or nil.
func (d *showDesk) waiting() []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.cur.open() {
		return nil
	}
	return d.cur.event()
}

// claim gives the request to the first window that asks.
func (d *showDesk) claim(id, how string) (place, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.cur.open() || d.cur.id != id {
		return place{}, false
	}
	d.cur.how = how
	close(d.cur.done)
	return d.cur.place, true
}

// outcome is how r was claimed, "replaced" when it no longer can be, or "".
func (d *showDesk) outcome(r *showRequest) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.how == "" && d.cur != r {
		return "replaced"
	}
	return r.how
}

// follow is a vault observer: a file that moves is shown where it went, and
// one that is deleted is not shown.
func (d *showDesk) follow(_ context.Context, c vault.Change) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case !d.cur.open():
	case c.Op == vault.OpDelete && holds(c.Path, d.cur.place.Path):
		close(d.cur.done)
		d.cur = nil
	default:
		d.cur.place.Path = movedTo(d.cur.place.Path, c)
	}
}

// holds reports whether p is item, or in it.
func holds(item, p string) bool { return p == item || strings.HasPrefix(p, item+"/") }

// movedTo is p after c.
func movedTo(p string, c vault.Change) string {
	if c.Op != vault.OpMove || !holds(c.Path, p) {
		return p
	}
	return c.To + p[len(c.Path):]
}

// event is r as sent to the browsers. The desk's lock is held.
func (r *showRequest) event() []byte {
	data, _ := json.Marshal(map[string]string{"id": r.id, "path": r.place.Path})
	return fmt.Appendf(nil, "event: show\ndata: %s\n\n", data)
}

type claimRequest struct {
	// Offered is set when the user is editing there, so they get a button.
	Offered bool `json:"offered"`
}

type claimJSON struct {
	Path string `json:"path"`
	Page int    `json:"page,omitempty"`
	Line int    `json:"line,omitempty"`
	// Label names the place, when it is in a question of the note.
	Label string `json:"label,omitempty"`
}

// claimShow gives a window the place Claude asked to show. The others get 409.
func (s *Server) claimShow(w http.ResponseWriter, r *http.Request) {
	var req claimRequest
	if !decodeJSON(w, r, 1<<10, &req) {
		return
	}
	how := "opened"
	if req.Offered {
		how = "offered"
	}
	p, ok := s.shows.claim(r.PathValue("id"), how)
	if !ok {
		writeJSON(w, http.StatusConflict, problem{Error: "that was opened already, or is too old", Code: "claimed"})
		return
	}
	label := ""
	if p.Line > 0 {
		if doc, err := s.note(p.Path); err == nil {
			// The note may have been edited since the call.
			if h, ok := findHeading(doc.Headings, p.Heading); ok && p.Heading != "" {
				p.Line = h.Line
			}
			if q, ok := questionAt(doc, p.Line); ok {
				label = fmt.Sprintf("question %d", q.Number)
			}
		}
	}
	writeJSON(w, http.StatusOK, claimJSON{Path: p.Path, Page: p.Page, Line: p.Line, Label: label})
}

// ---- the tools ----

type showIn struct {
	Path    string `json:"path" jsonschema:"vault path of the file to open"`
	Page    int    `json:"page,omitempty" jsonschema:"for a PDF: the page to open it at, counting from 1"`
	Heading string `json:"heading,omitempty" jsonschema:"for a note: the heading or question to open it at, as written"`
	Line    int    `json:"line,omitempty" jsonschema:"for a note: the line to open it at, from 1"`
}

func (s *Server) addShowTools(srv *mcp.Server, readOnly bool) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "viewing",
		Title:       "What the user is viewing",
		Description: "What the user has open in the app: the file, slide or place in a note in each pane, the slide panel and the part of a note they selected. Call it when they say this slide, this page or here.",
		Annotations: readHints,
	}, s.toolViewing)
	if readOnly {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "show",
		Title:       "Show the user",
		Description: "Open a file in the user's browser, beside what they are reading, at a slide or page, a heading or a line, which is highlighted. They get a button to go back to where they were. Use it when you wrote or found something they should look at now. Says whether it was seen.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, s.toolShow)
}

func (s *Server) toolShow(ctx context.Context, req *mcp.CallToolRequest, in showIn) (*mcp.CallToolResult, any, error) {
	if _, err := writer(req); err != nil {
		return nil, nil, err
	}
	p, err := s.findPlace(ctx, in)
	if err != nil {
		return nil, nil, err
	}
	r, event := s.shows.put(p)
	browsers := s.hub.toBrowsers(event)
	if browsers > 0 {
		wait := time.NewTimer(s.showWait)
		defer wait.Stop()
		select {
		case <-r.done:
		case <-wait.C:
		case <-ctx.Done():
		}
	}
	switch how := s.shows.outcome(r); {
	case how == "opened":
		return textResult("shown: it is open in front of the user."), nil, nil
	case how == "offered":
		return textResult("offered: the user is editing a note there, so they got a button that opens it."), nil, nil
	case how == "replaced":
		return textResult("not shown: a newer call took its place, or the file was deleted."), nil, nil
	case browsers > 0:
		return textResult("waiting: the app is open but not in view. It opens when the user looks at the app in the next 10 minutes. Say where it is too."), nil, nil
	}
	return textResult("not shown: no browser has the app open. It opens if the user opens the app in the next 10 minutes. Say where it is too."), nil, nil
}

// findPlace checks that what the tool was asked to show is there.
func (s *Server) findPlace(ctx context.Context, in showIn) (place, error) {
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return place{}, s.toolError("show", vault.ErrBadPath)
	}
	in.Heading = strings.TrimSpace(in.Heading)
	given := 0
	for _, set := range []bool{in.Page != 0, in.Line != 0, in.Heading != ""} {
		if set {
			given++
		}
	}
	e, err := s.vault.Stat(p)
	if err != nil {
		return place{}, s.pathError(ctx, "show", p, err)
	}
	kind := vault.KindOf(p)
	switch {
	case e.IsFolder():
		return place{}, errors.New("is_folder: that path is a folder. Give a file")
	case given > 1:
		return place{}, errors.New("bad_request: give one of page, heading and line")
	case in.Page != 0 && kind != vault.KindPDF:
		return place{}, errors.New("bad_request: only a PDF has pages. Give a heading or line of a note")
	case (in.Line != 0 || in.Heading != "") && kind != vault.KindMarkdown:
		return place{}, errors.New("bad_request: only a note has headings and lines. Give the page of a PDF, or the path alone")
	}
	out := place{Path: p, Page: in.Page, Line: in.Line, Heading: in.Heading}
	switch {
	case in.Page != 0:
		f, _, err := s.vault.Open(p)
		if err != nil {
			return place{}, s.pathError(ctx, "show", p, err)
		}
		defer f.Close()
		// Without poppler the browser still opens it.
		if _, _, err := s.pdf.Text(ctx, f, in.Page, in.Page); err != nil && !errors.Is(err, pdf.ErrMissing) {
			return place{}, s.pdfError("show", err)
		}
	case in.Line != 0:
		text, _, err := s.readAll(p, maxToolText)
		if err != nil {
			return place{}, s.toolError("show", err)
		}
		if n := countLines(string(text)); in.Line < 1 || in.Line > n {
			return place{}, fmt.Errorf("bad_line: the note has %d lines", n)
		}
	case in.Heading != "":
		doc, err := s.note(p)
		if err != nil {
			return place{}, s.toolError("show", err)
		}
		h, ok := findHeading(doc.Headings, in.Heading)
		if !ok {
			return place{}, errors.New("not_found: the note has no such heading. " + headingList(doc.Headings))
		}
		out.Line = h.Line
	}
	return out, nil
}

func (s *Server) note(p string) (syntax.Doc, error) {
	text, _, err := s.readAll(p, maxToolText)
	if err != nil {
		return syntax.Doc{}, err
	}
	return syntax.Parse(string(text)), nil
}

// questionAt is the question line is in.
func questionAt(doc syntax.Doc, line int) (syntax.Question, bool) {
	for _, q := range doc.Questions() {
		if q.Line <= line && (q.End == 0 || line <= q.End) {
			return q, true
		}
	}
	return syntax.Question{}, false
}

var unstyled = strings.NewReplacer("*", "", "_", "", "`", "")

// findHeading matches as a reader would: case, spacing, bold and the like do
// not matter, and calls may be as written or as read.
func findHeading(hs []syntax.Heading, want string) (syntax.Heading, bool) {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(unstyled.Replace(s)), " ")) }
	want = strings.TrimLeft(want, "# ")
	if as := syntax.Parse("# " + want).Headings; len(as) > 0 {
		want = as[0].Text
	}
	want = norm(want)
	for _, h := range hs {
		if norm(h.Text) == want {
			return h, true
		}
	}
	return syntax.Heading{}, false
}

// headingList names a note's headings, for an error.
func headingList(hs []syntax.Heading) string {
	const most = 30
	if len(hs) == 0 {
		return "It has none. Give a line"
	}
	var b strings.Builder
	b.WriteString("It has:")
	for i, h := range hs {
		if i == most {
			fmt.Fprintf(&b, "\n  and %d more", len(hs)-most)
			break
		}
		fmt.Fprintf(&b, "\n  %d %s", h.Line, h.Text)
	}
	return b.String()
}

func countLines(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// ---- viewing ----

// maxWindows is how many windows' reports are kept.
const maxWindows = 8

// view is what one window of the app shows, as it reported it. Views are
// kept in memory only.
type view struct {
	Window   string    `json:"window"`
	Visible  bool      `json:"visible"`
	Main     *viewSpot `json:"main"`
	Side     *viewSpot `json:"side"`
	Panel    *viewSpot `json:"panel"`    // the slide panel over the page
	Selected *viewSpot `json:"selected"` // a selected part of a note
	at       time.Time
}

// viewSpot is a place in a file, or another page of the app by name.
type viewSpot struct {
	Path string `json:"path,omitempty"`
	Page int    `json:"page,omitempty"`
	Line int    `json:"line,omitempty"` // the first in view
	To   int    `json:"to,omitempty"`   // and the last
	Name string `json:"name,omitempty"` // dashboard, search, settings
	// A selected part of a note: a question's title, or a box of it.
	Question int `json:"question,omitempty"`
	Box      int `json:"box,omitempty"`
}

// viewBoard holds the latest view of each window, the newest last.
type viewBoard struct {
	mu    sync.Mutex
	views []view
}

func (b *viewBoard) put(v view) {
	b.mu.Lock()
	defer b.mu.Unlock()
	kept := b.views[:0]
	for _, old := range b.views {
		if old.Window != v.Window {
			kept = append(kept, old)
		}
	}
	b.views = append(kept, v)
	if n := len(b.views) - maxWindows; n > 0 {
		b.views = append([]view(nil), b.views[n:]...)
	}
}

// latest is the window in view, or else the last one that was. A window that
// is not open may still say it is in view: one that crashed never says it left.
func (b *viewBoard) latest(open map[string]bool) (view, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rank := func(v view) int {
		switch {
		case !open[v.Window]:
			return 0
		case !v.Visible:
			return 1
		}
		return 2
	}
	best := -1
	for i, v := range b.views {
		if best < 0 || rank(v) >= rank(b.views[best]) {
			best = i
		}
	}
	if best < 0 {
		return view{}, false
	}
	return b.views[best].clone(), true
}

func (v *view) spots() []**viewSpot { return []**viewSpot{&v.Main, &v.Side, &v.Panel, &v.Selected} }

// clone copies the spots, which follow changes under the lock.
func (v view) clone() view {
	for _, p := range v.spots() {
		if *p != nil {
			c := **p
			*p = &c
		}
	}
	return v
}

// follow is a vault observer: a file that moves is still the one in view.
func (b *viewBoard) follow(_ context.Context, c vault.Change) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, v := range b.views {
		for _, p := range v.spots() {
			if *p != nil {
				(*p).Path = movedTo((*p).Path, c)
			}
		}
	}
}

// putViewing takes a window's report of what it shows.
func (s *Server) putViewing(w http.ResponseWriter, r *http.Request) {
	var v view
	if !decodeJSON(w, r, 16<<10, &v) {
		return
	}
	if v.Window == "" || len(v.Window) > 64 {
		writeError(w, http.StatusBadRequest, "window is required")
		return
	}
	for _, p := range v.spots() {
		if *p == nil {
			continue
		}
		clean, err := vault.Clean((*p).Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, badPath)
			return
		}
		if (*p).Page < 0 || (*p).Line < 0 || (*p).To < 0 || (*p).Question < 0 || (*p).Box < 0 || !viewNames[(*p).Name] {
			writeError(w, http.StatusBadRequest, "invalid place")
			return
		}
		(*p).Path = clean
	}
	v.at = time.Now()
	s.views.put(v)
	w.WriteHeader(http.StatusNoContent)
}

// viewNames are the pages of the app that show no one file.
var viewNames = map[string]bool{"": true, "dashboard": true, "files": true, "history": true, "sessions": true, "session": true,
	"trash": true, "settings": true, "skills": true, "missing": true}

func (s *Server) toolViewing(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	open := s.hub.windows()
	v, ok := s.views.latest(open)
	if !ok {
		return textResult("Nothing: the user has not had the app open since the server started."), nil, nil
	}
	var b strings.Builder
	ago := agoWords(time.Since(v.at))
	switch {
	case !open[v.Window]:
		fmt.Fprintf(&b, "The app is closed. It last showed, %s ago:\n", ago)
	case v.Visible:
		fmt.Fprintf(&b, "The app is in view. Last moved %s ago.\n", ago)
	default:
		fmt.Fprintf(&b, "The app is out of view, since %s ago. It showed:\n", ago)
	}
	line := func(what string, p *viewSpot) {
		if p != nil {
			fmt.Fprintf(&b, "%s: %s\n", what, s.spotWords(p))
		}
	}
	main := "open"
	if v.Side != nil {
		main = "first pane"
	}
	line(main, v.Main)
	line("second pane", v.Side)
	line("slide panel, over the page", v.Panel)
	line("selected", v.Selected)
	return textResult(b.String()), nil, nil
}

// spotWords says where p is, with the question or heading it is in.
func (s *Server) spotWords(p *viewSpot) string {
	if p.Name == "missing" {
		return "an address where nothing is"
	}
	if p.Path == "" {
		return "the " + cmp.Or(p.Name, "files") + " page"
	}
	out := p.Path
	if p.Name == "history" {
		out = "the history of " + out
	}
	if p.Page > 0 {
		return out + ", page " + strconv.Itoa(p.Page)
	}
	if p.Line == 0 && p.Question == 0 {
		return out
	}
	doc, _ := s.note(p.Path)
	if p.Question > 0 {
		out += ", question " + strconv.Itoa(p.Question)
		qs := doc.Questions()
		if p.Question > len(qs) {
			return out
		}
		q := qs[p.Question-1]
		out += " " + strconv.Quote(q.Text)
		if p.Box == 0 || p.Box > len(q.Boxes) {
			return out + ", " + lineWords(q.Line, 0)
		}
		b := q.Boxes[p.Box-1]
		return out + fmt.Sprintf(", box %d, ", p.Box) + lineWords(b.Line, b.End)
	}
	out += ", " + lineWords(p.Line, p.To)
	if q, ok := questionAt(doc, p.Line); ok {
		return out + fmt.Sprintf(", in question %d %q", q.Number, q.Text)
	}
	under := ""
	for _, h := range doc.Headings {
		if h.Line <= p.Line {
			under = h.Text
		}
	}
	if under != "" {
		out += ", under " + strconv.Quote(under)
	}
	return out
}

func lineWords(from, to int) string {
	if to > from {
		return fmt.Sprintf("lines %d to %d", from, to)
	}
	return "line " + strconv.Itoa(from)
}
