package main

// Canary exercises for milestone 5 (the schedule): the schedule API and the
// calendar change feed. See the comment at the top of canary_test.go.

import (
	"encoding/json"
	"net/url"
)

const (
	schedulePath = "Fall 2026/Schedule.md"
	scheduleV1   = "# Fall 2026\n\n:::{schedule:course code=CS451} Distributed Computing\n```{schedule:info}\nweight: Assignments | 40%\nweight: Midterm | 25%\n```\n\n- Office hours: Tue 3:00 pm\n\n- [ ] A1 MapReduce {due}`2026-10-05` {weight}`Assignments`\n- [ ] Midterm {due}`2026-11-10` {time}`19:00` {weight}`Midterm`\n:::\n"
)

type scheduleItem struct {
	Item struct{ ID string }
	File struct{ Hash string }
}

// exerciseSchedule writes a schedule, queries it, adds and ticks items and
// syncs a calendar target. The canary goes in query strings, a stale base
// hash, a path that is not a schedule, a target name and an event id sent
// with a cursor the server refuses.
func exerciseSchedule(h *harness) {
	pw := h.password
	q := url.QueryEscape(pw)
	hash := h.put(schedulePath, scheduleV1, "", "", 201).Hash

	h.expect(request{method: "GET", path: "/api/schedule", session: true}, 200)
	h.expect(request{method: "GET", path: "/api/schedule?status=open&course=CS451&from=2026-09-01&to=2026-12-31", key: h.agent}, 200)
	h.expect(request{method: "GET", path: "/api/schedule?course=" + q, session: true}, 200)
	h.expect(request{method: "GET", path: "/api/schedule?from=" + q + "&status=" + q, session: true}, 400)
	h.expect(request{method: "GET", path: "/api/schedule", key: h.reader}, 200)

	// Add an item, refused first with the canary where it must not land.
	add := map[string]any{"course": "CS451", "title": "A2 PageRank", "due": "2026-10-19", "time": "4:00 pm"}
	h.expect(request{method: "POST", path: "/api/schedule/items", session: true, body: with(add, "baseHash", pw)}, 409)
	h.expect(request{method: "POST", path: "/api/schedule/items", session: true, body: with(with(add, "baseHash", hash), "path", pw)}, 400)
	h.expect(request{method: "POST", path: "/api/schedule/items", session: true, body: with(with(add, "baseHash", hash), "course", "MATH999")}, 404)
	h.expect(request{method: "POST", path: "/api/schedule/items", key: h.reader, body: with(add, "baseHash", hash)}, 403)
	_, data := h.expect(request{method: "POST", path: "/api/schedule/items", key: h.agent, body: with(add, "baseHash", hash)}, 201)
	var added scheduleItem
	json.Unmarshal(data, &added)
	if added.Item.ID == "" || added.File.Hash == "" {
		h.t.Fatalf("[%s] add: %s", h.step, data)
	}

	// Tick it off.
	item := "/api/schedule/items/" + added.Item.ID
	h.expect(request{method: "POST", path: item, session: true, body: map[string]any{"done": true, "title": pw, "baseHash": pw}}, 409)
	h.expect(request{method: "POST", path: item, session: true, body: map[string]any{"due": "2026-13-01", "baseHash": added.File.Hash}}, 400)
	h.expect(request{method: "POST", path: "/api/schedule/items/0123456789abcdef", session: true, body: map[string]any{"done": true, "baseHash": added.File.Hash}}, 404)
	h.expect(request{method: "POST", path: "/api/schedule/items/not-an-id", session: true, body: map[string]any{"done": true}}, 404)
	h.expect(request{method: "POST", path: item, key: h.reader, body: map[string]any{"done": true, "baseHash": added.File.Hash}}, 403)
	h.expect(request{method: "POST", path: item, session: true, body: map[string]any{"done": true, "baseHash": added.File.Hash}}, 200)

	// The change feed for a calendar, and its sync.
	h.expect(request{method: "GET", path: "/api/schedule/changes?target=" + q, session: true}, 400)
	h.expect(request{method: "GET", path: "/api/schedule/changes", key: h.agent}, 400)
	_, data = h.expect(request{method: "GET", path: "/api/schedule/changes?target=google-calendar", key: h.reader}, 200)
	var feed struct {
		Cursor  int64
		Changes []struct{ Item struct{ ID string } }
	}
	json.Unmarshal(data, &feed)
	if len(feed.Changes) != 3 {
		h.t.Fatalf("[%s] feed: %s", h.step, data)
	}
	events := map[string]string{}
	for i, c := range feed.Changes {
		events[c.Item.ID] = "canary-event-" + string(rune('a'+i))
	}
	h.expect(request{method: "POST", path: "/api/schedule/sync", session: true, body: map[string]any{"target": pw, "cursor": feed.Cursor}}, 400)
	h.expect(request{method: "POST", path: "/api/schedule/sync", session: true, body: map[string]any{"target": "google-calendar", "cursor": feed.Cursor, "events": map[string]string{pw: "x"}}}, 400)
	h.expect(request{method: "POST", path: "/api/schedule/sync", session: true, body: map[string]any{"target": "google-calendar", "cursor": feed.Cursor + 1000, "events": map[string]string{added.Item.ID: pw}}}, 400)
	h.expect(request{method: "POST", path: "/api/schedule/sync", key: h.reader, body: map[string]any{"target": "google-calendar", "cursor": feed.Cursor}}, 403)
	h.expect(request{method: "POST", path: "/api/schedule/sync", key: h.agent, body: map[string]any{"target": "google-calendar", "cursor": feed.Cursor, "events": events}}, 200)
	h.expect(request{method: "GET", path: "/api/schedule/changes?target=google-calendar", session: true}, 200)
}

// with returns a copy of m with k set to v.
func with(m map[string]any, k string, v any) map[string]any {
	out := map[string]any{k: v}
	for mk, mv := range m {
		if mk != k {
			out[mk] = mv
		}
	}
	return out
}
