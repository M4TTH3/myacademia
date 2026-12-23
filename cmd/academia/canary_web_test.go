package main

// Canary exercises for milestone 3 (the web app): the live event stream.
// See the comment at the top of canary_test.go.

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const eventsNote = "Fall 2026/CS451/Live note.md"

// exerciseEvents opens the event stream as the browser does (session
// cookie) and as an agent might (API key), makes changes with the agent's
// key, and reads them back from the stream. Credentials are also sent in
// the query string, where they must be neither used nor recorded.
func exerciseEvents(h *harness) {
	pw := h.password
	h.expect(request{method: "GET", path: "/api/events"}, 401)
	h.expect(request{method: "GET", path: "/api/events?key=" + url.QueryEscape(pw)}, 401)
	h.expect(request{method: "GET", path: "/api/events", header: map[string]string{"Authorization": "Bearer " + pw}}, 401)

	// The browser's stream sees an agent's create, write and delete.
	h.stream(func(next func() string) {
		f := h.put(eventsNote, "# Live\n", "", h.agent, 201)
		h.waitFor(next, `"op":"create"`, `"actor":"key:canary agent"`, f.Hash)
		g := h.put(eventsNote, "# Live\n\nMore.\n", f.Hash, h.agent, 200)
		h.waitFor(next, `"op":"write"`, g.Hash)
		h.expect(request{method: "DELETE", path: vp("files", eventsNote) + "?baseHash=" + g.Hash, key: h.agent}, 200)
		h.waitFor(next, `"op":"delete"`, `"to":".trash/`)
	}, request{session: true})

	// Claude shows a slide. The browser hears an id and claims the place, and
	// reports what it has in view. The canary goes in a bad claim, a bad
	// report and a heading that is not there.
	ctx := context.Background()
	cs := h.mcpConnect(h.agent)
	defer cs.Close()
	tool := func(name string, args map[string]any) *mcp.CallToolResult {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			h.t.Fatalf("[%s] %s: %v", h.step, name, err)
		}
		return res
	}
	h.stream(func(next func() string) {
		shown := make(chan *mcp.CallToolResult, 1)
		go func() { shown <- tool("show", map[string]any{"path": notePath, "line": 1}) }()
		var id string
		for id == "" {
			if l := next(); strings.HasPrefix(l, `data: {"id":`) {
				id = strings.Split(l, `"`)[3]
			}
		}
		h.expect(request{method: "POST", path: "/api/show/" + id + "/claim", session: true, raw: `{"` + pw + `":1}`}, 400)
		h.expect(request{method: "POST", path: "/api/show/" + id + "/claim", session: true, body: map[string]any{"offered": false}}, 200)
		if res := <-shown; res.IsError {
			h.t.Fatalf("[%s] show failed", h.step)
		}
	}, request{session: true})
	if res := tool("show", map[string]any{"path": notePath, "heading": pw}); !res.IsError || strings.Contains(res.Content[0].(*mcp.TextContent).Text, pw) {
		h.t.Fatalf("[%s] a heading that is not there: %v", h.step, res.Content)
	}
	view := func(name string) map[string]any {
		return map[string]any{"window": pw, "visible": true, "main": map[string]any{"path": notePath, "line": 1, "name": name}}
	}
	h.expect(request{method: "PUT", path: "/api/viewing", session: true, body: view(pw)}, 400)
	h.expect(request{method: "PUT", path: "/api/viewing", session: true, body: view("")}, 204)
	h.expect(request{method: "PUT", path: "/api/viewing", key: h.agent, body: view("")}, 403)
	tool("viewing", nil)

	// A read-only key may watch too. Reading changes nothing.
	h.stream(func(next func() string) {
		h.expect(request{method: "POST", path: vp("folders", "Fall 2026/CS451/Live folder"), session: true}, 201)
		h.waitFor(next, `"op":"mkdir"`, `"actor":"web"`)
	}, request{key: h.reader})
}

// stream opens GET /api/events with r's credentials, runs fn with a reader
// of the stream's lines, then closes the stream. Everything read is kept as
// a response artifact for the scan.
func (h *harness) stream(fn func(next func() string), r request) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", h.base+"/api/events?window="+url.QueryEscape(h.password), nil)
	if err != nil {
		h.t.Fatal(err)
	}
	if r.session {
		req.AddCookie(h.session)
	}
	if r.key != "" {
		req.Header.Set("Authorization", "Bearer "+r.key)
	}
	client := &http.Client{} // no overall timeout: the stream stays open
	resp, err := client.Do(req)
	if err != nil {
		h.t.Fatalf("[%s] open event stream: %v", h.step, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		h.t.Fatalf("[%s] event stream: %d %s", h.step, resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	var seen bytes.Buffer
	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	next := func() string {
		select {
		case l, ok := <-lines:
			if !ok {
				h.t.Fatalf("[%s] event stream ended early", h.step)
			}
			seen.WriteString(l + "\n")
			return l
		case <-ctx.Done():
			h.t.Fatalf("[%s] timed out reading the event stream; read so far:\n%s", h.step, seen.String())
			return ""
		}
	}
	fn(next)
	cancel()
	var hb bytes.Buffer
	resp.Header.Write(&hb)
	where := "event stream (" + h.step + ")"
	h.responses = append(h.responses, artifact{where: where + " body", data: seen.Bytes()}, artifact{where: where + " headers", data: hb.Bytes()})
}

// waitFor reads stream lines until a data line contains every one of want.
func (h *harness) waitFor(next func() string, want ...string) {
	h.t.Helper()
	for {
		l := next()
		if !strings.HasPrefix(l, "data: ") {
			continue
		}
		ok := true
		for _, w := range want {
			ok = ok && strings.Contains(l, w)
		}
		if ok {
			return
		}
	}
}
