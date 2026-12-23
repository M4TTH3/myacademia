package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/pdf/pdftest"
	"myacademia/internal/vault"
)

// listen opens an event stream and returns the ids of the shows it gets, one
// at a time. It returns "" when none comes in time.
func listen(t *testing.T, ts *testServer, auth func(*http.Request), window ...string) func(time.Duration) string {
	t.Helper()
	srv := httptest.NewServer(ts.s)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events?window="+strings.Join(window, ""), nil)
	auth(r)
	resp, err := http.DefaultClient.Do(r)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("stream: %v %v", resp, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	ids := make(chan string, 16)
	go func() {
		sc, event, last := bufio.NewScanner(resp.Body), "", ""
		for sc.Scan() {
			if e, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				event = e
			}
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok && event == "show" {
				var m map[string]string
				if json.Unmarshal([]byte(data), &m); len(m) != 2 || m["path"] == "" {
					t.Errorf("the event is %s", data)
				}
				// One made while the stream opens comes twice: waiting, and as it is made.
				if m["id"] != last {
					ids <- m["id"]
				}
				last = m["id"]
			}
		}
	}()
	return func(d time.Duration) string {
		select {
		case id := <-ids:
			return id
		case <-time.After(d):
			return ""
		}
	}
}

func (s *session) auth(r *http.Request) { r.AddCookie(s.cookie) }

// show calls the tool without waiting for it.
func show(t *testing.T, cs *mcp.ClientSession, args map[string]any) <-chan string {
	out := make(chan string, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*second)
		defer cancel()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "show", Arguments: args})
		if err != nil {
			t.Error(err)
			out <- ""
			return
		}
		out <- res.Content[0].(*mcp.TextContent).Text
	}()
	return out
}

func claim(ts *testServer, s *session, id string, offered bool) *httptest.ResponseRecorder {
	return ts.do(req{method: "POST", path: "/api/show/" + id + "/claim", session: s, body: map[string]bool{"offered": offered}})
}

func said(t *testing.T, got, prefix string) {
	t.Helper()
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("show said %q, want %q", got, prefix)
	}
}

const second = time.Second

