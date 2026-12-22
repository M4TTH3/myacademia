package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"myacademia/internal/auth"
	"myacademia/internal/vault"
)

// uploadAs uploads with a bearer token in place of a session.
func (ts *testServer) uploadAs(token, folder string, fields, files map[string]string) *httptest.ResponseRecorder {
	ts.t.Helper()
	ct, body := multipartBody(ts.t, fields, files)
	r := httptest.NewRequest("POST", api("upload", folder), body)
	r.Header.Set("Content-Type", ct)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	ts.s.ServeHTTP(w, r)
	return w
}

// File names may hold subfolders, which are created. Names that leave the
// folder or repeat are refused.
func TestUploadSubfolders(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	w := ts.upload(s, "Fall 2026/CS451", nil, map[string]string{"Slides/05 - Graphs.pdf": "%PDF", "Images/2/a.png": "PNG", "top.png": "PNG"})
	expect(t, w, http.StatusOK)
	for _, p := range []string{"Fall 2026/CS451/Slides/05 - Graphs.pdf", "Fall 2026/CS451/Images/2/a.png", "Fall 2026/CS451/top.png"} {
		expect(t, ts.do(req{method: "GET", path: api("files", p), session: s}), http.StatusOK)
	}
	// A refusal names the file as it was sent.
	w = ts.upload(s, "Fall 2026/CS451", nil, map[string]string{"Slides/05 - Graphs.pdf": "%PDF 2"})
	expect(t, w, http.StatusConflict)
	if p := decode[problem](t, w); len(p.Files) != 1 || p.Files[0].Name != "Slides/05 - Graphs.pdf" {
		t.Fatalf("refused: %s", w.Body)
	}
	// baseHashes are keyed by the same name.
	hash := vault.HashBytes([]byte("%PDF"))
	bases, _ := json.Marshal(map[string]string{"Slides/05 - Graphs.pdf": hash})
	expect(t, ts.upload(s, "Fall 2026/CS451", map[string]string{"baseHashes": string(bases)}, map[string]string{"Slides/05 - Graphs.pdf": "%PDF 2"}), http.StatusOK)

	for _, name := range []string{"../STAT341/x.png", "a/../../x.png", "/abs.png", "a//b.png", `a\b.png`, ".jj/x", "a/./b.png"} {
		w := ts.upload(s, "Fall 2026/CS451", nil, map[string]string{name: "x"})
		if w.Code != http.StatusBadRequest {
			t.Errorf("%q: %d %s", name, w.Code, w.Body)
		}
	}
	expect(t, ts.do(req{method: "GET", path: api("files", "Fall 2026/STAT341/x.png"), session: s}), http.StatusNotFound)
}

