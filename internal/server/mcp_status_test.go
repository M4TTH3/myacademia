package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func status(t *testing.T, cs *mcp.ClientSession) (statusOut, string) {
	t.Helper()
	var out statusOut
	texts := ok(t, cs, "status", nil, &out)
	return out, texts[1]
}

func TestMCPStatus(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	db := ts.data.DB
	key, kj := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)

	// Before a second visit, last here is when the key was created.
	out, text := status(t, cs)
	if out.Since != "this key was created" || out.Changes != 0 || len(out.Latest) != 0 || !strings.HasPrefix(text, "Nothing in the vault changed since this key was created") {
		t.Fatalf("empty: %+v %q", out, text)
	}

	// The key's own changes are left out. The user's, another key's and
	// those made outside the app are listed.
	ok(t, cs, "write_file", map[string]any{"path": "mine.md", "content": "mine\n"}, nil)
	a := ts.put(s, "", "Fall 2026/a.md", "a\n", "", http.StatusCreated)
	ts.put(s, "", "Fall 2026/a.md", "a2\n", a.Hash, http.StatusOK)
	phone, _ := ts.createKey(s, "phone", false)
	ts.put(nil, phone, "b.md", "b\n", "", http.StatusCreated)
	if err := os.WriteFile(filepath.Join(ts.data.Vault, "outside.md"), []byte("o\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.hist.Commit(ctx, ""); err != nil {
		t.Fatal(err)
	}
	out, text = status(t, cs)
	files := map[string]statusFile{}
	for _, f := range out.Latest {
		files[f.Path] = f
	}
	if out.Changes != 4 || out.Files != 3 || out.ByActor["web"] != 2 || out.ByActor["key:phone"] != 1 || out.ByActor["outside the app"] != 1 {
		t.Fatalf("changes: %+v", out)
	}
	if f := files["Fall 2026/a.md"]; f.Change != "edited" || f.Times != 2 || f.By[0] != "web" {
		t.Fatalf("a.md: %+v", f)
	}
	if files["outside.md"].Change != "changed outside the app" || files["b.md"].Change != "created" || files["mine.md"].Path != "" {
		t.Fatalf("files: %+v", files)
	}
	if !strings.Contains(text, "others made 4 changes to 3 files: web 2, key:phone 1, outside the app 1.") {
		t.Fatalf("text: %q", text)
	}

	// A reconnect within the gap is the same visit.
	connectMCP(t, ts, key)
	if out, _ := status(t, cs); out.Since != "this key was created" || out.Changes != 4 {
		t.Fatalf("after a quick reconnect: %+v", out)
	}

	// A connect after the gap is a new visit: it sees what changed since
	// the visit before, as an hour ago.
	hourAgo := time.Now().Add(-time.Hour)
	if _, err := db.Exec(`UPDATE api_keys SET connected_at = ? WHERE id = ?`, hourAgo.Unix(), kj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE vault_log SET at = ?`, hourAgo.Add(-time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	cs = connectMCP(t, ts, key)
	ts.put(s, "", "new.md", "new\n", "", http.StatusCreated)
	out, text = status(t, cs)
	if out.Since != "your previous visit" || out.LastHere.Unix() != hourAgo.Unix() || out.Changes != 1 || out.Latest[0].Path != "new.md" ||
		!strings.Contains(text, "Since your previous visit, ") || !strings.Contains(text, "(60 minutes ago)") {
		t.Fatalf("new visit: %+v %q", out, text)
	}

	// The open session and a calendar that is behind, as at connect time.
	ts.put(s, "", schedPath, sampleSchedule(t), "", http.StatusCreated)
	var feed struct{ Cursor int64 }
	ok(t, cs, "schedule_changes", map[string]any{"target": "google-calendar"}, &feed)
	ok(t, cs, "record_schedule_sync", map[string]any{"target": "google-calendar", "cursor": feed.Cursor}, nil)
	var q struct{ Schedules []struct{ Hash string } }
	ok(t, cs, "query_schedule", nil, &q)
	ok(t, cs, "add_schedule_item", map[string]any{"course": "CS451", "title": "A9 Review", "due": "2026-12-01", "baseHash": q.Schedules[0].Hash}, nil)
	ok(t, cs, "open_session", map[string]any{"title": "Graphs"}, nil)
	out, text = status(t, cs)
	if out.Session == nil || out.Session.Title != "Graphs" || len(out.Calendar) != 1 || out.Calendar[0].Pending != 1 ||
		!strings.Contains(text, "\n\nCalendar: ") || !strings.Contains(text, `Session: "Graphs" is open`) {
		t.Fatalf("session and calendar: %+v %q", out, text)
	}

	// Many changes are capped and summed up.
	for i := range 60 {
		ts.put(s, "", fmt.Sprintf("many/%02d.md", i), "x\n", "", http.StatusCreated)
	}
	out, _ = status(t, cs)
	if len(out.Latest) != maxStatusFiles || out.Files != 62 || out.Latest[0].Path != "many/59.md" || out.Note != "12 more changed files not shown" {
		t.Fatalf("many: %d listed, %+v", len(out.Latest), out.Note)
	}

	// A read-only key gets the changes and the calendar, and no session.
	// Key times are in whole seconds, so the changes so far are moved back.
	if _, err := db.Exec(`UPDATE vault_log SET at = at - 5000`); err != nil {
		t.Fatal(err)
	}
	reader, _ := ts.createKey(s, "reader", true)
	ro := connectMCP(t, ts, reader)
	ts.put(s, "", "later.md", "x\n", "", http.StatusCreated)
	out, text = status(t, ro)
	if out.Session != nil || out.Changes != 1 || len(out.Calendar) != 1 || strings.Contains(text, "Session:") || strings.Contains(text, "Calendar:") {
		t.Fatalf("read-only: %+v %q", out, text)
	}
}
