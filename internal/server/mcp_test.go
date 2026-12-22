package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	mcpskills "github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/auth"
	"myacademia/internal/skills"
	"myacademia/internal/vault"
)

// bearer adds an API key to every request of an MCP client.
type bearer struct{ key string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.key)
	return http.DefaultTransport.RoundTrip(r)
}

// connectMCP connects the SDK's client to the test server's /mcp with key.
func connectMCP(t *testing.T, ts *testServer, key string) *mcp.ClientSession {
	t.Helper()
	hs := httptest.NewServer(ts.s)
	t.Cleanup(hs.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	if err := mcpskills.AddMethods(client); err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   hs.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{key}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// call runs a tool and returns its text blocks and whether it failed.
func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) ([]string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var texts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, tc.Text)
		}
	}
	return texts, res.IsError
}

// ok runs a tool that must succeed and decodes its first block into v.
func ok(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any, v any) []string {
	t.Helper()
	texts, failed := call(t, cs, tool, args)
	if failed {
		t.Fatalf("%s failed: %v", tool, texts)
	}
	if v != nil {
		if err := json.Unmarshal([]byte(texts[0]), v); err != nil {
			t.Fatalf("%s: decode %q: %v", tool, texts[0], err)
		}
	}
	return texts
}

// fails runs a tool that must fail with a message starting with prefix.
func fails(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any, prefix string) string {
	t.Helper()
	texts, failed := call(t, cs, tool, args)
	if !failed || len(texts) == 0 || !strings.HasPrefix(texts[0], prefix) {
		t.Fatalf("%s: want an error starting %q, got failed=%v %v", tool, prefix, failed, texts)
	}
	return texts[0]
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if len(tool.Description) < 40 {
			t.Errorf("%s: description too short to find", tool.Name)
		}
	}
	slices.Sort(names)
	return names
}

func TestMCPNeedsAKey(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	h := map[string]string{"Accept": "application/json, text/event-stream"}

	// No key, a wrong key and a browser session alone are all refused.
	expect(t, ts.do(req{method: "POST", path: "/mcp", body: body, header: h}), http.StatusUnauthorized)
	w := ts.do(req{method: "POST", path: "/mcp", body: body, header: h, key: "myac_not-a-real-key"})
	expect(t, w, http.StatusUnauthorized)
	if !strings.Contains(w.Header().Get("WWW-Authenticate"), "invalid_token") || strings.Contains(w.Body.String(), "not-a-real-key") {
		t.Fatalf("bad key: %v %s", w.Header(), w.Body)
	}
	expect(t, ts.do(req{method: "POST", path: "/mcp", body: body, header: h, session: s}), http.StatusUnauthorized)

	// The request log names the key, never the key itself.
	key, _ := ts.createKey(s, "claude", false)
	connectMCP(t, ts, key)
	if !strings.Contains(ts.logs.String(), `"actor":"key:claude"`) || strings.Contains(ts.logs.String(), key) {
		t.Fatalf("log: %s", ts.logs)
	}
}

func TestMCPRecoversPanics(t *testing.T) {
	ts := newTestServer(t)
	h := ts.s.recoverMiddleware(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		var m map[string]int
		m["x"] = 1
		return nil, nil
	})
	if _, err := h(context.Background(), "tools/call", nil); err != errInternal {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(ts.logs.String(), `"msg":"panic"`) || !strings.Contains(ts.logs.String(), "nil map") {
		t.Fatalf("log: %s", ts.logs)
	}
}

// A tool call that panics fails alone: the server goes on.
func TestMCPToolPanics(t *testing.T) {
	ts := newTestServer(t)
	key, _ := ts.createKey(ts.signIn(), "claude", false)
	cs := connectMCP(t, ts, key)
	ts.s.vault.Observe(func(_ context.Context, c vault.Change) {
		if c.Path == "boom.md" {
			panic("boom")
		}
	})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "write_file", Arguments: map[string]any{"path": "boom.md", "content": "x"}})
	if err == nil && !res.IsError {
		t.Fatal("the panic was not reported")
	}
	ok(t, cs, "write_file", map[string]any{"path": "after.md", "content": "x"}, nil)
}

