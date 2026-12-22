package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"myacademia/internal/pdf/pdftest"
	"myacademia/internal/vault"
)

func TestMCPSearch(t *testing.T) {
	ts := newTestServer(t, withPoppler(t))
	s := ts.signIn()
	ts.put(s, "", "CS451/Graphs.md", "# Graphs\n\nIntro.\n\n## PageRank\n\nThe surfer teleports.\n\n## Paths\n\nDijkstra & friends.\n", "", http.StatusCreated)
	ts.put(s, "", "CS486/Walks.md", "# Walks\n\nA surfer walks.\n", "", http.StatusCreated)
	deck := pdftest.Build([]string{"BT /F1 24 Tf 72 600 Td (Title page) Tj ET", "BT /F1 24 Tf 72 600 Td (Damping factor) Tj ET", "0 0 m 700 700 l S"}, nil, 0, 0)
	ts.put(s, "", "CS451/Slides/05 - Graphs.pdf", string(deck), "", http.StatusCreated)
	ts.s.index.ReadPDFs(t.Context()) // as Run does
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	search := func(args map[string]any) string { return ok(t, cs, "search", args, nil)[0] }

	// A place names the lines to read, and reading them gives the text.
	got := search(map[string]any{"query": "surfer teleport"})
	if !strings.HasPrefix(got, "CS451/Graphs.md\n  5-7 PageRank\n    ") {
		t.Fatalf("search: %s", got)
	}
	var meta readMeta
	texts := ok(t, cs, "read_file", map[string]any{"path": "CS451/Graphs.md", "offset": 5, "limit": 3}, &meta)
	if meta.Lines != "5-7 of 11" || meta.NextOffset != 8 || texts[1] != "## PageRank\n\nThe surfer teleports.\n" {
		t.Fatalf("read: %+v %q", meta, texts[1])
	}

	// A PDF's place is a page, and reading it gives the page's text.
	if got := search(map[string]any{"query": "damping"}); !strings.HasPrefix(got, "CS451/Slides/05 - Graphs.pdf\n  p.2\n") {
		t.Fatalf("search in slides: %s", got)
	}
	meta = readMeta{}
	texts = ok(t, cs, "read_file", map[string]any{"path": "CS451/Slides/05 - Graphs.pdf", "offset": 2, "limit": 1}, &meta)
	if meta.Pages != "2-2 of 3" || meta.NextOffset != 3 || !strings.HasPrefix(texts[1], "--- page 2 ---\n") || !strings.Contains(texts[1], "Damping factor") || strings.Contains(texts[1], "Title") {
		t.Fatalf("read a page: %+v %q", meta, texts[1])
	}
	texts = ok(t, cs, "read_file", map[string]any{"path": "CS451/Slides/05 - Graphs.pdf", "offset": 3}, nil)
	if !strings.Contains(texts[1], "no text. See it with read_slide") {
		t.Fatalf("a page without text: %q", texts[1])
	}
	fails(t, cs, "read_file", map[string]any{"path": "CS451/Slides/05 - Graphs.pdf", "offset": 4}, "bad_offset: the PDF has 3 pages")

	// Fewer words than asked, none, and only in a folder.
	if got := search(map[string]any{"query": "surfer zebra"}); !strings.HasPrefix(got, "No place has all the words. These have some:\n") || !strings.Contains(got, "CS486/Walks.md") {
		t.Fatalf("some words: %s", got)
	}
	if got := search(map[string]any{"query": "zebra"}); !strings.HasPrefix(got, "Nothing found.") {
		t.Fatalf("no words: %s", got)
	}
	if got := search(map[string]any{"query": "surfer", "path": "CS486"}); strings.Contains(got, "CS451") || !strings.Contains(got, "CS486/Walks.md\n") {
		t.Fatalf("in a folder: %s", got)
	}
	fails(t, cs, "search", map[string]any{"query": "surfer", "path": "Nope"}, "not_found:")
	fails(t, cs, "search", map[string]any{"query": "surfer", "path": "../x"}, "bad_path:")
}

func TestMCPListFolder(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "top.md", "hi\n", "", http.StatusCreated)
	ts.put(s, "", "CS451/Q&A.md", "hi\n", "", http.StatusCreated)
	ts.put(s, "", "CS451/few/a.png", "x", "", http.StatusCreated)
	for i := range maxListImages + 1 {
		ts.put(s, "", fmt.Sprintf("CS451/many/%02d.png", i), "x", "", http.StatusCreated)
	}
	ts.put(s, "", "CS451/many/notes.md", "hi\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	// list drops the sizes and dates, which are checked once.
	list := func(args map[string]any) string {
		var b strings.Builder
		for l := range strings.Lines(ok(t, cs, "list_folder", args, nil)[0]) {
			if strings.HasPrefix(l, "  ") && !strings.HasPrefix(l, "  (") {
				l = "  " + strings.Split(l, "  ")[1] + "\n"
			}
			b.WriteString(l)
		}
		return b.String()
	}

	if got, want := list(nil), "  top.md\nCS451/\n"; got != want {
		t.Errorf("root:\n%s", got)
	}
	want := "CS451/\n  Q&A.md\nCS451/few/\n  a.png\nCS451/many/\n  notes.md\n  (21 images)\n"
	if got := list(map[string]any{"path": "CS451", "recursive": true}); got != want {
		t.Errorf("recursive:\n%s", got)
	}
	// Asked for by itself, the folder names each image.
	if got := list(map[string]any{"path": "CS451/many"}); strings.Count(got, ".png") != maxListImages+1 {
		t.Errorf("a folder of images:\n%s", got)
	}
	if got := ok(t, cs, "list_folder", map[string]any{"path": "CS451"}, nil)[0]; !strings.Contains(got, "  Q&A.md  3 B  20") {
		t.Errorf("size and date:\n%s", got)
	}
	fails(t, cs, "list_folder", map[string]any{"path": "top.md"}, "not_folder:")
}

