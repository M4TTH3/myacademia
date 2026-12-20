package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"myacademia/internal/workspace"
)

type stale struct {
	problem
	workspaceJSON
}

func (ts *testServer) workspace(s *session) workspaceJSON {
	ts.t.Helper()
	w := ts.do(req{method: "GET", path: "/api/workspace", session: s})
	expect(ts.t, w, http.StatusOK)
	return decode[workspaceJSON](ts.t, w)
}

func (ts *testServer) saveWorkspace(s *session, session string, base int64, ws workspace.Workspace, status int) *workspaceJSON {
	ts.t.Helper()
	w := ts.do(req{method: "PUT", path: "/api/workspace", session: s, body: putWorkspaceRequest{session, base, ws}})
	expect(ts.t, w, status)
	if status == http.StatusOK {
		out := decode[workspaceJSON](ts.t, w)
		return &out
	}
	return nil
}

func (ts *testServer) enter(s *session, id string, status int) workspaceJSON {
	ts.t.Helper()
	w := ts.do(req{method: "POST", path: "/api/workspace/enter", session: s, body: enterRequest{id}})
	expect(ts.t, w, status)
	if status != http.StatusOK {
		return workspaceJSON{}
	}
	return decode[workspaceJSON](ts.t, w)
}

func tabPaths(w workspace.Workspace) []string {
	out := []string{}
	for _, t := range w.Tabs {
		out = append(out, t.Path)
	}
	return out
}