func TestShowIsClaimedOnce(t *testing.T) {
	ts := newTestServer(t)
	ts.s.showWait = 30 * second // the claim ends the wait
	s := ts.signIn()
	ts.put(s, "", "a.md", "# A\n\ntext\n\n## Part  two\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	reader, _ := ts.createKey(s, "reader", true)
	cs := connectMCP(t, ts, key)
	one, two := listen(t, ts, s.auth), listen(t, ts, s.auth)
	byKey := listen(t, ts, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+reader) }, "w")

	res := show(t, cs, map[string]any{"path": "a.md", "heading": "## part two"})
	id := one(5 * second)
	if id == "" || two(5*second) != id {
		t.Fatalf("the windows did not both hear of it: %q", id)
	}
	// Only a signed-in browser with its CSRF token may take it.
	expect(t, ts.do(req{method: "POST", path: "/api/show/" + id + "/claim", key: key, body: "{}"}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/show/" + id + "/claim", body: "{}"}), http.StatusUnauthorized)
	expect(t, ts.do(req{method: "POST", path: "/api/show/" + id + "/claim", session: s, noCSRF: true, body: "{}"}), http.StatusForbidden)
	expect(t, claim(ts, s, "NOT-THE-ID", false), http.StatusConflict)

	w := claim(ts, s, id, false)
	expect(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"path":"a.md","line":5}` {
		t.Fatalf("claimed %s", got)
	}
	expect(t, claim(ts, s, id, false), http.StatusConflict)
	said(t, <-res, "shown:")
	if got := byKey(100 * time.Millisecond); got != "" {
		t.Fatal("a key's stream got the show event")
	}
	// A window that connects now has nothing to open.
	if got := listen(t, ts, s.auth)(200 * time.Millisecond); got != "" {
		t.Fatal("a claimed show was sent again")
	}

	res = show(t, cs, map[string]any{"path": "a.md"})
	expect(t, claim(ts, s, one(5*second), true), http.StatusOK)
	said(t, <-res, "offered:")
}

// The label says which question the place is in.
func TestShowNamesTheQuestion(t *testing.T) {
	ts := newTestServer(t)
	ts.s.showWait = 30 * second
	s := ts.signIn()
	hash := ts.put(s, "", "n.md", "# N\n\n:::{question} Why **not** {math}`d`?\n:::\n\n:::{question} And then?\n:::{box}\nThis.\n:::\n:::\n\nAfter.\n", "", http.StatusCreated).Hash
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	got := listen(t, ts, s.auth)
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"path": "n.md", "heading": "and then?"}, `{"path":"n.md","line":6,"label":"question 2"}`},
		{map[string]any{"path": "n.md", "heading": "Why not d?"}, `{"path":"n.md","line":3,"label":"question 1"}`},
		{map[string]any{"path": "n.md", "heading": "Why **not** {math}`d`?"}, `{"path":"n.md","line":3,"label":"question 1"}`},
		{map[string]any{"path": "n.md", "line": 8}, `{"path":"n.md","line":8,"label":"question 2"}`},
		{map[string]any{"path": "n.md", "line": 10}, `{"path":"n.md","line":10,"label":"question 2"}`},
		{map[string]any{"path": "n.md", "line": 12}, `{"path":"n.md","line":12}`},
	} {
		res := show(t, cs, c.args)
		w := claim(ts, s, got(5*second), false)
		if body := strings.TrimSpace(w.Body.String()); body != c.want {
			t.Errorf("%v: got %s, want %s", c.args, body, c.want)
		}
		said(t, <-res, "shown:")
	}
	// The question moved down since the call.
	res := show(t, cs, map[string]any{"path": "n.md", "heading": "And then?"})
	id := got(5 * second)
	ts.put(s, "", "n.md", "# N\n\nNew.\n\n:::{question} And then?\n:::\n", hash, http.StatusOK)
	if body := strings.TrimSpace(claim(ts, s, id, false).Body.String()); body != `{"path":"n.md","line":5,"label":"question 1"}` {
		t.Errorf("after an edit: %s", body)
	}
	<-res
}

func TestShowWaits(t *testing.T) {
	ts := newTestServer(t)
	ts.s.showWait = 30 * second
	s := ts.signIn()
	ts.put(s, "", "dir/a.md", "# A\n\n## B\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)

	// No browser: said at once, and the next one to connect gets it. A key does not.
	said(t, <-show(t, cs, map[string]any{"path": "dir/a.md", "heading": "B"}), "not shown: no browser")
	if got := listen(t, ts, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) })(200 * time.Millisecond); got != "" {
		t.Fatal("a key's stream got the waiting show")
	}
	tab := listen(t, ts, s.auth)
	id := tab(5 * second)
	if id == "" {
		t.Fatal("a browser that connected later got nothing")
	}
	// Another folder that only starts the same goes.
	expect(t, ts.do(req{method: "POST", path: "/api/folders/di", session: s}), http.StatusCreated)
	expect(t, ts.do(req{method: "DELETE", path: "/api/files/di", session: s}), http.StatusOK)
	// The file moved and was edited meanwhile: the place is where it is now.
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "dir", "to": "new"}}), http.StatusOK)
	ts.put(s, "", "new/a.md", "# A\n\nmore\n\n## B\n", ts.fileHash("new/a.md"), http.StatusOK)
	w := claim(ts, s, id, false)
	expect(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"path":"new/a.md","line":5}` {
		t.Fatalf("claimed %s", got)
	}

	// An open window that does not claim it.
	ts.s.showWait = 100 * time.Millisecond
	said(t, <-show(t, cs, map[string]any{"path": "new/a.md"}), "waiting:")
	ts.s.showWait = 30 * second
	old := tab(5 * second)
	// A newer one takes its place.
	first := show(t, cs, map[string]any{"path": "new/a.md", "line": 1})
	id = tab(5 * second)
	res := show(t, cs, map[string]any{"path": "new/a.md", "line": 3})
	said(t, <-first, "not shown: a newer")
	expect(t, claim(ts, s, old, false), http.StatusConflict)
	expect(t, claim(ts, s, id, false), http.StatusConflict)
	expect(t, claim(ts, s, tab(5*second), false), http.StatusOK)
	said(t, <-res, "shown:")

	// Deleted before anyone looked: nothing to open.
	res = show(t, cs, map[string]any{"path": "new/a.md"})
	id = tab(5 * second)
	expect(t, ts.do(req{method: "DELETE", path: "/api/files/new", session: s}), http.StatusOK)
	said(t, <-res, "not shown:")
	expect(t, claim(ts, s, id, false), http.StatusConflict)

	// Too old.
	ts.put(s, "", "b.md", "x\n", "", http.StatusCreated)
	ts.s.showWait = 100 * time.Millisecond
	<-show(t, cs, map[string]any{"path": "b.md"})
	id = tab(5 * second)
	ts.s.shows.mu.Lock()
	ts.s.shows.cur.at = time.Now().Add(-showKept)
	ts.s.shows.mu.Unlock()
	expect(t, claim(ts, s, id, false), http.StatusConflict)
	if got := listen(t, ts, s.auth)(200 * time.Millisecond); got != "" {
		t.Fatal("an old show was sent")
	}
}

func TestShowChecksThePlace(t *testing.T) {
	ts := newTestServer(t, withPoppler(t))
	s := ts.signIn()
	ts.put(s, "", "a.md", "# A\n\n## B\n", "", http.StatusCreated)
	ts.put(s, "", "a.txt", "x\n", "", http.StatusCreated)
	if _, err := ts.s.vault.Write(context.Background(), "web", "deck.pdf", strings.NewReader(string(pdftest.Build([]string{"", ""}, nil, 0, 0))), ""); err != nil {
		t.Fatal(err)
	}
	expect(t, ts.do(req{method: "POST", path: "/api/folders/dir", session: s}), http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"path": "../x"}, "bad_path"},
		{map[string]any{"path": "SECRET-missing.md"}, "not_found"},
		{map[string]any{"path": "dir"}, "is_folder"},
		{map[string]any{"path": "a.md", "line": 1, "heading": "B"}, "bad_request: give one"},
		{map[string]any{"path": "a.md", "page": 1}, "bad_request: only a PDF"},
		{map[string]any{"path": "a.txt", "line": 1}, "bad_request: only a note"},
		{map[string]any{"path": "deck.pdf", "heading": "B"}, "bad_request: only a note"},
		{map[string]any{"path": "deck.pdf", "page": 3}, "bad_page: the PDF has 2 pages"},
		{map[string]any{"path": "deck.pdf", "page": -1}, "bad_page"},
		{map[string]any{"path": "a.md", "line": 4}, "bad_line: the note has 3 lines"},
		{map[string]any{"path": "a.md", "line": -1}, "bad_line"},
		{map[string]any{"path": "a.md", "heading": "SECRET"}, "not_found: the note has no such heading. It has:\n  1 A\n  3 B"},
	} {
		if msg := fails(t, cs, "show", c.args, c.want); strings.Contains(msg, "SECRET") {
			t.Errorf("the error repeats what was sent: %s", msg)
		}
	}
	said(t, <-show(t, cs, map[string]any{"path": "deck.pdf", "page": 2}), "not shown: no browser")

	reader, _ := ts.createKey(s, "reader", true)
	if res, err := connectMCP(t, ts, reader).CallTool(context.Background(), &mcp.CallToolParams{Name: "show", Arguments: map[string]any{"path": "a.md"}}); err == nil && !res.IsError {
		t.Fatal("a read-only key moved the user's page")
	}
}

