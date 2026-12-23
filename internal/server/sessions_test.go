package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"myacademia/internal/sessions"
	"myacademia/internal/skills"
	"myacademia/internal/vault"
)

type sessionList struct {
	Sessions []sessions.Session
	Current  string
}

func (ts *testServer) sessionList(s *session, key, query string) sessionList {
	ts.t.Helper()
	w := ts.do(req{method: "GET", path: "/api/sessions" + query, session: s, key: key})
	expect(ts.t, w, http.StatusOK)
	return decode[sessionList](ts.t, w)
}

func (ts *testServer) sessionDetail(s *session, id string) sessions.Detail {
	ts.t.Helper()
	w := ts.do(req{method: "GET", path: api("sessions", id), session: s})
	expect(ts.t, w, http.StatusOK)
	return decode[sessions.Detail](ts.t, w)
}

func touches(d sessions.Detail) map[string]sessions.Touch {
	out := map[string]sessions.Touch{}
	for _, f := range d.Files {
		out[f.Path] = f.Touch
	}
	return out
}

func TestMCPSessionTools(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	const deck, qa = "Fall 2026/CS451/Slides/05 - Graphs.pdf", "Fall 2026/CS451/Q&A.md"
	ts.put(s, "", deck, "%PDF-1.7", "", http.StatusCreated)
	qaHash := ts.put(s, "", qa, "# Q&A\n", "", http.StatusCreated).Hash
	ts.put(s, "", schedPath, sampleSchedule(t), "", http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)

	// Nothing is recorded before a session is open.
	ok(t, cs, "read_file", map[string]any{"path": qa}, nil)
	var list struct {
		Sessions []struct{ Title, Recap string }
		Current  string
		Note     string
	}
	ok(t, cs, "list_sessions", nil, &list)
	if len(list.Sessions) != 0 || list.Current != "" || list.Note == "" {
		t.Fatalf("list: %+v", list)
	}
	fails(t, cs, "close_session", nil, "no_session:")
	fails(t, cs, "set_aliases", map[string]any{"aliases": []map[string]string{{"path": qa, "alias": "Q"}}}, "no_session:")

	// Open: the folder, the recap and the next steps.
	const id = "CS451 questions"
	var opened struct{ Folder, Recap, RecapHash, Notes, NotesHash string }
	ok(t, cs, "open_session", map[string]any{"title": id, "course": "CS451"}, &opened)
	if opened.Folder != "Sessions/"+id || opened.Recap != "Sessions/"+id+"/Recap.md" || opened.RecapHash == "" ||
		opened.Notes != "Sessions/"+id+"/Notes.md" || opened.NotesHash == "" {
		t.Fatalf("open: %+v", opened)
	}
	fails(t, cs, "open_session", map[string]any{"title": "cs451 Questions"}, "exists:")
	fails(t, cs, "open_session", map[string]any{"title": ""}, "bad_request:")
	fails(t, cs, "open_session", map[string]any{"title": "Child", "parent": "nope"}, "bad_request:")

	// Every read and write through the tools is recorded. The recap and notes are not among its files.
	ok(t, cs, "edit_file", map[string]any{"path": opened.Notes, "baseHash": opened.NotesHash, "edits": []oneEdit{{"notes\n",
		"notes\n\n:::{question} Why {math}`d`?\n:::{box}\nBecause.\n:::\n:::\n\n:::{question} And then?\n:::\n", false}}}, nil)
	ok(t, cs, "read_file", map[string]any{"path": deck}, nil)
	var w struct{ Hash string }
	ok(t, cs, "edit_file", map[string]any{"path": qa, "edits": []oneEdit{{"# Q&A", "# Q&A\n\nQ. Why?", false}}, "baseHash": qaHash}, &w)
	ok(t, cs, "write_file", map[string]any{"path": opened.Folder + "/draft.md", "content": "# Draft\n"}, nil)
	ok(t, cs, "edit_file", map[string]any{"path": opened.Recap, "edits": []oneEdit{{"# CS451 questions", "# CS451 questions\n\n### Why?\nBecause.", false}}, "baseHash": opened.RecapHash}, nil)
	var q struct{ Schedules []struct{ Hash string } }
	ok(t, cs, "query_schedule", nil, &q)
	ok(t, cs, "add_schedule_item", map[string]any{"course": "CS451", "title": "A9 Review", "due": "2026-12-01", "baseHash": q.Schedules[0].Hash}, nil)
	ok(t, cs, "search", map[string]any{"query": "why"}, nil) // searches are not recorded
	d := ts.sessionDetail(s, id)
	want := map[string]sessions.Touch{deck: sessions.Read, qa: sessions.Edited, opened.Folder + "/draft.md": sessions.Created, schedPath: sessions.Edited}
	if got := touches(d); len(got) != len(want) || got[deck] != want[deck] || got[qa] != want[qa] ||
		got[opened.Folder+"/draft.md"] != sessions.Created || got[schedPath] != sessions.Edited {
		t.Fatalf("touches %v", got)
	}
	if d.Points != 1 || d.Course != "CS451" {
		t.Fatalf("detail %+v", d.Session)
	}

	// A moved draft is followed, and aliases name files without moving them.
	ok(t, cs, "move", map[string]any{"from": opened.Folder + "/draft.md", "to": "Fall 2026/CS451/Graphs.md", "baseHash": ts.fileHash(opened.Folder + "/draft.md")}, nil)
	var al struct {
		Session string
		Files   []sessions.FileInfo
	}
	ok(t, cs, "set_aliases", map[string]any{"aliases": []map[string]string{{"path": deck, "alias": "Decks/Graphs deck"}, {"path": "Fall 2026/CS451/Graphs.md", "alias": "Notes/Graphs"}}}, &al)
	got := map[string]string{}
	for _, f := range al.Files {
		got[f.Path] = f.Alias
	}
	if got[deck] != "Decks/Graphs deck" || got["Fall 2026/CS451/Graphs.md"] != "Notes/Graphs" || len(got) != 4 {
		t.Fatalf("aliases %v", got)
	}
	fails(t, cs, "set_aliases", map[string]any{"aliases": []map[string]string{{"path": "Fall 2026/other.md", "alias": "X"}}}, "bad_request:")
	fails(t, cs, "set_aliases", map[string]any{"aliases": []map[string]string{{"path": deck, "alias": "a//b"}}}, "bad_request:")

	// A new connection is told which session is open for the key.
	if ins := connectMCP(t, ts, key).InitializeResult().Instructions; !strings.Contains(ins, `Session: "CS451 questions" is open`) {
		t.Fatalf("no session note: %s", ins)
	}

	// A child session, then resume and close by name.
	ok(t, cs, "open_session", map[string]any{"title": "Graphs deck", "parent": id}, nil)
	if child := ts.sessionDetail(s, "Graphs deck"); child.Parent != id {
		t.Fatalf("child %+v", child)
	}
	ok(t, cs, "list_sessions", map[string]any{"course": "cs451"}, &list)
	if len(list.Sessions) != 1 || list.Current != "Graphs deck" {
		t.Fatalf("list by course: %+v", list)
	}
	msg := fails(t, cs, "resume_session", map[string]any{"name": "graphs questions"}, "not_found:")
	if !strings.Contains(msg, `"CS451 questions"`) || !strings.Contains(msg, `"Graphs deck"`) {
		t.Fatalf("no near names: %s", msg)
	}
	// Resuming gives the recap itself, with the hash to edit it.
	var resumed struct {
		Recap, RecapHash, Notes, NotesHash string
		Questions, Files                   []string
	}
	texts := ok(t, cs, "resume_session", map[string]any{"name": "cs451 QUESTIONS"}, &resumed)
	if resumed.Recap != opened.Recap || len(resumed.Files) != 4 || !slices.Contains(resumed.Files, deck) || !strings.Contains(texts[1], "### Why?\nBecause.") {
		t.Fatalf("resume %+v %v", resumed, texts)
	}
	if !slices.Equal(resumed.Questions, []string{"1. Why d? (line 3)", "2. And then? (line 9)"}) || resumed.Notes != opened.Notes ||
		resumed.NotesHash != vault.ShortHash(ts.fileHash(opened.Notes)) {
		t.Fatalf("resume's notes %+v", resumed)
	}
	// A session from before notes has none.
	ok(t, cs, "delete", map[string]any{"path": "Sessions/Graphs deck/Notes.md", "baseHash": ts.fileHash("Sessions/Graphs deck/Notes.md")}, nil)
	texts = ok(t, cs, "resume_session", map[string]any{"name": "Graphs deck"}, nil)
	if strings.Contains(texts[0], "notes") || strings.Contains(texts[0], "questions\"") || ts.sessionDetail(s, "Graphs deck").Notes != "" {
		t.Fatalf("resume without notes: %s", texts[0])
	}
	ok(t, cs, "resume_session", map[string]any{"name": id}, nil)
	ok(t, cs, "edit_file", map[string]any{"path": opened.Recap, "edits": []oneEdit{{"Because.", "Because so.", false}}, "baseHash": resumed.RecapHash}, nil)
	var closed struct{ Closed string }
	ok(t, cs, "close_session", nil, &closed)
	if closed.Closed != id || ts.sessionDetail(s, id).Status != sessions.StatusClosed {
		t.Fatalf("close %+v", closed)
	}
	ok(t, cs, "read_file", map[string]any{"path": "Fall 2026/CS451/Graphs.md"}, nil)
	if ins := connectMCP(t, ts, key).InitializeResult().Instructions; strings.Contains(ins, "Session:") {
		t.Fatal("a session note after closing")
	}
	ok(t, cs, "close_session", map[string]any{"name": "Graphs deck"}, nil)
	fails(t, cs, "close_session", map[string]any{"name": "nope"}, "not_found:")

	// A read-only key lists sessions, records nothing and opens none.
	ok(t, cs, "resume_session", map[string]any{"name": "Graphs deck"}, nil)
	ro, key2 := ts.createKey(s, "reader", true)
	// The same name, so the same actor. Keys from before names were unique can be so.
	if _, err := ts.data.DB.Exec(`UPDATE api_keys SET name = 'claude' WHERE id = ?`, key2.ID); err != nil {
		t.Fatal(err)
	}
	rcs := connectMCP(t, ts, ro)
	before := len(ts.sessionDetail(s, "Graphs deck").Files)
	ok(t, rcs, "read_file", map[string]any{"path": qa}, nil)
	if after := len(ts.sessionDetail(s, "Graphs deck").Files); after != before {
		t.Fatal("a read-only key recorded a read")
	}
	ok(t, rcs, "list_sessions", nil, &list)
	if len(list.Sessions) != 2 || list.Current != "" {
		t.Fatalf("read-only list %+v", list)
	}
	if strings.Contains(rcs.InitializeResult().Instructions, "Session:") {
		t.Fatal("a read-only key got the session note")
	}
}