func TestWorkspaceAPI(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, _ := ts.createKey(s, "claude", false)

	// Only the web app has one.
	expect(t, ts.do(req{method: "GET", path: "/api/workspace", key: key}), http.StatusForbidden)
	expect(t, ts.do(req{method: "PUT", path: "/api/workspace", key: key, body: putWorkspaceRequest{}}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/workspace/enter", session: s, noCSRF: true, body: enterRequest{}}), http.StatusForbidden)
	expect(t, ts.do(req{method: "GET", path: "/api/workspace"}), http.StatusUnauthorized)

	w := ts.workspace(s)
	if w.Session != "" || w.Version != 0 || w.Workspace.Tabs == nil || len(w.Workspace.Tabs) != 0 {
		t.Fatalf("empty: %+v", w)
	}
	ws := workspace.Workspace{
		Tabs: []workspace.Place{{Path: "Fall 2026/CS451/Q&A.md", Spot: workspace.Spot{Line: 30}}},
		Main: &workspace.Place{Path: "Fall 2026/CS451/Q&A.md", Spot: workspace.Spot{Line: 30}},
	}
	if out := ts.saveWorkspace(s, "", 0, ws, http.StatusOK); out.Version != 1 {
		t.Fatalf("saved: %+v", out)
	}
	// A save over an old version gets the saved one back.
	r := ts.do(req{method: "PUT", path: "/api/workspace", session: s, body: putWorkspaceRequest{"", 0, workspace.Workspace{}}})
	expect(t, r, http.StatusConflict)
	if c := decode[stale](t, r); c.Code != "stale" || c.Version != 1 || !slices.Equal(tabPaths(c.Workspace), []string{"Fall 2026/CS451/Q&A.md"}) {
		t.Fatalf("stale: %s", r.Body)
	}
	// Bad input.
	ts.saveWorkspace(s, "", 1, workspace.Workspace{Tabs: []workspace.Place{{Path: "../../etc/passwd"}}}, http.StatusBadRequest)
	ts.saveWorkspace(s, "", 1, workspace.Workspace{Tabs: []workspace.Place{{Path: "a.md"}, {Path: "a.md"}}}, http.StatusBadRequest)
	expect(t, ts.do(req{method: "PUT", path: "/api/workspace", session: s, body: `{"session":"","baseVersion":1,"workspace":{"tabs":[]},"extra":1}`}), http.StatusBadRequest)
	ts.saveWorkspace(s, "No such session", 0, ws, http.StatusNotFound)
	ts.saveWorkspace(s, "../x", 0, ws, http.StatusNotFound)
	ts.enter(s, "No such session", http.StatusNotFound)
}

func TestWorkspaceSessions(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	for _, title := range []string{"CS451 questions", "Graphs"} {
		if _, err := ts.s.learning.Open(ctx, "key:claude", title, "CS451", ""); err != nil {
			t.Fatal(err)
		}
	}
	ts.saveWorkspace(s, "", 0, workspace.Workspace{Tabs: []workspace.Place{{Path: "mine.md"}}}, http.StatusOK)

	// Entering a session gives its own workspace and records the web app's
	// edits in it.
	w := ts.enter(s, "CS451 questions", http.StatusOK)
	if w.Session != "CS451 questions" || w.Version != 0 || len(w.Workspace.Tabs) != 0 {
		t.Fatalf("entered: %+v", w)
	}
	if l := ts.sessionList(s, "", ""); l.Current != "CS451 questions" {
		t.Fatalf("recording: %q", l.Current)
	}
	ts.saveWorkspace(s, "CS451 questions", 0, workspace.Workspace{Tabs: []workspace.Place{{Path: "Sessions/CS451 questions/Recap.md"}}}, http.StatusOK)
	if w := ts.workspace(s); w.Session != "CS451 questions" || !slices.Equal(tabPaths(w.Workspace), []string{"Sessions/CS451 questions/Recap.md"}) {
		t.Fatalf("session workspace: %+v", w)
	}

	// Leaving goes back to the default workspace as it was, and stops recording.
	w = ts.enter(s, "", http.StatusOK)
	if w.Session != "" || !slices.Equal(tabPaths(w.Workspace), []string{"mine.md"}) {
		t.Fatalf("left: %+v", w)
	}
	if l := ts.sessionList(s, "", ""); l.Current != "" {
		t.Fatalf("still recording: %q", l.Current)
	}

	// Leaving does not stop recording in a different session chosen since.
	ts.enter(s, "CS451 questions", http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: "/api/sessions/current", session: s, body: map[string]string{"session": "Graphs"}}), http.StatusOK)
	ts.enter(s, "", http.StatusOK)
	if l := ts.sessionList(s, "", ""); l.Current != "Graphs" {
		t.Fatalf("recording after leaving: %q", l.Current)
	}

	// Renaming the session's folder keeps its workspace.
	ts.enter(s, "CS451 questions", http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "Sessions/CS451 questions", "to": "Sessions/PageRank"}}), http.StatusOK)
	w = ts.workspace(s)
	if w.Session != "PageRank" || !slices.Equal(tabPaths(w.Workspace), []string{"Sessions/PageRank/Recap.md"}) || w.Left != "" {
		t.Fatalf("after rename: %+v", w)
	}
	// A save under the old name, sent before the app heard of the rename, goes
	// to the new name. Its version is from before, so it is redone there.
	r := ts.do(req{method: "PUT", path: "/api/workspace", session: s, body: putWorkspaceRequest{"CS451 questions", w.Version - 1, w.Workspace}})
	expect(t, r, http.StatusConflict)
	if c := decode[stale](t, r); c.Session != "PageRank" || c.Version != w.Version {
		t.Fatalf("save under the old name: %s", r.Body)
	}

	// Deleting the session sends the app back to the default workspace once,
	// naming the session it left.
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Sessions/PageRank"), session: s}), http.StatusOK)
	w = ts.workspace(s)
	if w.Session != "" || w.Left != "PageRank" || !slices.Equal(tabPaths(w.Workspace), []string{"mine.md"}) {
		t.Fatalf("after delete: %+v", w)
	}
	if w := ts.workspace(s); w.Left != "" {
		t.Fatalf("left twice: %+v", w)
	}
	// Restoring the folder brings its tabs back.
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": ".trash/Sessions/PageRank", "to": "Sessions/PageRank"}}), http.StatusOK)
	if w := ts.enter(s, "PageRank", http.StatusOK); !slices.Equal(tabPaths(w.Workspace), []string{"Sessions/PageRank/Recap.md"}) {
		t.Fatalf("after restore: %+v", w)
	}
}

