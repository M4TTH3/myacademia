package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/vault"
)

func TestMCPSyntaxCheck(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	const note = "Notes/Graphs.md"

	// A new note with Obsidian syntax is refused, says what to write, and is not made.
	msg := fails(t, cs, "write_file", map[string]any{"path": note, "content": "# Graphs\n\nSee [[Lectures]].\n"}, "bad_syntax:")
	if !strings.Contains(msg, "line 3") || !strings.Contains(msg, "{link}`Lectures`") || !strings.Contains(msg, "1 new syntax problem.") {
		t.Fatalf("message: %s", msg)
	}
	fails(t, cs, "read_file", map[string]any{"path": note}, "not_found:")
	fails(t, cs, "write_file", map[string]any{"path": note, "content": "{nope}`x`"}, "bad_syntax:")

	// Only notes are checked.
	ok(t, cs, "write_file", map[string]any{"path": "Notes/raw.txt", "content": "[[Lectures]] $x$"}, nil)

	// A note written before the syntax, through the web app, keeps its old problems through edits.
	h := ts.put(s, "", note, "# Graphs\n\nSee [[Lectures]].\n", "", http.StatusCreated).Hash
	var w struct{ Hash string }
	ok(t, cs, "edit_file", map[string]any{"path": note, "edits": []oneEdit{{"# Graphs", "# Graphs and {math}`G`", false}}, "baseHash": h}, &w)
	ok(t, cs, "write_file", map[string]any{"path": note, "content": "# Graphs\n\nStill [[Lectures]].\n", "baseHash": w.Hash}, &w)

	// But it cannot gain new ones, not even a second copy of one it has.
	fails(t, cs, "edit_file", map[string]any{"path": note, "edits": []oneEdit{{"Still", "[[Lectures]] still", false}}, "baseHash": w.Hash}, "bad_syntax:")
	fails(t, cs, "edit_file", map[string]any{"path": note, "edits": []oneEdit{{"Still", "$$x$$ still", false}}, "baseHash": w.Hash}, "bad_syntax:")
	var meta readMeta
	if texts := ok(t, cs, "read_file", map[string]any{"path": note}, &meta); meta.Hash != w.Hash || texts[1] != "# Graphs\n\nStill [[Lectures]].\n" {
		t.Fatalf("a refused edit changed the note: %+v %q", meta, texts)
	}

	// Lines may move around the problems it has.
	ok(t, cs, "edit_file", map[string]any{"path": note, "edits": []oneEdit{{"# Graphs\n\n", "# Graphs\n\nIntro {math}`G`.\n\n", false}}, "baseHash": w.Hash}, &w)

	// Fixing it is fine.
	ok(t, cs, "edit_file", map[string]any{"path": note, "edits": []oneEdit{{"[[Lectures]]", "{link}`Lectures`", false}}, "baseHash": w.Hash}, &w)

	// A file that becomes a note is checked as a new note, at the version
	// baseHash names.
	t1 := ts.put(s, "", "Notes/a.txt", "See [[Lectures]].", "", http.StatusCreated).Hash
	fails(t, cs, "move", map[string]any{"from": "Notes/a.txt", "to": "Notes/a.md", "baseHash": t1}, "bad_syntax:")
	t2 := ts.put(s, "", "Notes/b.txt", "See {link}`Lectures`.", "", http.StatusCreated).Hash
	fails(t, cs, "move", map[string]any{"from": "Notes/b.txt", "to": "Notes/b.md", "baseHash": t1}, "conflict:")
	ok(t, cs, "move", map[string]any{"from": "Notes/b.txt", "to": "Notes/b.md", "baseHash": t2}, nil)
	// A note may move, problems and all.
	ts.put(s, "", "Notes/c.md", "See [[Lectures]].", "", http.StatusCreated)
	ok(t, cs, "move", map[string]any{"from": "Notes/c.md", "to": "Notes/d.md", "baseHash": vault.HashBytes([]byte("See [[Lectures]]."))}, nil)

	// A stale base is a conflict, whatever the text.
	fails(t, cs, "write_file", map[string]any{"path": note, "content": "[[x]]", "baseHash": h}, "conflict:")

	// A long list is cut short.
	msg = fails(t, cs, "write_file", map[string]any{"path": note, "content": strings.Repeat("[[x]]\n\n", 12), "baseHash": w.Hash}, "bad_syntax:")
	if !strings.Contains(msg, "12 new syntax problems") || strings.Count(msg, "\nline ") != maxProblemsShown || !strings.HasSuffix(msg, "... and 2 more") {
		t.Fatalf("message: %s", msg)
	}
}

