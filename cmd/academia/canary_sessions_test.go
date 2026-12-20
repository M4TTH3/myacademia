package main

// Canary exercises for milestone 6 (learning sessions): the session routes,
// the session tools and the built-in skill. See the comment at the top of
// canary_test.go.

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// exerciseSessions opens a session over MCP, records reads and writes in
// it, names its files, attaches the web app's edits and resets the built-in
// skill. The canary goes where nothing is kept: a refused alias, the name of
// a session that does not exist, an unknown session to attach, a course
// filter, an empty write to the protected skill, and a query string.
func exerciseSessions(h *harness) {
	pw := h.password
	ctx := context.Background()
	cs := h.mcpConnect(h.agent)
	defer cs.Close()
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

	const title = "Canary questions"
	texts := call("open_session", map[string]any{"title": title, "course": "CS451"}, false)
	var opened struct {
		Session   struct{ ID, Recap, Folder string }
		RecapHash string
	}
	json.Unmarshal([]byte(texts[0]), &opened)
	call("open_session", map[string]any{"title": "Canary child", "parent": pw}, true)
	call("read_file", map[string]any{"path": notePath}, false)
	call("edit_file", map[string]any{"path": opened.Session.Recap, "oldText": "# " + title, "newText": "# " + title + "\n\n### What is the frontier?\nThe nodes found last round.", "baseHash": opened.RecapHash}, false)
	call("write_file", map[string]any{"path": opened.Session.Folder + "/frontier.svg", "content": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></svg>`}, false)
	call("set_aliases", map[string]any{"aliases": []map[string]string{{"path": notePath, "alias": "Notes/" + pw + "//"}}}, true)
	call("set_aliases", map[string]any{"aliases": []map[string]string{{"path": "Fall 2026/" + pw + ".md", "alias": "Notes/X"}}}, true)
	call("set_aliases", map[string]any{"aliases": []map[string]string{{"path": notePath, "alias": "Notes/Graphs"}}}, false)
	call("list_sessions", map[string]any{"course": pw}, false)
	call("list_sessions", nil, false)
	if msg := call("resume_session", map[string]any{"name": pw}, true); strings.Contains(msg[0], pw) {
		h.t.Fatalf("[%s] resume echoed the name", h.step)
	}
	call("close_session", map[string]any{"name": pw}, true)
	call("resume_session", map[string]any{"name": title}, false)

	// The web app reads the sessions, renames a file and attaches its edits.
	id := url.PathEscape(opened.Session.ID)
	h.expect(request{method: "GET", path: "/api/sessions", session: true}, 200)
	h.expect(request{method: "GET", path: "/api/sessions?file=" + url.QueryEscape(notePath), key: h.reader}, 200)
	h.expect(request{method: "GET", path: "/api/sessions?file=" + url.QueryEscape("../"+pw), session: true}, 400)
	h.expect(request{method: "GET", path: "/api/sessions/" + id, session: true}, 200)
	h.expect(request{method: "GET", path: "/api/sessions/no-such-session", key: h.agent}, 404)
	aliases := func(alias string) map[string]any {
		return map[string]any{"aliases": []map[string]string{{"path": notePath, "alias": alias}}}
	}
	h.expect(request{method: "POST", path: "/api/sessions/" + id + "/aliases", session: true, body: aliases(pw + "/../x")}, 400)
	h.expect(request{method: "POST", path: "/api/sessions/" + id + "/aliases", key: h.reader, body: aliases("Notes/Read")}, 403)
	h.expect(request{method: "POST", path: "/api/sessions/" + id + "/aliases", session: true, body: aliases("Notes/Graphs, rewritten")}, 200)
	h.expect(request{method: "POST", path: "/api/sessions/current", session: true, body: map[string]string{"session": pw}}, 404)
	h.expect(request{method: "POST", path: "/api/sessions/current", key: h.reader, body: map[string]string{"session": opened.Session.ID}}, 403)
	h.expect(request{method: "POST", path: "/api/sessions/current", session: true, body: map[string]string{"session": opened.Session.ID}}, 200)
	h.put("Fall 2026/CS451/Attached by the web.md", "# Mine\n", "", "", 201)
	h.expect(request{method: "POST", path: "/api/sessions/current", session: true, body: map[string]string{"session": ""}}, 200)

	// Tabs and panes, in the default workspace and in the session's. The
	// canary as a session, a path or a field is refused unechoed.
	tabs := func(paths ...string) map[string]any {
		var t []map[string]any
		for _, p := range paths {
			t = append(t, map[string]any{"path": p, "line": 12})
		}
		return map[string]any{"tabs": t, "main": map[string]any{"path": notePath, "line": 12}, "side": nil}
	}
	h.expect(request{method: "GET", path: "/api/workspace", session: true}, 200)
	h.expect(request{method: "GET", path: "/api/workspace", key: h.agent}, 403)
	h.expect(request{method: "PUT", path: "/api/workspace", session: true, body: map[string]any{"session": "", "baseVersion": 0, "workspace": tabs(notePath)}}, 200)
	h.expect(request{method: "PUT", path: "/api/workspace", session: true, body: map[string]any{"session": "", "baseVersion": 0, "workspace": tabs(notePath)}}, 409)
	h.expect(request{method: "PUT", path: "/api/workspace", session: true, body: map[string]any{"session": "", "baseVersion": 1, "workspace": tabs("../" + pw)}}, 400)
	h.expect(request{method: "PUT", path: "/api/workspace", session: true, body: map[string]any{"session": pw, "baseVersion": 0, "workspace": tabs()}}, 404)
	h.expect(request{method: "PUT", path: "/api/workspace", session: true, raw: `{"session":"","baseVersion":1,"` + pw + `":1}`}, 400)
	h.expect(request{method: "POST", path: "/api/workspace/enter", session: true, body: map[string]string{"session": pw}}, 404)
	h.expect(request{method: "POST", path: "/api/workspace/enter", key: h.agent, body: map[string]string{"session": ""}}, 403)
	h.expect(request{method: "POST", path: "/api/workspace/enter", session: true, body: map[string]string{"session": opened.Session.ID}}, 200)
	h.expect(request{method: "PUT", path: "/api/workspace", session: true, body: map[string]any{"session": opened.Session.ID, "baseVersion": 0, "workspace": tabs(notePath)}}, 200)
	h.expect(request{method: "POST", path: "/api/workspace/enter", session: true, body: map[string]string{"session": ""}}, 200)
	call("close_session", nil, false)

	// The built-in skill: never emptied, reset to its default.
	const skill = "Skills/session-recap/SKILL.md"
	hash := h.fileHash(skill)
	h.put(skill, "  \n", hash, "", 403)
	call("write_file", map[string]any{"path": skill, "content": "", "baseHash": hash}, true)
	h.expect(request{method: "DELETE", path: vp("files", skill) + "?baseHash=" + url.QueryEscape(pw), session: true}, 403)
	h.expect(request{method: "POST", path: "/api/skills/how-i-learn/reset", session: true}, 404)
	h.expect(request{method: "POST", path: "/api/skills/session-recap/reset", key: h.reader}, 403)
	h.expect(request{method: "POST", path: "/api/skills/session-recap/reset", session: true}, 200)
}