// Tabs follow files moved through the app, and a save from before a move gets
// the moved paths back. A deleted file keeps its tab.
func TestWorkspaceFollowsFiles(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	a := ts.put(s, "", "Fall 2026/CS451/a.md", "# A\n", "", http.StatusCreated)
	b := ts.put(s, "", "Fall 2026/CS451/b.md", "# B\n", "", http.StatusCreated)
	ws := workspace.Workspace{
		Tabs: []workspace.Place{{Path: a.Path, Spot: workspace.Spot{Line: 3}}, {Path: b.Path}},
		Main: &workspace.Place{Path: a.Path, Spot: workspace.Spot{Line: 3}},
		Side: &workspace.Place{Path: b.Path},
	}
	ts.saveWorkspace(s, "", 0, ws, http.StatusOK)

	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": a.Path, "to": "Fall 2026/CS451/Notes/a.md", "baseHash": a.Hash}}), http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "Fall 2026/CS451", "to": "Fall 2026/Graphs"}}), http.StatusOK)
	w := ts.workspace(s)
	if !slices.Equal(tabPaths(w.Workspace), []string{"Fall 2026/Graphs/Notes/a.md", "Fall 2026/Graphs/b.md"}) ||
		w.Workspace.Main.Path != "Fall 2026/Graphs/Notes/a.md" || w.Workspace.Main.Line != 3 || w.Workspace.Side.Path != "Fall 2026/Graphs/b.md" || w.Version != 3 {
		t.Fatalf("after moves: %+v", w)
	}

	// The app saves a stale copy, as when the move happens mid-save: it is
	// refused, and it gets the moved paths to redo its change on.
	r := ts.do(req{method: "PUT", path: "/api/workspace", session: s, body: putWorkspaceRequest{"", 1, ws}})
	expect(t, r, http.StatusConflict)
	if c := decode[stale](t, r); c.Version != 3 || !slices.Equal(tabPaths(c.Workspace), []string{"Fall 2026/Graphs/Notes/a.md", "Fall 2026/Graphs/b.md"}) {
		t.Fatalf("stale copy: %s", r.Body)
	}

	// Deleting a file keeps its tab, and saving a workspace naming it works.
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Fall 2026/Graphs/b.md") + "?baseHash=" + b.Hash, session: s}), http.StatusOK)
	w = ts.workspace(s)
	if len(w.Workspace.Tabs) != 2 {
		t.Fatalf("after delete: %+v", w)
	}
	ts.saveWorkspace(s, "", w.Version, w.Workspace, http.StatusOK)
}

// Windows entering and leaving at once: the session in use and the one recording edits end the same.
func TestWorkspaceEnterRace(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	ids := []string{"", "Graphs", "PageRank"}
	for _, title := range ids[1:] {
		if _, err := ts.s.learning.Open(ctx, "key:claude", title, "CS451", ""); err != nil {
			t.Fatal(err)
		}
	}
	for round := range 20 {
		codes := make([]int, 12)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() {
				codes[i] = ts.do(req{method: "POST", path: "/api/workspace/enter", session: s, body: enterRequest{ids[(i+round)%3]}}).Code
			})
		}
		wg.Wait()
		for i, c := range codes {
			if c != http.StatusOK {
				t.Fatalf("round %d, enter %d: %d", round, i, c)
			}
		}
		in := ts.workspace(s).Session
		if rec := ts.sessionList(s, "", "").Current; rec != in {
			t.Fatalf("round %d: in %q but recording in %q", round, in, rec)
		}
	}
}