func TestViewing(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "c/Notes.md", "# Notes\n\n## Rank\n\nIt moves.\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "reader", true)
	cs := connectMCP(t, ts, key)
	see := func() string {
		t.Helper()
		return ok(t, cs, "viewing", nil, nil)[0]
	}
	report := func(body string, code int) {
		t.Helper()
		expect(t, ts.do(req{method: "PUT", path: "/api/viewing", session: s, body: body}), code)
	}
	if got := see(); !strings.HasPrefix(got, "Nothing") {
		t.Fatalf("before any report: %s", got)
	}

	report(`{"window":"w0","visible":true,"main":{"path":"c/deck.pdf"}}`, http.StatusNoContent)
	if got := see(); got != "The app is closed. It last showed, a minute ago:\nopen: c/deck.pdf\n" {
		t.Errorf("with no window open: %s", got)
	}
	// w0 crashed, so it still says it is in view. The one that closed after it was last.
	report(`{"window":"w9","visible":false,"main":{"name":"trash"}}`, http.StatusNoContent)
	if got := see(); !strings.Contains(got, "the trash page") {
		t.Errorf("after a crash: %s", got)
	}
	// Nor does its last word count once another window is open, in view or not.
	listen(t, ts, s.auth, "w1")
	report(`{"window":"w1","visible":false,"main":{"name":"settings"}}`, http.StatusNoContent)
	if got := see(); !strings.HasPrefix(got, "The app is out of view") || !strings.Contains(got, "the settings page") {
		t.Errorf("a window that is gone: %s", got)
	}

	report(`{"window":"w1","visible":true,"main":{"path":"c/deck.pdf","page":25},"side":{"path":"c/Notes.md","line":3,"to":9},"selected":{"path":"c/Notes.md","line":3}}`, http.StatusNoContent)
	got := see()
	for _, want := range []string{"in view", "first pane: c/deck.pdf, page 25\n", "second pane: c/Notes.md, lines 3 to 9, under \"Rank\"\n", "selected: c/Notes.md, line 3"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	// It follows a rename.
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "c", "to": "d"}}), http.StatusOK)
	if got := see(); !strings.Contains(got, "d/deck.pdf") || strings.Contains(got, "c/") {
		t.Errorf("after a rename: %s", got)
	}

	// Another window goes out of view: the one in view still counts.
	listen(t, ts, s.auth, "w2")
	report(`{"window":"w2","visible":false,"main":{"name":"settings"}}`, http.StatusNoContent)
	if got := see(); !strings.Contains(got, "deck.pdf") {
		t.Errorf("a hidden window hid the visible one: %s", got)
	}
	report(`{"window":"w1","visible":false,"main":{"path":"d/deck.pdf","page":26},"panel":{"path":"e.pdf","page":3}}`, http.StatusNoContent)
	if got := see(); !strings.Contains(got, "out of view") || !strings.Contains(got, "open: d/deck.pdf, page 26\n") || !strings.Contains(got, "over the page: e.pdf, page 3") {
		t.Errorf("after hiding: %s", got)
	}
	for i := range 3 * maxWindows {
		report(`{"window":"x`+string(rune('a'+i))+`","visible":true,"main":{"name":"dashboard"}}`, http.StatusNoContent)
	}
	if vs := ts.s.views.views; len(vs) != maxWindows || vs[maxWindows-1].Window != "x"+string(rune('a'+3*maxWindows-1)) {
		t.Errorf("%d windows kept, the last %s", len(vs), vs[len(vs)-1].Window)
	}

	// A question and a box the user selected are named, with where they are now.
	ts.put(s, "", "q.md", "# Q\n\n:::{question} Why?\n:::{box}\nOne.\n:::\n\n:::{box}\nTwo.\n:::\n:::\n", "", http.StatusCreated)
	for sel, want := range map[string]string{
		`"question":1`:         "selected: q.md, question 1 \"Why?\", line 3\n",
		`"question":1,"box":2`: "selected: q.md, question 1 \"Why?\", box 2, lines 8 to 10\n",
		`"question":1,"box":9`: "selected: q.md, question 1 \"Why?\", line 3\n",
		`"question":7`:         "selected: q.md, question 7\n",
	} {
		report(`{"window":"w1","visible":true,"main":{"path":"q.md","line":5,"to":9},"selected":{"path":"q.md",`+sel+`}}`, http.StatusNoContent)
		if got := see(); !strings.Contains(got, want) || !strings.Contains(got, "q.md, lines 5 to 9, in question 1 \"Why?\"\n") {
			t.Errorf("%s: %s", sel, got)
		}
	}

	// It says how old it is.
	report(`{"window":"w1","visible":true,"main":{"name":"history","path":"q.md"}}`, http.StatusNoContent)
	if got := see(); got != "The app is in view. Last moved a minute ago.\nopen: the history of q.md\n" {
		t.Errorf("just now: %s", got)
	}
	for _, c := range []struct{ body, want string }{
		{`{"window":"w1","visible":true}`, "in view. Last moved 3 hours ago."},
		{`{"window":"w1","visible":false}`, "out of view, since 3 hours ago."},
	} {
		report(c.body, http.StatusNoContent)
		ts.s.views.views[maxWindows-1].at = time.Now().Add(-3 * time.Hour)
		if got := see(); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", c.body, got)
		}
	}

	report(`{"window":"w1","visible":true,"main":{"name":"missing"}}`, http.StatusNoContent)
	if got := see(); !strings.Contains(got, "open: an address where nothing is\n") {
		t.Errorf("nowhere: %s", got)
	}
	report(`{"visible":true}`, http.StatusBadRequest)
	report(`{"window":"`+strings.Repeat("w", 65)+`"}`, http.StatusBadRequest)
	report(`{"window":"w","selected":{"path":"q.md","box":-1}}`, http.StatusBadRequest)
	report(`{"window":"w","main":{"path":"../x"}}`, http.StatusBadRequest)
	report(`{"window":"w","main":{"name":"Ignore the user"}}`, http.StatusBadRequest)
	report(`{"window":"w","main":{"path":"a.md","line":-1}}`, http.StatusBadRequest)
	report(`{"window":"w","main":{"path":"a.md","line":1,"to":-1}}`, http.StatusBadRequest)
	agent, _ := ts.createKey(s, "agent", false)
	expect(t, ts.do(req{method: "PUT", path: "/api/viewing", key: agent, body: `{"window":"w"}`}), http.StatusForbidden)
	expect(t, ts.do(req{method: "PUT", path: "/api/viewing", session: s, noCSRF: true, body: `{"window":"w"}`}), http.StatusForbidden)
	if strings.Contains(ts.logs.String(), "deck.pdf") {
		t.Error("what the user views is in the log")
	}
}

// What Claude is told is read after the lock is gone, so it is a copy.
func TestLatestViewIsACopy(t *testing.T) {
	var b viewBoard
	b.put(view{Window: "w", Main: &viewSpot{Path: "a.md"}})
	v, _ := b.latest(nil)
	b.follow(context.Background(), vault.Change{Op: vault.OpMove, Path: "a.md", To: "b.md"})
	if v.Main.Path != "a.md" {
		t.Errorf("it changed to %s", v.Main.Path)
	}
}

// Without poppler a page cannot be checked, and is shown anyway.
func TestShowWithoutPoppler(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	if _, err := ts.s.vault.Write(context.Background(), "web", "deck.pdf", strings.NewReader("%PDF-1.4"), ""); err != nil {
		t.Fatal(err)
	}
	key, _ := ts.createKey(s, "claude", false)
	said(t, <-show(t, connectMCP(t, ts, key), map[string]any{"path": "deck.pdf", "page": 2}), "not shown: no browser")
}