func TestUploadKey(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, k := ts.createKey(s, "claude", false)
	reader, _ := ts.createKey(s, "reader", true)
	cs := connectMCP(t, ts, key)
	fresh := func(folder string) (out struct{ Key, URL, ExpiresAt string }) {
		t.Helper()
		ok(t, cs, "upload_key", map[string]any{"folder": folder}, &out)
		return out
	}

	first := fresh("Fall 2026/CS451")
	if !strings.HasPrefix(first.Key, auth.UploadPrefix) || !strings.HasSuffix(first.URL, "/api/upload/Fall%202026/CS451") || first.ExpiresAt == "" {
		t.Fatalf("upload_key: %+v", first)
	}

	// One request creates every file, subfolders included.
	w := ts.uploadAs(first.Key, "Fall 2026/CS451", nil, map[string]string{"Slides/05 - Graphs.pdf": "%PDF", "Images/a.png": "PNG"})
	expect(t, w, http.StatusOK)
	expect(t, ts.do(req{method: "GET", path: api("files", "Fall 2026/CS451/Images/a.png"), session: s}), http.StatusOK)
	// It works once.
	expect(t, ts.uploadAs(first.Key, "Fall 2026/CS451", nil, map[string]string{"b.png": "x"}), http.StatusUnauthorized)

	// Below its folder is fine. Elsewhere, including a name that only starts
	// the same, is refused, and the key is spent either way.
	expect(t, ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451/Deep", nil, map[string]string{"x.png": "x"}), http.StatusOK)
	other := fresh("Fall 2026/CS451").Key
	expect(t, ts.uploadAs(other, "Fall 2026/STAT341", nil, map[string]string{"x.png": "x"}), http.StatusForbidden)
	expect(t, ts.uploadAs(other, "Fall 2026/CS451", nil, map[string]string{"x.png": "x"}), http.StatusUnauthorized)
	expect(t, ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS4510", nil, map[string]string{"x.png": "x"}), http.StatusForbidden)
	expect(t, ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", nil, map[string]string{"../x.png": "x"}), http.StatusBadRequest)

	// Replacing needs the hash the file has now. A refusal tells an upload
	// key no hash, so a leaked one cannot learn what to replace.
	w = ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", nil, map[string]string{"Images/a.png": "PNG 2"})
	expect(t, w, http.StatusConflict)
	if p := decode[problem](t, w); len(p.Files) != 1 || p.Files[0].Code != "exists" || p.Files[0].CurrentHash != "" || !strings.Contains(p.Files[0].Error, "baseHashes") {
		t.Fatalf("refused: %s", w.Body)
	}
	stale, _ := json.Marshal(map[string]string{"Images/a.png": vault.HashBytes([]byte("old"))})
	w = ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", map[string]string{"baseHashes": string(stale)}, map[string]string{"Images/a.png": "PNG 2"})
	expect(t, w, http.StatusConflict)
	if p := decode[problem](t, w); len(p.Files) != 1 || p.Files[0].Code != "conflict" || p.Files[0].CurrentHash != "" {
		t.Fatalf("refused: %s", w.Body)
	}
	bases, _ := json.Marshal(map[string]string{"Images/a.png": vault.HashBytes([]byte("PNG"))})
	expect(t, ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", map[string]string{"baseHashes": string(bases)}, map[string]string{"Images/a.png": "PNG 2"}), http.StatusOK)
	if w := ts.do(req{method: "GET", path: api("raw", "Fall 2026/CS451/Images/a.png"), session: s}); w.Body.String() != "PNG 2" {
		t.Fatalf("replaced file reads %q", w.Body)
	}

	// Not while the user has it open in the editor, even with the right hash.
	open := "Fall 2026/CS451/Images/a.png"
	expect(t, ts.do(req{method: "PUT", path: api("leases", open), session: s}), http.StatusOK)
	bases, _ = json.Marshal(map[string]string{"Images/a.png": vault.HashBytes([]byte("PNG 2"))})
	w = ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", map[string]string{"baseHashes": string(bases)}, map[string]string{"Images/a.png": "PNG 3"})
	if p := decode[problem](t, w); w.Code < 400 || len(p.Files) != 1 || p.Files[0].Code != "busy" {
		t.Fatalf("refused: %d %s", w.Code, w.Body)
	}
	if w := ts.do(req{method: "GET", path: api("raw", open), session: s}); w.Body.String() != "PNG 2" {
		t.Fatalf("a file open in the editor was replaced with %q", w.Body)
	}
	expect(t, ts.do(req{method: "DELETE", path: api("leases", open), session: s}), http.StatusNoContent)

	// A note is checked as Claude's writes over MCP are, and nothing is
	// written. The user's own uploads are not checked.
	w = ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", nil, map[string]string{"ok.png": "x", "Notes/Graphs.md": "See [[Lectures]]."})
	expect(t, w, http.StatusBadRequest)
	if p := decode[problem](t, w); p.Code != "bad_syntax" || !strings.Contains(p.Error, "Notes/Graphs.md: nothing was written") || !strings.Contains(p.Error, "{link}`Lectures`") {
		t.Fatalf("refused: %s", w.Body)
	}
	expect(t, ts.do(req{method: "GET", path: api("files", "Fall 2026/CS451/ok.png"), session: s}), http.StatusNotFound)
	expect(t, ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", nil, map[string]string{"Notes/Graphs.md": "See {link}`Lectures`."}), http.StatusOK)
	expect(t, ts.upload(s, "Fall 2026/CS451", nil, map[string]string{"Notes/Old.md": "See [[Lectures]]."}), http.StatusOK)
	// A replaced note may keep the problems it had, but not gain any.
	old, _ := json.Marshal(map[string]string{"Notes/Old.md": vault.HashBytes([]byte("See [[Lectures]]."))})
	w = ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", map[string]string{"baseHashes": string(old)}, map[string]string{"Notes/Old.md": "See [[Lectures]] and [[Graphs]]."})
	refused(t, w, http.StatusBadRequest, "bad_syntax")
	expect(t, ts.uploadAs(fresh("Fall 2026/CS451").Key, "Fall 2026/CS451", map[string]string{"baseHashes": string(old)}, map[string]string{"Notes/Old.md": "See [[Lectures]], then {link}`Graphs`."}), http.StatusOK)

	// Not in Skills, where files become Claude's instructions, nor in hidden
	// folders, even with the root as scope.
	for _, name := range []string{"Skills/evil/SKILL.md", ".obsidian/app.json", "Fall 2026/.trash/x.png", "Fall 2026/.hidden.md"} {
		w := ts.uploadAs(fresh("").Key, "", nil, map[string]string{name: "x"})
		if w.Code != http.StatusForbidden {
			t.Errorf("%q: %d %s", name, w.Code, w.Body)
		}
	}
	expect(t, ts.uploadAs(fresh("Skills").Key, "Skills", nil, map[string]string{"x.md": "x"}), http.StatusForbidden)

	// Only the upload route takes an upload key, and a wrong route does not
	// spend it.
	spare := fresh("").Key
	expect(t, ts.do(req{method: "GET", path: api("files", "Fall 2026/CS451/Images/a.png"), key: spare}), http.StatusUnauthorized)
	expect(t, ts.do(req{method: "PUT", path: api("files", "x.md"), key: spare, body: map[string]string{"content": "x"}}), http.StatusUnauthorized)
	expect(t, ts.do(req{method: "POST", path: "/mcp", key: spare, body: map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}}), http.StatusUnauthorized)
	expect(t, ts.uploadAs(spare, "", nil, map[string]string{"root.png": "x"}), http.StatusOK)

	// Read-only keys get no upload_key tool.
	if slices.Contains(toolNames(t, connectMCP(t, ts, reader)), "upload_key") {
		t.Fatal("read-only key has upload_key")
	}

	// Revoking the API key ends its upload keys.
	pending := fresh("").Key
	expect(t, ts.do(req{method: "DELETE", path: fmt.Sprintf("/api/keys/%d", k.ID), session: s}), http.StatusNoContent)
	expect(t, ts.uploadAs(pending, "", nil, map[string]string{"late.png": "x"}), http.StatusUnauthorized)

	// History and the log name the API key, never the upload key.
	if _, err := ts.hist.Commit(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	hist := ts.do(req{method: "GET", path: api("history", "Fall 2026/CS451/Images/a.png"), session: s})
	if !strings.Contains(hist.Body.String(), `{"actor":"key:claude","did":"created"}`) {
		t.Fatalf("history: %s", hist.Body)
	}
	if !strings.Contains(ts.logs.String(), `"route":"POST /api/upload/{path...}","status":200,`) ||
		!strings.Contains(ts.logs.String(), `"actor":"key:claude"`) || strings.Contains(ts.logs.String(), auth.UploadPrefix) {
		t.Fatalf("log: %s", ts.logs)
	}
}