// A session renamed while a window saves to it under the old name: no save is
// refused as gone, and the session stays entered and recording as renamed.
func TestWorkspaceRenameWhileSaving(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	if _, err := ts.s.learning.Open(context.Background(), "key:claude", "Old", "CS451", ""); err != nil {
		t.Fatal(err)
	}
	ts.enter(s, "Old", http.StatusOK)
	names := []string{"Old", "New"}
	for round := range 10 {
		from, to := names[round%2], names[(round+1)%2]
		base := ts.workspace(s).Version
		codes := make([]int, 8)
		var moved int
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() {
				ws := workspace.Workspace{Tabs: []workspace.Place{{Path: fmt.Sprintf("note-%d.md", i)}}}
				if i%2 == 0 {
					codes[i] = ts.do(req{method: "PUT", path: "/api/workspace", session: s, body: putWorkspaceRequest{from, base, ws}}).Code
				} else if w := ts.do(req{method: "GET", path: "/api/workspace", session: s}); w.Code != http.StatusOK || decode[workspaceJSON](t, w).Left != "" {
					codes[i] = -1
				} else {
					codes[i] = http.StatusConflict
				}
			})
		}
		wg.Go(func() {
			moved = ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "Sessions/" + from, "to": "Sessions/" + to}}).Code
		})
		wg.Wait()
		if moved != http.StatusOK {
			t.Fatalf("round %d: move %d", round, moved)
		}
		landed := 0
		for i, c := range codes {
			switch c {
			case http.StatusOK:
				landed++
			case http.StatusConflict:
			default:
				t.Fatalf("round %d, request %d: %d", round, i, c)
			}
		}
		if landed > 1 {
			t.Fatalf("round %d: %d saves landed on one version", round, landed)
		}
		w := ts.workspace(s)
		if rec := ts.sessionList(s, "", "").Current; w.Session != to || w.Left != "" || rec != to {
			t.Fatalf("round %d: in %q (left %q), recording in %q", round, w.Session, w.Left, rec)
		}
	}
}

// A load that finds the entered session deleted goes back to the default
// workspace. A window entering another session at that moment wins whole.
func TestWorkspaceLeftRace(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	if _, err := ts.s.learning.Open(ctx, "key:claude", "Y", "CS451", ""); err != nil {
		t.Fatal(err)
	}
	for round := range 15 {
		if id, err := ts.s.learning.Open(ctx, "key:claude", "X", "CS451", ""); err != nil || id.ID != "X" {
			t.Fatalf("open: %+v %v", id, err)
		}
		ts.enter(s, "X", http.StatusOK)
		expect(t, ts.do(req{method: "DELETE", path: api("files", "Sessions/X"), session: s}), http.StatusOK)
		codes := make([]int, 7)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() {
				if i == 3 {
					codes[i] = ts.do(req{method: "POST", path: "/api/workspace/enter", session: s, body: enterRequest{"Y"}}).Code
				} else {
					codes[i] = ts.do(req{method: "GET", path: "/api/workspace", session: s}).Code
				}
			})
		}
		wg.Wait()
		for i, c := range codes {
			if c != http.StatusOK {
				t.Fatalf("round %d, request %d: %d", round, i, c)
			}
		}
		w := ts.workspace(s)
		if rec := ts.sessionList(s, "", "").Current; w.Session != "Y" || rec != "Y" {
			t.Fatalf("round %d: in %q but recording in %q", round, w.Session, rec)
		}
	}
}

// A new session named like one deleted earlier starts with no tabs.
func TestWorkspaceNewSessionSameName(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	if _, err := ts.s.learning.Open(ctx, "key:claude", "Graphs", "CS451", ""); err != nil {
		t.Fatal(err)
	}
	ts.enter(s, "Graphs", http.StatusOK)
	ts.saveWorkspace(s, "Graphs", 0, workspace.Workspace{Tabs: []workspace.Place{{Path: "Sessions/Graphs/Recap.md"}}}, http.StatusOK)
	ts.enter(s, "", http.StatusOK)
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Sessions/Graphs"), session: s}), http.StatusOK)
	if got, err := ts.s.learning.Open(ctx, "key:claude", "Graphs", "CS451", ""); err != nil || got.ID != "Graphs" {
		t.Fatalf("open again: %+v %v", got, err)
	}
	if w := ts.enter(s, "Graphs", http.StatusOK); len(w.Workspace.Tabs) != 0 {
		t.Fatalf("the old session's tabs: %+v", w)
	}
}

// Entering a session that cannot be recorded in is refused, and the workspace
// in use stays as it was.
func TestWorkspaceEnterFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	ts := newTestServer(t)
	s := ts.signIn()
	if _, err := ts.s.learning.Open(context.Background(), "key:claude", "Graphs", "CS451", ""); err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(ts.data.Vault, "Sessions", "Graphs", "session.yaml")
	if err := os.Chmod(meta, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(meta, 0o644) })
	if c := ts.do(req{method: "POST", path: "/api/workspace/enter", session: s, body: enterRequest{"Graphs"}}).Code; c == http.StatusOK {
		t.Fatal("entered a session it cannot record in")
	}
	if w := ts.workspace(s); w.Session != "" {
		t.Fatalf("in %q after a failed enter", w.Session)
	}
	if rec := ts.sessionList(s, "", "").Current; rec != "" {
		t.Fatalf("recording in %q", rec)
	}
}