func TestMCPInstructionsFit(t *testing.T) {
	// Clients cut instructions at 4,096 characters, notes added at connect time included.
	if n := len(mcpInstructions + mcpReadOnlyNote); n > 3000 {
		t.Fatalf("instructions are %d bytes", n)
	}
	stale := "\n\nCalendar: the schedule has changes these sync targets have not seen: google-calendar (12), another-target (3). Load the schedule-and-calendar skill and offer the user a sync."
	session := fmt.Sprintf("\n\nSession: %q is open for this key (last active 23 hours ago), so the files you read and change are recorded in it. "+
		"If this conversation continues it, read its recap (%s) first. If not, call close_session, or open_session for a new one.",
		strings.Repeat("x", 120), "Sessions/"+strings.Repeat("x", 80)+"/Recap.md")
	if n := len(mcpInstructions + stale + session); n > 4000 {
		t.Fatalf("instructions with notes are %d bytes", n)
	}
}

func TestMCPFileTools(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)

	want := []string{"add_schedule_item", "checkpoint", "close_session", "delete", "edit_file", "file_history", "get_links", "get_skill",
		"list_folder", "list_sessions", "move", "open_session", "query_schedule", "read_file", "read_slide", "record_schedule_sync", "resume_session",
		"schedule_changes", "search", "set_aliases", "status", "update_schedule_item", "upload_key", "write_file"}
	if got := toolNames(t, cs); !slices.Equal(got, want) {
		t.Fatalf("tools: %v", got)
	}

	const note = "Fall 2026/CS451/Q&A.md"
	var w struct {
		Hash    string
		Created bool
	}
	ok(t, cs, "write_file", map[string]any{"path": note, "content": "# Q&A\n\nQ. What is PageRank?\n"}, &w)
	if !w.Created || w.Hash == "" {
		t.Fatalf("write: %+v", w)
	}
	fails(t, cs, "write_file", map[string]any{"path": note, "content": "x"}, "exists:")

	var meta readMeta
	texts := ok(t, cs, "read_file", map[string]any{"path": note}, &meta)
	if meta.Hash != w.Hash || meta.TotalLines != 3 || meta.Lines != "1-3" || texts[1] != "# Q&A\n\nQ. What is PageRank?\n" {
		t.Fatalf("read: %+v %q", meta, texts)
	}

	// An edit needs the current hash, and a stale one says what it is now.
	msg := fails(t, cs, "edit_file", map[string]any{"path": note, "oldText": "PageRank?", "newText": "x", "baseHash": "stale"}, "conflict:")
	if !strings.Contains(msg, w.Hash) {
		t.Fatalf("conflict message: %s", msg)
	}
	var e struct{ Hash string }
	ok(t, cs, "edit_file", map[string]any{"path": note, "oldText": "PageRank?", "newText": "PageRank?\nA. A random surfer's stationary distribution.", "baseHash": w.Hash}, &e)
	fails(t, cs, "edit_file", map[string]any{"path": note, "oldText": "missing", "newText": "x", "baseHash": e.Hash}, "not_found:")
	// Text found twice says so, and changes nothing without replaceAll.
	fails(t, cs, "edit_file", map[string]any{"path": note, "oldText": "Q", "newText": "x", "baseHash": e.Hash}, "ambiguous:")
	ok(t, cs, "read_file", map[string]any{"path": note}, &meta)
	if meta.Hash != e.Hash {
		t.Fatal("a refused edit changed the file")
	}
	// The size is checked before the replacement is built.
	big := strings.Repeat("b", testMaxUpload/4)
	fails(t, cs, "edit_file", map[string]any{"path": note, "oldText": " ", "newText": big, "baseHash": e.Hash, "replaceAll": true}, "too_large:")

	// The web editor's lease makes the file busy for the key.
	expect(t, ts.do(req{method: "PUT", path: api("leases", note), session: s}), http.StatusOK)
	fails(t, cs, "write_file", map[string]any{"path": note, "content": "x", "baseHash": e.Hash}, "busy: the file is being edited by the user")
	ok(t, cs, "read_file", map[string]any{"path": note}, &meta)
	if meta.Lease == nil || meta.Lease.Holder != "web" {
		t.Fatalf("lease not shown: %+v", meta)
	}
	expect(t, ts.do(req{method: "DELETE", path: api("leases", note), session: s}), http.StatusNoContent)

	listing := ok(t, cs, "list_folder", map[string]any{"path": "", "recursive": true}, nil)[0]
	if !strings.Contains(listing, "Fall 2026/CS451/\n") || !strings.Contains(listing, note+"  ") {
		t.Fatalf("list: %s", listing)
	}
	var found struct{ Results []struct{ Path string } }
	ok(t, cs, "search", map[string]any{"query": "surfer"}, &found)
	if len(found.Results) != 1 || found.Results[0].Path != note {
		t.Fatalf("search: %+v", found)
	}
	ok(t, cs, "get_links", map[string]any{"path": note}, nil)

	// Saved history names the key.
	var cp struct{ Committed bool }
	ok(t, cs, "checkpoint", map[string]any{"message": "After the PageRank questions"}, &cp)
	var hist struct{ Versions []versionOut }
	ok(t, cs, "file_history", map[string]any{"path": note}, &hist)
	if !cp.Committed || len(hist.Versions) != 1 || hist.Versions[0].Title != "After the PageRank questions" ||
		!slices.Contains(hist.Versions[0].Changes, "edited by key:claude") {
		t.Fatalf("history: %+v %+v", cp, hist)
	}
	ok(t, cs, "read_file", map[string]any{"path": note, "version": hist.Versions[0].ID}, &meta)
	if meta.Hash != e.Hash {
		t.Fatalf("old version: %+v", meta)
	}

	var mv struct{ To string }
	ok(t, cs, "move", map[string]any{"from": note, "to": "Fall 2026/CS451/Questions.md", "baseHash": e.Hash}, &mv)
	var del struct{ TrashPath string }
	ok(t, cs, "delete", map[string]any{"path": mv.To, "baseHash": e.Hash}, &del)
	if del.TrashPath != ".trash/Fall 2026/CS451/Questions.md" {
		t.Fatalf("delete: %+v", del)
	}
	// Nothing is removed for good over MCP.
	fails(t, cs, "delete", map[string]any{"path": del.TrashPath, "baseHash": e.Hash}, "forbidden:")
	fails(t, cs, "read_file", map[string]any{"path": "../outside.txt"}, "bad_path:")
}

