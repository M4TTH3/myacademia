package main

// Canary exercises for milestone 4 (the Claude door): the MCP endpoint and
// served skills, driven by the MCP SDK's own client. See the comment at the
// top of canary_test.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	mcpskills "github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpNote = "Fall 2026/CS451/From Claude.md"

// edit is one replacement, as edit_file takes them.
func edit(old, new string) []map[string]string {
	return []map[string]string{{"oldText": old, "newText": new}}
}

// exerciseMCP connects as Claude would with the read-write and the
// read-only key, calls every tool and reads every served skill. The canary
// goes in a header on every MCP request, a wrong bearer token, a stale base
// hash, a version id, a search query and a slide's path.
func exerciseMCP(h *harness) {
	pw := h.password
	rpc := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	accept := "application/json, text/event-stream"
	h.expect(request{method: "POST", path: "/mcp", raw: rpc, header: map[string]string{"Accept": accept}}, 401)
	h.expect(request{method: "POST", path: "/mcp", raw: rpc, header: map[string]string{"Accept": accept, "Authorization": "Bearer " + pw}}, 401)
	h.expect(request{method: "POST", path: "/mcp", raw: rpc, header: map[string]string{"Accept": accept, "Authorization": "Bearer myac_" + pw}}, 401)
	h.expect(request{method: "POST", path: "/mcp", raw: rpc, header: map[string]string{"Accept": accept}, session: true}, 401)
	h.expect(request{method: "GET", path: "/api/skills", session: true}, 200)
	h.expect(request{method: "GET", path: "/api/skills", key: h.reader}, 200)

	ctx := context.Background()
	cs := h.mcpConnect(h.agent)
	call := func(tool string, args map[string]any, wantErr bool) []string {
		h.t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			h.t.Fatalf("[%s] %s: %v", h.step, tool, err)
		}
		var texts []string
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				texts = append(texts, t.Text)
			}
		}
		if res.IsError != wantErr {
			h.t.Fatalf("[%s] %s: isError %v, want %v: %v", h.step, tool, res.IsError, wantErr, texts)
		}
		return texts
	}
	hashIn := func(texts []string) string {
		var v struct{ Hash string }
		json.Unmarshal([]byte(texts[0]), &v)
		if v.Hash == "" {
			h.t.Fatalf("[%s] no hash in %v", h.step, texts)
		}
		return v.Hash
	}

	created := hashIn(call("write_file", map[string]any{"path": mcpNote, "content": "# From Claude\n\nQ. Why damping?\n"}, false))
	call("read_file", map[string]any{"path": mcpNote}, false)
	call("edit_file", map[string]any{"path": mcpNote, "edits": edit("damping?", "x"), "baseHash": pw}, true)
	call("edit_file", map[string]any{"path": mcpNote, "edits": edit(pw, "x"), "baseHash": created}, true)
	edited := hashIn(call("edit_file", map[string]any{"path": mcpNote, "edits": edit("damping?", "damping?\nA. So the walk never gets stuck."), "baseHash": created}, false))
	call("write_file", map[string]any{"path": mcpNote, "content": "x", "baseHash": pw}, true)
	call("search", map[string]any{"query": pw}, false)
	call("search", map[string]any{"query": "stuck", "path": "Fall 2026"}, false)
	call("search", map[string]any{"query": "stuck", "path": pw}, true)
	call("read_file", map[string]any{"path": "Fall 2026/" + pw + ".md"}, true)
	call("get_links", map[string]any{"path": notePath}, false)
	call("file_history", map[string]any{"path": notePath}, false)
	call("read_file", map[string]any{"path": notePath, "version": pw}, true)
	call("list_folder", map[string]any{"path": "Fall 2026", "recursive": true}, false)
	call("list_folder", map[string]any{}, false)

	// An upload key passes through Claude's context and must reach no log,
	// database, vault file or history. It works once. The canary as one
	// fails, and so does the canary as a folder.
	var up struct{ Key, URL string }
	json.Unmarshal([]byte(call("upload_key", map[string]any{"folder": "Fall 2026/CS451"}, false)[0]), &up)
	if up.Key == "" || up.URL == "" {
		h.t.Fatalf("[%s] upload_key gave %+v", h.step, up)
	}
	h.addSecret("upload key", up.Key)
	// The response that hands out the key is the one place it may appear.
	h.responses[len(h.responses)-2].allow = up.Key
	ct, body := multipartUpload(nil, map[string][]byte{"Images/from-claude.png": []byte("\x89PNG made-up")})
	upload := request{method: "POST", path: vp("upload", "Fall 2026/CS451"), key: up.Key, raw: body, header: map[string]string{"Content-Type": ct}}
	h.expect(upload, 200)
	h.expect(upload, 401)
	upload.key = "myup_" + pw
	h.expect(upload, 401)
	call("upload_key", map[string]any{"folder": "../" + pw}, true)
	call("read_file", map[string]any{"path": "Fall 2026/CS451/Slides/frontier.png"}, false)
	call("checkpoint", map[string]any{"message": "Canary checkpoint from Claude"}, false)
	moved := "Fall 2026/CS451/From Claude (moved).md"
	call("move", map[string]any{"from": mcpNote, "to": moved, "baseHash": pw}, true)
	call("move", map[string]any{"from": mcpNote, "to": moved, "baseHash": edited}, false)
	call("delete", map[string]any{"path": moved, "baseHash": pw}, true)
	call("delete", map[string]any{"path": moved, "baseHash": edited}, false)
	call("delete", map[string]any{"path": ".trash/" + moved, "baseHash": edited}, true)

	// The schedule and the calendar feed.
	sched := call("query_schedule", map[string]any{"course": "CS451", "courses": true}, false)
	var snap struct {
		Schedules []struct{ Hash string }
		Items     []struct{ ID, Title string }
	}
	json.Unmarshal([]byte(sched[0]), &snap)
	if len(snap.Schedules) != 1 || len(snap.Items) == 0 {
		h.t.Fatalf("[%s] query_schedule: %v", h.step, sched)
	}
	call("query_schedule", map[string]any{"from": pw}, true)
	call("add_schedule_item", map[string]any{"course": "CS451", "title": "A3 Inverted Index", "due": "2026-10-26", "baseHash": pw}, true)
	sh := hashIn(call("add_schedule_item", map[string]any{"course": "CS451", "title": "A3 Inverted Index", "due": "2026-10-26", "baseHash": snap.Schedules[0].Hash}, false))
	first := snap.Items[0].ID
	call("update_schedule_item", map[string]any{"id": first, "done": true, "baseHash": pw}, true)
	call("update_schedule_item", map[string]any{"id": first, "done": true, "baseHash": sh}, false)
	call("schedule_changes", map[string]any{"target": pw}, true)
	feed := call("schedule_changes", map[string]any{"target": "google-calendar"}, false)
	var cur struct{ Cursor int64 }
	json.Unmarshal([]byte(feed[0]), &cur)
	call("record_schedule_sync", map[string]any{"target": "google-calendar", "cursor": cur.Cursor + 1000, "events": map[string]any{first: pw}}, true)
	call("record_schedule_sync", map[string]any{"target": "google-calendar", "cursor": cur.Cursor, "events": map[string]any{first: "canary-event-mcp"}}, false)

	// Slides: a real deck, the made-up one, and the canary as a path.
	deck, err := os.ReadFile(filepath.Join("..", "..", "testdata", "sample-vault", "Fall 2026", "CS451", "Slides", "05 - Graphs.pdf"))
	if err != nil {
		h.t.Fatal(err)
	}
	h.upload("Fall 2026/CS451/Slides", nil, map[string][]byte{"06 - Real.pdf": deck}, 200)
	_, noPoppler := exec.LookPath("pdftoppm")
	call("read_slide", map[string]any{"path": "Fall 2026/CS451/Slides/06 - Real.pdf", "page": 2}, noPoppler != nil)
	call("read_file", map[string]any{"path": "Fall 2026/CS451/Slides/06 - Real.pdf", "limit": 2}, false)
	call("read_slide", map[string]any{"path": "Fall 2026/CS451/Slides/06 - Real.pdf", "page": 99}, true)
	call("read_slide", map[string]any{"path": "Fall 2026/CS451/Slides/05 - Graphs.pdf", "page": 1}, true)
	call("read_slide", map[string]any{"path": pw + ".pdf", "page": 1}, true)

	// Status: changes since the key was last here, the session and the calendar.
	status := call("status", nil, false)
	if !strings.Contains(status[0], `"since":"this key was created"`) {
		h.t.Fatalf("[%s] status: %v", h.step, status)
	}

	// Skills, through the extension and through the fallback tool.
	call("get_skill", nil, false)
	call("get_skill", map[string]any{"name": "how-i-learn"}, false)
	n := 0
	for sk, err := range mcpskills.List(ctx, cs, nil, nil) {
		if err != nil {
			h.t.Fatalf("[%s] skills/list: %v", h.step, err)
		}
		got, err := mcpskills.Get(ctx, cs, &mcpskills.GetSkillParams{URI: sk.URI})
		if err != nil {
			h.t.Fatalf("[%s] skills/get: %v", h.step, err)
		}
		rr, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: sk.URI})
		if err != nil || mcpskills.VerifySkillMD(got.Skill, []byte(rr.Contents[0].Text)) != nil {
			h.t.Fatalf("[%s] %s does not verify: %v", h.step, sk.URI, err)
		}
		n++
	}
	if n == 0 {
		h.t.Fatalf("[%s] no skills served", h.step)
	}

	// A read-only key reads and gets no write tools.
	ro := h.mcpConnect(h.reader)
	tools, err := ro.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 12 {
		h.t.Fatalf("[%s] read-only tools: %v %v", h.step, tools, err)
	}
	for tool, args := range map[string]map[string]any{
		"read_file":  {"path": notePath},
		"read_slide": {"path": "Fall 2026/CS451/Slides/06 - Real.pdf", "page": 1},
		"status":     nil,
	} {
		if _, err := ro.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args}); err != nil {
			h.t.Fatal(err)
		}
	}
	res, err := ro.CallTool(ctx, &mcp.CallToolParams{Name: "write_file", Arguments: map[string]any{"path": "Fall 2026/ro.md", "content": "x"}})
	if err == nil && !res.IsError {
		h.t.Fatalf("[%s] a read-only key wrote over MCP", h.step)
	}
	cs.Close()
	ro.Close()
}

// mcpConnect connects the SDK's client with key. Every request also carries
// the canary in a header, and every response is kept for the scan.
func (h *harness) mcpConnect(key string) *mcp.ClientSession {
	h.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "canary", Version: "1"}, nil)
	if err := mcpskills.AddMethods(client); err != nil {
		h.t.Fatal(err)
	}
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   h.base + "/mcp",
		HTTPClient: &http.Client{Transport: &recorder{h: h, key: key}},
	}, nil)
	if err != nil {
		h.t.Fatalf("[%s] connect: %v", h.step, err)
	}
	return cs
}

type recorder struct {
	h   *harness
	key string
	mu  sync.Mutex
	n   int
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+r.key)
	req.Header.Set("X-Canary", r.h.password)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	var hb bytes.Buffer
	resp.Header.Write(&hb)
	r.mu.Lock()
	r.n++
	where := fmt.Sprintf("MCP response %d to %s (%s)", r.n, req.Method, strings.TrimPrefix(req.URL.Path, "/"))
	r.h.responses = append(r.h.responses, artifact{where: where + " body", data: body}, artifact{where: where + " headers", data: hb.Bytes()})
	r.mu.Unlock()
	return resp, nil
}