// Leaving a session while the app picks another to record in: the one picked
// is kept, whichever runs first.
func TestWorkspaceLeaveWhileRecording(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	for _, title := range []string{"X", "Graphs"} {
		if _, err := ts.s.learning.Open(ctx, "key:claude", title, "CS451", ""); err != nil {
			t.Fatal(err)
		}
	}
	for round := range 10 {
		ts.enter(s, "X", http.StatusOK)
		codes := make([]int, 6)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() {
				if i == 2 {
					codes[i] = ts.do(req{method: "POST", path: "/api/sessions/current", session: s, body: map[string]string{"session": "Graphs"}}).Code
				} else {
					codes[i] = ts.do(req{method: "POST", path: "/api/workspace/enter", session: s, body: enterRequest{""}}).Code
				}
			})
		}
		wg.Wait()
		for i, c := range codes {
			if c != http.StatusOK {
				t.Fatalf("round %d, request %d: %d", round, i, c)
			}
		}
		if rec := ts.sessionList(s, "", "").Current; rec != "Graphs" {
			t.Fatalf("round %d: recording in %q", round, rec)
		}
	}
}

// A save under an old name never lands in a session that took the name over.
func TestWorkspaceRenamedNameReused(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	open := func(title string) {
		t.Helper()
		if got, err := ts.s.learning.Open(ctx, "key:claude", title, "CS451", ""); err != nil || got.ID != title {
			t.Fatalf("open %q: %+v %v", title, got, err)
		}
	}
	mv := func(from, to string) {
		t.Helper()
		expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": from, "to": to}}), http.StatusOK)
	}
	mine := workspace.Workspace{Tabs: []workspace.Place{{Path: "mine.md"}}}

	// X renamed to Y, Y deleted, a new Y opened.
	open("X")
	ts.enter(s, "X", http.StatusOK)
	ts.enter(s, "", http.StatusOK)
	mv("Sessions/X", "Sessions/Y")
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Sessions/Y"), session: s}), http.StatusOK)
	open("Y")
	ts.saveWorkspace(s, "X", 0, mine, http.StatusNotFound)

	// A renamed to C, C deleted, B renamed to C.
	open("A")
	open("B")
	ts.enter(s, "A", http.StatusOK)
	ts.enter(s, "B", http.StatusOK)
	ts.enter(s, "", http.StatusOK)
	mv("Sessions/A", "Sessions/C")
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Sessions/C"), session: s}), http.StatusOK)
	mv("Sessions/B", "Sessions/C")
	ts.saveWorkspace(s, "A", 0, mine, http.StatusNotFound)

	for _, id := range []string{"Y", "C"} {
		if w := ts.enter(s, id, http.StatusOK); len(w.Workspace.Tabs) != 0 {
			t.Fatalf("%s got another session's tabs: %+v", id, w)
		}
	}
}

// Leaving a session renamed a moment ago, before its recording followed the
// rename, still stops recording.
func TestWorkspaceLeaveDuringRename(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	if _, err := ts.s.learning.Open(ctx, "key:claude", "X", "CS451", ""); err != nil {
		t.Fatal(err)
	}
	ts.enter(s, "X", http.StatusOK)
	// The vault's half of a move: the folder and the workspace. The app's
	// half, sessions following it, comes after.
	if _, err := ts.s.vault.Move(ctx, "web", "Sessions/X", "Sessions/Z", ""); err != nil {
		t.Fatal(err)
	}
	if w := ts.enter(s, "", http.StatusOK); w.Session != "" {
		t.Fatalf("left: %+v", w)
	}
	ts.s.learning.FollowMove(ctx, "web", "Sessions/X", "Sessions/Z")
	if rec := ts.sessionList(s, "", "").Current; rec != "" {
		t.Fatalf("still recording in %q", rec)
	}
}