func TestMCPReadPages(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, _ := ts.createKey(s, "claude", false)
	var b strings.Builder
	for i := range 3000 {
		b.WriteString(strings.Repeat("x", 30))
		b.WriteString(string(rune('a' + i%26)))
		b.WriteString("\n")
	}
	ts.put(s, "", "big.md", b.String(), "", http.StatusCreated)
	cs := connectMCP(t, ts, key)

	var got strings.Builder
	offset := 1
	for range 10 {
		var meta readMeta
		texts := ok(t, cs, "read_file", map[string]any{"path": "big.md", "offset": offset}, &meta)
		if len(texts[1]) > maxPageBytes {
			t.Fatalf("page of %d bytes", len(texts[1]))
		}
		got.WriteString(texts[1])
		if meta.NextOffset == 0 {
			break
		}
		offset = meta.NextOffset
	}
	if got.String() != b.String() {
		t.Fatal("pages do not add up to the file")
	}
}

func TestMCPReadOnlyKey(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "a.md", "hello\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "reader", true)
	cs := connectMCP(t, ts, key)

	if got := toolNames(t, cs); !slices.Equal(got, []string{"file_history", "get_links", "get_skill", "list_folder", "list_sessions", "query_schedule", "read_file", "read_slide", "schedule_changes", "search", "status"}) {
		t.Fatalf("read-only tools: %v", got)
	}
	if !strings.Contains(cs.InitializeResult().Instructions, "read-only") {
		t.Fatal("instructions do not say the key is read-only")
	}
	ok(t, cs, "read_file", map[string]any{"path": "a.md"}, nil)
	// The write tools do not exist for it.
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "write_file", Arguments: map[string]any{"path": "b.md", "content": "x"}})
	if err == nil && !res.IsError {
		t.Fatal("a read-only key wrote a file")
	}
	// And each write tool refuses it again.
	ro := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &mcpauth.TokenInfo{
		Extra: map[string]any{principalKey: auth.Principal{Via: auth.ViaKey, KeyName: "reader", ReadOnly: true}}}}}
	if _, _, err := ts.s.toolWrite(context.Background(), ro, writeIn{Path: "b.md", Content: "x"}); !errors.Is(err, errReadOnly) {
		t.Fatalf("toolWrite with a read-only key: %v", err)
	}
	if _, _, err := ts.s.toolDelete(context.Background(), &mcp.CallToolRequest{}, deleteIn{Path: "a.md"}); !errors.Is(err, errReadOnly) {
		t.Fatalf("toolDelete with no key: %v", err)
	}
	if _, err := ts.s.vault.Stat("b.md"); err == nil {
		t.Fatal("b.md exists")
	}
}

