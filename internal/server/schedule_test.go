package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"myacademia/internal/schedule"
)

const schedPath = "Fall 2026/Schedule.md"

type snapResp struct {
	Schedules []schedule.File `json:"schedules"`
	Items     []schedule.Item `json:"items"`
}

type itemResp struct {
	Item schedule.Item `json:"item"`
	File fileResp      `json:"file"`
}

func sampleSchedule(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../testdata/sample-vault/Fall 2026/Schedule.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func itemNamed(t *testing.T, items []schedule.Item, title string) schedule.Item {
	t.Helper()
	for _, it := range items {
		if it.Title == title {
			return it
		}
	}
	t.Fatalf("no %q", title)
	return schedule.Item{}
}

func TestScheduleAPI(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()

	empty := decode[snapResp](t, ts.do(req{method: "GET", path: "/api/schedule", session: s}))
	if empty.Schedules == nil || empty.Items == nil || len(empty.Schedules) != 0 {
		t.Fatalf("empty: %+v", empty)
	}
	text := sampleSchedule(t)
	hash := ts.put(s, "", schedPath, text, "", http.StatusCreated).Hash

	snap := decode[snapResp](t, ts.do(req{method: "GET", path: "/api/schedule", session: s}))
	if len(snap.Schedules) != 1 || snap.Schedules[0].Hash != hash || len(snap.Schedules[0].Courses) != 3 || len(snap.Items) != 15 {
		t.Fatalf("snapshot: %d schedules, %d items", len(snap.Schedules), len(snap.Items))
	}
	open := decode[snapResp](t, ts.do(req{method: "GET", path: "/api/schedule?status=open&course=CS480&from=2026-11-01", session: s}))
	if len(open.Items) != 3 {
		t.Errorf("filtered: %+v", open.Items)
	}
	w := ts.do(req{method: "GET", path: "/api/schedule?from=not-a-date-x7", session: s})
	expect(t, w, http.StatusBadRequest)
	if strings.Contains(w.Body.String(), "x7") || decode[problem](t, w).Code != "bad_request" {
		t.Errorf("bad filter: %s", w.Body)
	}

	// Tick an item off: only its line changes.
	mid := itemNamed(t, snap.Items, "Midterm")
	path := "/api/schedule/items/" + mid.ID
	expect(t, ts.do(req{method: "POST", path: path, session: s, body: map[string]any{"done": true}}), http.StatusConflict)
	w = ts.do(req{method: "POST", path: path, session: s, body: map[string]any{"done": true, "baseHash": "stale"}})
	expect(t, w, http.StatusConflict)
	if decode[problem](t, w).CurrentHash != hash {
		t.Errorf("conflict: %s", w.Body)
	}
	w = ts.do(req{method: "POST", path: path, session: s, body: map[string]any{"done": true, "doneDate": "2026-11-10", "baseHash": hash}})
	expect(t, w, http.StatusOK)
	done := decode[itemResp](t, w)
	if !done.Item.Done || done.Item.DoneDate != "2026-11-10" || done.Item.ID != mid.ID || done.File.Hash == hash {
		t.Fatalf("done: %+v", done)
	}
	got := *decode[fileResp](t, ts.do(req{method: "GET", path: api("files", schedPath), session: s})).Text
	want := strings.Replace(text, "- [ ] Midterm {due}`2026-11-10` {time}`19:00` {weight}`Midterm`", "- [x] Midterm {due}`2026-11-10` {time}`19:00` {weight}`Midterm` {done}`2026-11-10`", 1)
	if got != want {
		t.Fatalf("file after tick:\n%s", got)
	}
	hash = done.File.Hash

	// Bad input and unknown items.
	expect(t, ts.do(req{method: "POST", path: path, session: s, body: map[string]any{"due": "2026-02-30", "baseHash": hash}}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "POST", path: "/api/schedule/items/0123456789abcdef", session: s, body: map[string]any{"baseHash": hash}}), http.StatusNotFound)
	expect(t, ts.do(req{method: "POST", path: "/api/schedule/items/nope", session: s, body: map[string]any{"baseHash": hash}}), http.StatusNotFound)

	// Add one: the path is found from the course.
	w = ts.do(req{method: "POST", path: "/api/schedule/items", session: s, body: map[string]any{"course": "STAT341", "title": "Quiz 2", "due": "2026-11-05", "weight": "Labs", "baseHash": hash}})
	expect(t, w, http.StatusBadRequest)
	w = ts.do(req{method: "POST", path: "/api/schedule/items", session: s, body: map[string]any{"course": "STAT341", "title": "Quiz 2", "due": "2026-11-05", "weight": "Quizzes", "baseHash": hash}})
	expect(t, w, http.StatusCreated)
	added := decode[itemResp](t, w)
	if added.Item.Course != "STAT341" || added.Item.Weight != "20%" || added.Item.Due != "2026-11-05" {
		t.Fatalf("added: %+v", added)
	}
	expect(t, ts.do(req{method: "POST", path: "/api/schedule/items", session: s, body: map[string]any{"course": "MATH999", "title": "x", "baseHash": added.File.Hash}}), http.StatusNotFound)
	expect(t, ts.do(req{method: "POST", path: "/api/schedule/items", session: s, body: map[string]any{"path": "Fall 2026/CS451/Q&A.md", "course": "CS451", "title": "x", "baseHash": added.File.Hash}}), http.StatusBadRequest)

	// Two schedules with the course need a path.
	ts.put(s, "", "Winter 2027/Schedule.md", ":::{schedule:course code=STAT341} Again\n:::\n", "", http.StatusCreated)
	expect(t, ts.do(req{method: "POST", path: "/api/schedule/items", session: s, body: map[string]any{"course": "STAT341", "title": "x", "baseHash": added.File.Hash}}), http.StatusBadRequest)

	// A lease held by someone else makes the item busy.
	key, _ := ts.createKey(s, "claude", false)
	expect(t, ts.do(req{method: "PUT", path: api("leases", schedPath), session: s}), http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: path, key: key, body: map[string]any{"done": false, "baseHash": added.File.Hash}}), http.StatusLocked)
	expect(t, ts.do(req{method: "DELETE", path: api("leases", schedPath), session: s}), http.StatusNoContent)

	// Read-only keys read the schedule and the feed, and change nothing.
	ro, _ := ts.createKey(s, "reader", true)
	expect(t, ts.do(req{method: "GET", path: "/api/schedule", key: ro}), http.StatusOK)
	expect(t, ts.do(req{method: "GET", path: "/api/schedule/changes?target=google-calendar", key: ro}), http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: path, key: ro, body: map[string]any{"done": false, "baseHash": added.File.Hash}}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/schedule/sync", key: ro, body: map[string]any{"target": "google-calendar", "cursor": 0}}), http.StatusForbidden)
}