// Each MCP write is checked against the version its baseHash names, and
// lands only over that version, however the user's writes interleave.
func TestMCPSyntaxCheckRace(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, _ := ts.createKey(s, "claude", false)
	const note = "Race.md"
	const withOld, without = "# Race\n\n[[Old]]\n", "# Race\n\nNew\n"
	ts.put(s, "", note, without, "", http.StatusCreated)

	var wg sync.WaitGroup
	done := make(chan struct{})
	// The user flips the note between a version with an old problem and one without.
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			w := ts.do(req{method: "GET", path: api("files", note), session: s})
			var f fileResp
			json.Unmarshal(w.Body.Bytes(), &f)
			text := without
			if i%2 == 0 {
				text = withOld
			}
			ts.do(req{method: "PUT", path: api("files", note), session: s, body: map[string]string{"content": text, "baseHash": f.Hash}})
		}
	})

	var mu sync.Mutex
	wrote, refused := 0, 0
	var writers sync.WaitGroup
	for range 4 {
		cs := connectMCP(t, ts, key)
		writers.Go(func() {
			// At least 25 rounds, and on until both outcomes were seen.
			for i := 0; i < 1000; i++ {
				mu.Lock()
				both := wrote > 0 && refused > 0
				mu.Unlock()
				if i >= 25 && both {
					break
				}
				texts, failed := tryTool(cs, "read_file", map[string]any{"path": note})
				if failed || len(texts) < 2 {
					continue
				}
				var meta readMeta
				json.Unmarshal([]byte(texts[0]), &meta)
				// The hash names the text read, so the write lands only over it.
				if !vault.SameHash(meta.Hash, vault.HashBytes([]byte(texts[1]))) {
					t.Errorf("read %q with hash %s", texts[1], meta.Hash)
				}
				// Keeps the old link and adds a line: allowed only over a version that has it.
				res, failed := tryTool(cs, "write_file", map[string]any{"path": note, "content": withOld + "More\n", "baseHash": meta.Hash})
				mu.Lock()
				switch {
				case !failed:
					wrote++
					if !strings.Contains(texts[1], "[[Old]]") {
						t.Errorf("a write over %q, which has no [[Old]], was let through", texts[1])
					}
				case len(res) > 0 && strings.HasPrefix(res[0], "bad_syntax:"):
					refused++
					if strings.Contains(texts[1], "[[Old]]") {
						t.Errorf("a write over a version with [[Old]] was refused: %s", res[0])
					}
				case len(res) > 0 && strings.HasPrefix(res[0], "conflict:"):
				default:
					t.Errorf("write_file: %v", res)
				}
				mu.Unlock()
			}
		})
	}
	writers.Wait()
	close(done)
	wg.Wait()
	if wrote == 0 || refused == 0 {
		t.Errorf("the writes did not interleave: %d written, %d refused", wrote, refused)
	}
}

// tryTool calls a tool from any goroutine. A transport error counts as a failure.
func tryTool(cs *mcp.ClientSession, tool string, args map[string]any) ([]string, bool) {
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return []string{err.Error()}, true
	}
	var texts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, tc.Text)
		}
	}
	return texts, res.IsError
}
