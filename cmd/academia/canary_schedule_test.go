package main

// Canary exercises for milestone 5 (the schedule): the schedule API. See the comment at the top of canary_test.go.

import (
	"encoding/json"
	"net/url"
)

const (
	schedulePath = "Fall 2026/Schedule.md"
	scheduleV1   = "# Fall 2026\n\n:::{schedule:course code=CS451} Distributed Computing\n```{schedule:info}\nweight: Assignments | 40%\nweight: Midterm | 25%\n```\n\n- Office hours: Tue 3:00 pm\n\n- [ ] A1 MapReduce {due}`2026-10-05` {weight}`Assignments`\n- [ ] Midterm {due}`2026-11-10` {time}`19:00` {weight}`Midterm`\n:::\n"
)

// exerciseSchedule writes a schedule, queries it and ticks items. The canary
// goes in query strings, a title and a stale base hash. The MCP exercise adds
// items and syncs a calendar.
func exerciseSchedule(h *harness) {
	pw := h.password
	q := url.QueryEscape(pw)
	hash := h.put(schedulePath, scheduleV1, "", "", 201).Hash

	h.expect(request{method: "GET", path: "/api/schedule", session: true}, 200)
	h.expect(request{method: "GET", path: "/api/schedule?status=open&course=CS451&from=2026-09-01&to=2026-12-31", key: h.agent}, 200)
	h.expect(request{method: "GET", path: "/api/schedule?course=" + q, session: true}, 200)
	h.expect(request{method: "GET", path: "/api/schedule?from=" + q + "&status=" + q, session: true}, 400)
	h.expect(request{method: "GET", path: "/api/schedule", key: h.reader}, 200)

	_, data := h.expect(request{method: "GET", path: "/api/schedule", session: true}, 200)
	var snap struct{ Items []struct{ ID string } }
	json.Unmarshal(data, &snap)
	if len(snap.Items) != 2 {
		h.t.Fatalf("[%s] schedule: %s", h.step, data)
	}

	// Tick it off.
	item := "/api/schedule/items/" + snap.Items[0].ID
	h.expect(request{method: "POST", path: item, session: true, body: map[string]any{"done": true, "title": pw, "baseHash": pw}}, 409)
	h.expect(request{method: "POST", path: item, session: true, body: map[string]any{"due": "2026-13-01", "baseHash": hash}}, 400)
	h.expect(request{method: "POST", path: "/api/schedule/items/0123456789abcdef", session: true, body: map[string]any{"done": true, "baseHash": hash}}, 404)
	h.expect(request{method: "POST", path: "/api/schedule/items/not-an-id", session: true, body: map[string]any{"done": true}}, 404)
	h.expect(request{method: "POST", path: item, key: h.reader, body: map[string]any{"done": true, "baseHash": hash}}, 403)
	h.expect(request{method: "POST", path: item, session: true, body: map[string]any{"done": true, "baseHash": hash}}, 200)
}