func TestScheduleSyncAPI(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	hash := ts.put(s, "", schedPath, "## CS1 - A\n- [ ] Quiz {due}`2026-01-02`\n- [ ] Final {due}`2026-04-01`\n", "", http.StatusCreated).Hash

	feed := decode[schedule.Feed](t, ts.do(req{method: "GET", path: "/api/schedule/changes?target=google-calendar", session: s}))
	if !feed.FirstSync || len(feed.Changes) != 2 {
		t.Fatalf("first: %+v", feed)
	}
	events := map[string]string{feed.Changes[0].Item.ID: "ev1", feed.Changes[1].Item.ID: "ev2"}
	w := ts.do(req{method: "POST", path: "/api/schedule/sync", session: s, body: map[string]any{"target": "google-calendar", "cursor": feed.Cursor, "events": events}})
	expect(t, w, http.StatusOK)
	if tg := decode[schedule.Target](t, w); tg.Name != "google-calendar" || tg.Pending != 0 {
		t.Fatalf("ack: %+v", tg)
	}
	ts.put(s, "", schedPath, "## CS1 - A\n- [ ] Quiz {due}`2026-01-03`\n- [ ] Final {due}`2026-04-01`\n", hash, http.StatusOK)
	feed = decode[schedule.Feed](t, ts.do(req{method: "GET", path: "/api/schedule/changes?target=google-calendar", session: s}))
	if len(feed.Changes) != 1 || feed.Changes[0].Change != "changed" || feed.Changes[0].EventID != "ev1" {
		t.Fatalf("after edit: %+v", feed)
	}
	for _, bad := range []map[string]any{
		{"target": "Google Calendar", "cursor": 0},
		{"target": "g", "cursor": feed.Cursor + 5},
		{"target": "g", "cursor": 0, "events": map[string]string{"x": "y"}},
	} {
		expect(t, ts.do(req{method: "POST", path: "/api/schedule/sync", session: s, body: bad}), http.StatusBadRequest)
	}
	expect(t, ts.do(req{method: "GET", path: "/api/schedule/changes?target=", session: s}), http.StatusBadRequest)
}