// fileHash reads a file's current hash through the API.
func (ts *testServer) fileHash(p string) string {
	ts.t.Helper()
	w := ts.do(req{method: "GET", path: api("files", p), session: ts.signIn()})
	expect(ts.t, w, http.StatusOK)
	return decode[fileResp](ts.t, w).Hash
}

func TestSessionsAPI(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	const qa = "Fall 2026/CS451/Q&A.md"
	qaHash := ts.put(s, "", qa, "# Q&A\n", "", http.StatusCreated).Hash
	if l := ts.sessionList(s, "", ""); len(l.Sessions) != 0 || l.Current != "" {
		t.Fatalf("empty: %+v", l)
	}
	ctx := context.Background()
	if _, err := ts.s.learning.Open(ctx, "key:claude", "CS451 questions", "CS451", ""); err != nil {
		t.Fatal(err)
	}
	ro, _ := ts.createKey(s, "reader", true)
	rw, _ := ts.createKey(s, "claude", false)

	// The web app's edits are recorded from entering a session until leaving it.
	ts.enter(s, "CS451 questions", http.StatusOK)
	if l := ts.sessionList(s, "", ""); l.Current != "CS451 questions" || len(l.Sessions) != 1 {
		t.Fatalf("entered: %+v", l)
	}
	qaHash = ts.put(s, "", qa, "# Q&A\n\nMine.\n", qaHash, http.StatusOK).Hash
	ts.upload(s, "Fall 2026/CS451/Attachments", nil, map[string]string{"pic.png": "png"})
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "Fall 2026/CS451/Attachments/pic.png", "to": "Fall 2026/CS451/pic.png", "baseHash": vault.HashBytes([]byte("png"))}}), http.StatusOK)
	d := ts.sessionDetail(s, "CS451 questions")
	if got := touches(d); got[qa] != sessions.Edited || got["Fall 2026/CS451/pic.png"] != sessions.Created || len(got) != 2 {
		t.Fatalf("web touches %v", got)
	}
	// The HTTP door records an API key's writes too.
	if _, err := ts.s.learning.Resume(ctx, "key:claude", "CS451 questions"); err != nil {
		t.Fatal(err)
	}
	ts.put(nil, rw, "Fall 2026/CS451/From Claude.md", "# Hi\n", "", http.StatusCreated)
	ts.enter(s, "", http.StatusOK)
	ts.put(s, "", "Fall 2026/CS451/Later.md", "# Later\n", "", http.StatusCreated)
	if got := touches(ts.sessionDetail(s, "CS451 questions")); got["Fall 2026/CS451/From Claude.md"] != sessions.Created || len(got) != 3 {
		t.Fatalf("after leaving %v", got)
	}

	// Which sessions touched a file.
	if l := ts.sessionList(nil, ro, "?file="+url.QueryEscape(qa)); len(l.Sessions) != 1 {
		t.Fatalf("by file: %+v", l)
	}
	if l := ts.sessionList(s, "", "?file=Fall%202026/none.md"); len(l.Sessions) != 0 {
		t.Fatalf("by file: %+v", l)
	}
	expect(t, ts.do(req{method: "GET", path: "/api/sessions?file=../x", session: s}), http.StatusBadRequest)

	// Aliases from the web app.
	body := map[string]any{"aliases": []map[string]string{{"path": qa, "alias": "Notes/Course Q&A"}}}
	w := ts.do(req{method: "POST", path: api("sessions", "CS451 questions") + "/aliases", session: s, body: body})
	expect(t, w, http.StatusOK)
	if d := decode[sessions.Detail](t, w); !slices.ContainsFunc(d.Files, func(f sessions.FileInfo) bool { return f.Alias == "Notes/Course Q&A" && f.Exists }) {
		t.Fatalf("aliases %+v", d.Files)
	}
	expect(t, ts.do(req{method: "POST", path: api("sessions", "CS451 questions") + "/aliases", session: s,
		body: map[string]any{"aliases": []map[string]string{{"path": qa, "alias": "a/../b"}}}}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "POST", path: api("sessions", "CS451 questions") + "/aliases", session: s,
		body: map[string]any{"aliases": []map[string]string{{"path": "Fall 2026/none.md", "alias": "X"}}}}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "POST", path: api("sessions", "CS451 questions") + "/aliases", key: ro, body: body}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: api("sessions", "nope") + "/aliases", session: s, body: body}), http.StatusNotFound)
	expect(t, ts.do(req{method: "GET", path: api("sessions", "nope"), session: s}), http.StatusNotFound)
	expect(t, ts.do(req{method: "GET", path: api("sessions", ".hidden"), session: s}), http.StatusNotFound)
	expect(t, ts.do(req{method: "GET", path: api("sessions", "CS451 questions"), key: ro}), http.StatusOK)
}