func TestMCPSkills(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ctx := context.Background()
	if seeded, err := skills.Seed(ctx, ts.s.vault, "server"); err != nil || !seeded {
		t.Fatalf("seed: %v %v", seeded, err)
	}
	if seeded, _ := skills.Seed(ctx, ts.s.vault, "server"); seeded {
		t.Fatal("seeded twice")
	}
	ts.put(s, "", "Skills/how-i-learn/examples/latex.md", "$$x$$\n", "", http.StatusCreated)
	ts.put(s, "", "Skills/Bad Name/SKILL.md", "---\nname: Bad Name\ndescription: x\n---\n", "", http.StatusCreated)
	ts.put(s, "", "Skills/no-description/SKILL.md", "---\nname: no-description\n---\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "reader", true)
	cs := connectMCP(t, ts, key)

	// skills/list serves the valid ones, each verifiable against its files.
	var names []string
	for sk, err := range mcpskills.List(ctx, cs, nil, nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, sk.Frontmatter.Name())
		got, err := mcpskills.Get(ctx, cs, &mcpskills.GetSkillParams{URI: sk.URI})
		if err != nil {
			t.Fatal(err)
		}
		res, _ := got.Skill.Resources.List()
		for _, r := range res {
			rr, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: r.URI})
			if err != nil {
				t.Fatalf("read %s: %v", r.URI, err)
			}
			b := []byte(rr.Contents[0].Text)
			if r.URI == sk.URI {
				err = mcpskills.VerifySkillMD(got.Skill, b)
			} else {
				err = mcpskills.VerifyResource(got.Skill, r.URI, b)
			}
			if err != nil {
				t.Fatalf("verify %s: %v", r.URI, err)
			}
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"how-i-learn", "schedule-and-calendar", "slide-notes", "using-the-vault", "vault-over-http"}) {
		t.Fatalf("served skills: %v", names)
	}
	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://no-description/SKILL.md"}); err == nil {
		t.Fatal("an unserved skill was readable")
	}
	if _, err := mcpskills.Get(ctx, cs, &mcpskills.GetSkillParams{URI: "skill://nope/SKILL.md"}); err == nil {
		t.Fatal("got a skill that does not exist")
	}

	// The fallback tool lists every skill and returns one's text.
	var list struct {
		Skills []skills.Skill
	}
	ok(t, cs, "get_skill", nil, &list)
	if len(list.Skills) != 7 {
		t.Fatalf("get_skill list: %+v", list)
	}
	texts := ok(t, cs, "get_skill", map[string]any{"name": "how-i-learn"}, nil)
	if !strings.Contains(texts[0], "Skills/how-i-learn/examples/latex.md") || !strings.HasPrefix(texts[1], "---\nname: how-i-learn\n") {
		t.Fatalf("get_skill: %v", texts)
	}
	fails(t, cs, "get_skill", map[string]any{"name": "../Fall 2026"}, "not_found:")

	// The web app sees why a skill is not served.
	got := decode[struct{ Skills []skills.Skill }](t, ts.do(req{method: "GET", path: "/api/skills", session: s}))
	problems := map[string]string{}
	for _, sk := range got.Skills {
		problems[sk.Name] = sk.Problem
	}
	if problems["how-i-learn"] != "" || !strings.Contains(problems["Bad Name"], "lower-case") || !strings.Contains(problems["no-description"], "description") {
		t.Fatalf("problems: %v", problems)
	}
}