func TestMCPScheduleTools(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", schedPath, sampleSchedule(t), "", http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)

	var q struct {
		Today     string
		Schedules []struct {
			Path, Hash string
			Courses    []schedule.Course
		}
		Items []schedule.Item
	}
	ok(t, cs, "query_schedule", map[string]any{"status": "open", "course": "CS451", "courses": true}, &q)
	if len(q.Schedules) != 1 || len(q.Schedules[0].Courses) != 3 || len(q.Items) != 5 || q.Today == "" {
		t.Fatalf("query: %+v", q)
	}
	hash := q.Schedules[0].Hash
	a3 := itemNamed(t, q.Items, "A3 Inverted Index")

	msg := fails(t, cs, "update_schedule_item", map[string]any{"id": a3.ID, "done": true, "baseHash": "old"}, "conflict:")
	if !strings.Contains(msg, hash) || !strings.Contains(msg, "query_schedule") {
		t.Errorf("conflict: %s", msg)
	}
	var upd struct {
		Item schedule.Item
		Hash string
	}
	ok(t, cs, "update_schedule_item", map[string]any{"id": a3.ID, "done": true, "due": "2026-10-27", "baseHash": hash}, &upd)
	if !upd.Item.Done || upd.Item.DoneDate == "" || upd.Item.Due != "2026-10-27" {
		t.Fatalf("update: %+v", upd)
	}
	fails(t, cs, "update_schedule_item", map[string]any{"id": a3.ID, "time": "late", "baseHash": upd.Hash}, "bad_request:")
	var add struct {
		Item schedule.Item
		Hash string
	}
	ok(t, cs, "add_schedule_item", map[string]any{"course": "CS480", "title": "A4 Kernels", "due": "2026-12-01", "time": "4:00 pm", "weight": "Assignments", "baseHash": upd.Hash}, &add)
	if add.Item.Course != "CS480" || add.Item.Time != "16:00" || add.Item.Weight != "45%" {
		t.Fatalf("add: %+v", add)
	}
	fails(t, cs, "add_schedule_item", map[string]any{"course": "NOPE1", "title": "x", "baseHash": add.Hash}, "not_found:")
	fails(t, cs, "add_schedule_item", map[string]any{"course": "CS480", "title": "x", "weight": "Quizzes", "baseHash": add.Hash}, "bad_request:")

	// The feed, then a sync that leaves one change behind for the next session.
	texts := ok(t, cs, "schedule_changes", map[string]any{"target": "google-calendar"}, nil)
	var feed schedule.Feed
	json.Unmarshal([]byte(texts[0]), &feed)
	if !feed.FirstSync || len(feed.Changes) != 16 || !strings.Contains(texts[1], "record_schedule_sync") {
		t.Fatalf("feed: %d changes, %v", len(feed.Changes), texts[1:])
	}
	ok(t, cs, "record_schedule_sync", map[string]any{"target": "google-calendar", "cursor": feed.Cursor, "events": map[string]string{a3.ID: "evt-a3"}}, nil)
	if strings.Contains(connectMCP(t, ts, key).InitializeResult().Instructions, "Calendar:") {
		t.Error("stale note while up to date")
	}
	ok(t, cs, "update_schedule_item", map[string]any{"id": a3.ID, "done": false, "baseHash": add.Hash}, nil)
	if ins := connectMCP(t, ts, key).InitializeResult().Instructions; !strings.Contains(ins, "google-calendar (1)") {
		t.Errorf("no stale note: %s", ins)
	}
	ro, _ := ts.createKey(s, "reader", true)
	if strings.Contains(connectMCP(t, ts, ro).InitializeResult().Instructions, "Calendar:") {
		t.Error("a read-only key was told to sync")
	}
	fails(t, cs, "record_schedule_sync", map[string]any{"target": "google-calendar", "cursor": feed.Cursor + 100}, "bad_request:")
}