func TestMCPLinks(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "deck.pdf", "%PDF-1.7", "", http.StatusCreated)
	ts.put(s, "", "B.md", "{link}`A`\n", "", http.StatusCreated)
	ts.put(s, "", "A.md", "{embed}`deck.pdf#page=2` {embed}`deck.pdf#page=5` {link}`B` {link}`Gone`\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	want := "Links to:\n  deck.pdf  #page=2, #page=5\n  B.md\n  Gone (no such file)\nLinked from:\n  B.md\n"
	if got := ok(t, cs, "get_links", map[string]any{"path": "A.md"}, nil)[0]; got != want {
		t.Errorf("links:\n%s", got)
	}
	want = "Links to:\n  nothing\nLinked from:\n  A.md\n"
	if got := ok(t, cs, "get_links", map[string]any{"path": "deck.pdf"}, nil)[0]; got != want {
		t.Errorf("links of a file with none:\n%s", got)
	}
}

// A wrong path gets the paths named like it, from every tool that takes one.
func TestMCPNearPaths(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "Fall 2026/CS451/Rewritten notes/05 - Graphs.md", "# Graphs\n", "", http.StatusCreated)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	const wrong, right = "Fall 2026/CS451/Graphs.md", "Fall 2026/CS451/Rewritten notes/05 - Graphs.md"
	edits := []oneEdit{{"a", "b", false}}
	for tool, args := range map[string]map[string]any{
		"read_file":   {"path": wrong},
		"list_folder": {"path": wrong},
		"search":      {"query": "graphs", "path": wrong},
		"get_links":   {"path": wrong},
		"edit_file":   {"path": wrong, "edits": edits, "baseHash": "x"},
		"move":        {"from": wrong, "to": "x.md"},
		"delete":      {"path": wrong},
	} {
		if msg := fails(t, cs, tool, args, "not_found: nothing at that path"); !strings.Contains(msg, "There is: "+right) {
			t.Errorf("%s: %s", tool, msg)
		}
	}
	fails(t, cs, "move", map[string]any{"from": "graphs.txt", "to": "x.md"}, "not_found: nothing at that path")
	if msg := fails(t, cs, "read_file", map[string]any{"path": "zebra.md"}, "not_found:"); !strings.Contains(msg, "search or list_folder") {
		t.Errorf("nothing alike: %s", msg)
	}
}

func TestMCPEdits(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	const note, text = "a.md", "one\ntwo\nthree\ntwo\n"
	full := ts.put(s, "", note, text, "", http.StatusCreated).Hash
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	edit := func(base string, e ...oneEdit) map[string]any {
		return map[string]any{"path": note, "edits": e, "baseHash": base}
	}

	// All or none, and the error says which.
	msg := fails(t, cs, "edit_file", edit(full, oneEdit{"one", "1", false}, oneEdit{"two", "2", false}), "ambiguous: oldText appears 2 times")
	if !strings.HasSuffix(msg, "That was edit 2 of 2, and none was made") {
		t.Errorf("error: %s", msg)
	}
	fails(t, cs, "edit_file", edit(full, oneEdit{"one", "1", false}, oneEdit{"one", "I", false}), "not_found:")
	fails(t, cs, "edit_file", edit(full), "bad_request:")
	fails(t, cs, "edit_file", edit(full, make([]oneEdit, maxEdits+1)...), "bad_request:")
	// Refused before the text is built.
	fails(t, cs, "edit_file", edit(full, oneEdit{"one", strings.Repeat("x", maxKeyNote-20), false}, oneEdit{"x", "xx", true}), "too_large:")
	fails(t, cs, "edit_file", edit(full[:15], oneEdit{"one", "1", false}), "conflict:")
	if got := ts.fileHash(note); got != full {
		t.Fatal("a refused edit changed the file")
	}

	// In order, each on the text the ones before it left. The syntax is
	// checked at the end, so an edit may leave what a later one mends.
	var w struct {
		Hash     string
		Replaced int
	}
	ok(t, cs, "edit_file", edit(vault.ShortHash(full), oneEdit{"one", "[[x", false}, oneEdit{"two", "2", true}, oneEdit{"[[x", "first", false}), &w)
	want := "first\n2\nthree\n2\n"
	if w.Replaced != 4 || w.Hash != vault.ShortHash(vault.HashBytes([]byte(want))) {
		t.Fatalf("edit: %+v", w)
	}
	if got := ts.fileHash(note); got != vault.HashBytes([]byte(want)) {
		t.Fatal("the file is not what the edits make")
	}

	// The start of a hash is a base over HTTP too, but not for an old version.
	ts.put(nil, key, note, "new\n", w.Hash, http.StatusOK)
	ts.put(nil, key, note, "newer\n", w.Hash, http.StatusConflict)
}

func TestPageText(t *testing.T) {
	long := strings.Repeat("é", maxPageBytes)
	if text, last := pageText([]string{long, "next"}, 4); last != 4 || !strings.Contains(text, "too long to show") || !utf8.ValidString(text) || len(text) > maxPageBytes+200 {
		t.Errorf("a long page: up to %d, %d bytes", last, len(text))
	}
	if text, last := pageText([]string{"a", "", strings.Repeat("b", maxPageBytes-50), "c"}, 1); last != 2 || !strings.Contains(text, "--- page 2 ---\n(no text") {
		t.Errorf("pages that do not fit: up to %d", last)
	}
}