func TestProtectedSkill(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	if _, err := skills.EnsureBuiltIn(ctx, ts.s.vault, "server"); err != nil {
		t.Fatal(err)
	}
	const p = "Skills/session-recap/SKILL.md"
	hash := ts.fileHash(p)

	// The web app can't delete, move or empty it.
	w := ts.do(req{method: "PUT", path: api("files", p), session: s, body: map[string]string{"content": "  \n", "baseHash": hash}})
	expect(t, w, http.StatusForbidden)
	if !strings.Contains(w.Body.String(), `"code":"protected"`) {
		t.Fatalf("code: %s", w.Body)
	}
	expect(t, ts.do(req{method: "DELETE", path: api("files", p) + "?baseHash=" + hash, session: s}), http.StatusForbidden)
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Skills"), session: s}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "Skills/session-recap", "to": "Old"}}), http.StatusForbidden)
	up := ts.upload(s, "Skills/session-recap", map[string]string{"baseHashes": `{"SKILL.md":"` + hash + `"}`}, map[string]string{"SKILL.md": ""})
	expect(t, up, http.StatusForbidden)

	// Nor can Claude.
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	fails(t, cs, "write_file", map[string]any{"path": p, "content": "", "baseHash": hash}, "protected:")
	fails(t, cs, "delete", map[string]any{"path": p, "baseHash": hash}, "protected:")
	fails(t, cs, "move", map[string]any{"from": "Skills", "to": "Old skills"}, "protected:")

	// It is edited freely, listed as built in, and reset to its default.
	hash = ts.put(s, "", p, "---\nname: session-recap\ndescription: Mine.\n---\n# Mine\n", hash, http.StatusOK).Hash
	w = ts.do(req{method: "GET", path: "/api/skills", session: s})
	expect(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"name":"session-recap","description":"Mine.","path":"Skills/session-recap/SKILL.md","builtIn":true`) {
		t.Fatalf("skills: %s", w.Body)
	}
	expect(t, ts.do(req{method: "POST", path: "/api/skills/session-recap/reset", key: mustKey(ts, s, "reader", true)}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/skills/session-recap/reset", session: s, noCSRF: true}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/skills/how-i-learn/reset", session: s}), http.StatusNotFound)
	w = ts.do(req{method: "POST", path: "/api/skills/session-recap/reset", session: s})
	expect(t, w, http.StatusOK)
	def, _ := skills.Default("session-recap")
	if got := decode[fileResp](t, w); got.Hash != vault.HashBytes(def) {
		t.Fatalf("reset: %+v", got)
	}
}

func mustKey(ts *testServer, s *session, name string, readOnly bool) string {
	k, _ := ts.createKey(s, name, readOnly)
	return k
}
