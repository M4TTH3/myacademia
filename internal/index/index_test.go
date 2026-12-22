package index

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"myacademia/internal/store"
	"myacademia/internal/syntax"
	"myacademia/internal/vault"
)

var ctx = context.Background()

// newIndex opens an index over a copy of the sample vault (or an empty one).
func newIndex(t *testing.T, sample bool) (*Index, *vault.Vault, string) {
	t.Helper()
	data, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { data.Close() })
	if sample {
		if err := os.CopyFS(data.Vault, os.DirFS("../../testdata/sample-vault")); err != nil {
			t.Fatal(err)
		}
	}
	v, err := vault.Open(vault.Options{Dir: data.Vault, MaxFileSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	x := New(data.DB, v, slog.New(slog.NewTextHandler(io.Discard, nil)))
	v.Observe(x.Apply)
	if _, err := x.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	return x, v, data.Vault
}

func paths(hs []Hit) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Path)
	}
	return out
}

func search(t *testing.T, x *Index, q string) []Hit {
	t.Helper()
	hs, err := x.Search(ctx, q, 20)
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	return hs
}

const graphs = "Fall 2026/CS451/Rewritten notes/05 - Graphs.md"
const pdf = "Fall 2026/CS451/Slides/05 - Graphs.pdf"

func TestSearchSampleVault(t *testing.T) {
	x, _, _ := newIndex(t, true)

	hs := search(t, x, "damping factor")
	if len(hs) == 0 || !slices.Contains(paths(hs), graphs) {
		t.Fatalf("damping factor: %v", paths(hs))
	}
	for _, h := range hs {
		if h.Path == graphs && (h.Title != "05 - Graphs" || !strings.Contains(strings.ToLower(h.Snippet), "damping")) {
			t.Errorf("hit: %+v", h)
		}
	}
	// PDFs are found by name only.
	if !slices.Contains(paths(search(t, x, "graphs pdf")), pdf) {
		t.Fatal("PDF not found by name")
	}
	if slices.Contains(paths(search(t, x, "frontier discovered")), pdf) {
		t.Fatal("PDF text was indexed")
	}
	// Prefix matching on the last word, stemming, and HTML stripped of tags.
	if !slices.Contains(paths(search(t, x, "adjacen")), graphs) {
		t.Fatal("prefix")
	}
	if !slices.Contains(paths(search(t, x, "combiners associative")), "Fall 2026/CS451/Cheat sheet.html") {
		t.Fatal("HTML text")
	}
	// FTS syntax in the query is taken literally, not as operators.
	for _, q := range []string{`"`, `AND OR NOT`, `a* OR b`, `NEAR(x y)`, `col:x`, `-`, `"unterminated`, `^`} {
		search(t, x, q)
	}
	if hs := search(t, x, ""); len(hs) != 0 {
		t.Fatal("empty query returned results")
	}
}

func TestFindNames(t *testing.T) {
	x, _, _ := newIndex(t, true)
	hs, err := x.FindNames(ctx, "graphs", 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(hs); len(got) != 2 || !slices.Contains(got, graphs) || !slices.Contains(got, pdf) {
		t.Fatalf("graphs: %v", got)
	}
	hs, _ = x.FindNames(ctx, "cs451 q&a", 10)
	if got := paths(hs); len(got) != 1 || got[0] != "Fall 2026/CS451/Q&A.md" {
		t.Fatalf("q&a: %v", got)
	}
}

func TestLinksAndBacklinks(t *testing.T) {
	x, _, _ := newIndex(t, true)
	out, back, err := x.Links(ctx, graphs)
	if err != nil {
		t.Fatal(err)
	}
	resolved := map[string]string{}
	for _, l := range out {
		resolved[l.Target+"#"+l.Fragment] = l.Resolved
	}
	want := map[string]string{
		"05 - Graphs.pdf#":       pdf,
		"05 - Graphs.pdf#page=3": pdf,
		"frontier.png#":          "Fall 2026/CS451/Attachments/frontier.png",
		"Q&A#":                   "Fall 2026/CS451/Q&A.md",
		"Lectures#":              "Fall 2026/CS451/Lectures.md",
		"Cheat sheet.html#":      "Fall 2026/CS451/Cheat sheet.html",
		"bfs-layers.svg#":        "Fall 2026/CS451/Attachments/bfs-layers.svg",
	}
	for k, w := range want {
		if resolved[k] != w {
			t.Errorf("%s resolved to %q, want %q", k, resolved[k], w)
		}
	}
	for _, l := range out {
		if l.Target == "frontier.png" && !l.Embed {
			t.Error("embed flag lost")
		}
	}
	// Links in code blocks are ignored.
	for _, l := range out {
		if strings.Contains(l.Target, "emit") {
			t.Errorf("link from a code block: %+v", l)
		}
	}
	// Backlinks: Lectures and Q&A link to the Graphs note.
	var srcs []string
	for _, b := range back {
		srcs = append(srcs, b.Path)
	}
	if !slices.Equal(srcs, []string{"Fall 2026/CS451/Lectures.md", "Fall 2026/CS451/Q&A.md"}) {
		t.Fatalf("backlinks of the note: %v", srcs)
	}
	// The PDF's backlinks are the notes that embed or link it.
	_, back, _ = x.Links(ctx, pdf)
	if len(back) != 2 {
		t.Fatalf("backlinks of the PDF: %+v", back)
	}
}

func TestExtractLinks(t *testing.T) {
	src := "{embed}`05 - Graphs.pdf#page=3` {embed width=400}`frontier.png`\n" +
		"{link}`alias <Note#Heading>` {link}`#heading` {link}`  spaced  `\n" +
		"`` {link}`in code` `` [[Old]]\n" +
		"```\n{link}`fenced`\n```\n"
	want := []rawLink{
		{target: "05 - Graphs.pdf", fragment: "page=3", embed: true},
		{target: "frontier.png", embed: true},
		{target: "Note", fragment: "Heading"},
		{target: "spaced"},
	}
	if got := extractLinks(syntax.Parse(src)); !slices.Equal(got, want) {
		t.Errorf("extractLinks = %+v", got)
	}
}

func TestResolve(t *testing.T) {
	files := []string{"a/Note.md", "b/Note.md", "Note.md", "b/c/Deep.md", "x/img.png"}
	cases := []struct{ target, src, want string }{
		{"Note", "z/q.md", "Note.md"},        // exact vault path wins
		{"Note", "b/q.md", "Note.md"},        // still exact over same folder
		{"b/Note", "z/q.md", "b/Note.md"},    // path suffix
		{"note.md", "z/q.md", "Note.md"},     // case and .md
		{"Deep", "z/q.md", "b/c/Deep.md"},    // by name anywhere
		{"img.png", "z/q.md", "x/img.png"},   // attachments
		{"../b/Note", "a/q.md", "b/Note.md"}, // relative
		{"Missing", "z/q.md", ""},
		{"img", "z/q.md", ""}, // non-markdown needs its extension
	}
	for _, c := range cases {
		var cands []string
		for _, f := range files {
			if nameKey(f) == nameKey(c.target) {
				cands = append(cands, f)
			}
		}
		if got, _ := resolve(c.target, c.src, cands); got != c.want {
			t.Errorf("resolve(%q from %q) = %q, want %q", c.target, c.src, got, c.want)
		}
	}
	// Same folder beats a deeper match when nothing is exact.
	if got, _ := resolve("Note", "b/q.md", []string{"a/Note.md", "b/Note.md"}); got != "b/Note.md" {
		t.Errorf("same folder: %q", got)
	}
}

// Changes made on disk behind the server's back show up after Reconcile.
// Unchanged files are not re-read.
func TestReconcileOutsideChanges(t *testing.T) {
	x, _, dir := newIndex(t, true)
	write := func(p, s string) {
		full := filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Fall 2026/CS451/New note.md", "# Hadoop\nzookeeper quorum election")
	os.WriteFile(filepath.Join(dir, "Fall 2026/CS451/Q&A.md"), []byte("# Q&A\nrewritten about paxos"), 0o644)
	os.Remove(filepath.Join(dir, "Fall 2026/CS451/Lectures.md"))
	write(".trash/old.md", "zookeeper in the trash")
	write("Fall 2026/.obsidian/workspace.json", `{"zookeeper": 1}`)

	st, err := x.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Added != 1 || st.Updated != 1 || st.Removed != 1 {
		t.Fatalf("stats: %+v", st)
	}
	if got := paths(search(t, x, "zookeeper")); !slices.Equal(got, []string{"Fall 2026/CS451/New note.md"}) {
		t.Fatalf("zookeeper: %v (hidden paths must not be indexed)", got)
	}
	if got := paths(search(t, x, "paxos")); len(got) != 1 {
		t.Fatalf("paxos: %v", got)
	}
	if got := paths(search(t, x, "lectures")); slices.Contains(got, "Fall 2026/CS451/Lectures.md") {
		t.Fatal("deleted file still indexed")
	}
	// The Graphs note lost a backlink with Lectures gone.
	_, back, _ := x.Links(ctx, graphs)
	if len(back) != 0 {
		t.Fatalf("backlinks: %+v", back)
	}

	// Touching a file without changing it only updates its mtime.
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(dir, "Fall 2026/Schedule.md"), later, later)
	if st, _ := x.Reconcile(ctx); st.Added+st.Updated+st.Removed != 0 {
		t.Fatalf("touch counted as a change: %+v", st)
	}
	if st, _ := x.Reconcile(ctx); st.Added+st.Updated+st.Removed != 0 {
		t.Fatalf("second reconcile changed things: %+v", st)
	}
}

// A file read by an older parser is read again, even when it is unchanged.
func TestReconcileNewParser(t *testing.T) {
	x, _, _ := newIndex(t, true)
	// As an old index would have it: a link the parser no longer finds.
	x.db.Exec(`INSERT INTO links (src, target, target_key, fragment, embed, seq) VALUES (?, 'Old', 'old', '', 0, 99)`, graphs)
	x.db.Exec(`UPDATE files SET parser = 0`)
	st, err := x.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var files, stale, old int
	x.db.QueryRow(`SELECT count(*) FROM files`).Scan(&files)
	x.db.QueryRow(`SELECT count(*) FROM links WHERE target = 'Old'`).Scan(&stale)
	x.db.QueryRow(`SELECT count(*) FROM files WHERE parser != ?`, parserVersion).Scan(&old)
	if stale != 0 || old != 0 || st.Files != files {
		t.Fatalf("after reconcile: %d stale links, %d files on an old parser, %+v", stale, old, st)
	}
	if st, _ := x.Reconcile(ctx); st.Added+st.Updated+st.Removed != 0 {
		t.Fatalf("second reconcile changed things: %+v", st)
	}
}

// Rebuild produces the same index as indexing from scratch, without
// touching the rest of the database.
func TestRebuild(t *testing.T) {
	x, _, dir := newIndex(t, true)
	if _, err := x.db.Exec(`INSERT INTO api_keys (name, token_hash, read_only, created_at) VALUES ('k', 'h', 0, 1)`); err != nil {
		t.Fatal(err)
	}
	// Corrupt the index: a stale row, a missing row, wrong text.
	x.db.Exec(`INSERT INTO files (path, name_key, size, mtime, hash, title) VALUES ('ghost.md', 'ghost', 1, 1, 'x', 'ghost')`)
	x.db.Exec(`DELETE FROM files WHERE path = ?`, "Fall 2026/Schedule.md")
	x.db.Exec(`UPDATE files_fts SET body = 'nonsense'`)

	st, err := x.Rebuild(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !vault.Hidden(strings.TrimPrefix(p, dir+"/")) {
			n++
		}
		return nil
	})
	if st.Files != n || st.Added != n {
		t.Fatalf("rebuild: %+v, %d files on disk", st, n)
	}
	if hs := search(t, x, "nonsense"); len(hs) != 0 {
		t.Fatal("stale text survived")
	}
	if !slices.Contains(paths(search(t, x, "office hours")), "Fall 2026/Schedule.md") {
		t.Fatal("missing row not rebuilt")
	}
	var keys int
	x.db.QueryRow(`SELECT count(*) FROM api_keys`).Scan(&keys)
	if keys != 1 {
		t.Fatal("rebuild touched the API keys")
	}
}

// Changes through the vault update the index at once.
func TestApplyVaultChanges(t *testing.T) {
	x, v, _ := newIndex(t, false)
	w, err := v.Write(ctx, "web", "a/Note.md", strings.NewReader("# Title\nquasar {link}`Other`"), "")
	if err != nil {
		t.Fatal(err)
	}
	v.Write(ctx, "web", "Other.md", strings.NewReader("other"), "")
	if got := paths(search(t, x, "quasar")); !slices.Equal(got, []string{"a/Note.md"}) {
		t.Fatalf("after write: %v", got)
	}
	_, back, _ := x.Links(ctx, "Other.md")
	if len(back) != 1 || back[0].Title != "Title" {
		t.Fatalf("backlinks: %+v", back)
	}
	if _, err := v.Move(ctx, "web", "a", "b", ""); err != nil {
		t.Fatal(err)
	}
	if got := paths(search(t, x, "quasar")); !slices.Equal(got, []string{"b/Note.md"}) {
		t.Fatalf("after folder move: %v", got)
	}
	if _, err := v.Delete(ctx, "web", "b/Note.md", w.Hash); err != nil {
		t.Fatal(err)
	}
	if got := search(t, x, "quasar"); len(got) != 0 {
		t.Fatalf("trash indexed: %v", paths(got))
	}
	if _, back, _ := x.Links(ctx, "Other.md"); len(back) != 0 {
		t.Fatalf("backlinks from the trash: %+v", back)
	}
}

func TestTitles(t *testing.T) {
	x, v, _ := newIndex(t, false)
	for p, c := range map[string][2]string{
		"heading.md": {"# Bayes nets\n\ntext\n", "Bayes nets"},
		"code.md":    {"```sh\n# install the tools\n```\n\n# Setup\n", "Setup"},
		"nocode.md":  {"```sh\n# install the tools\n```\n", "nocode"},
		"front.md":   {"---\n# a comment\ntitle: x\n---\n\ntext\n", "front"},
		"notes.txt":  {"# not markdown\n", "notes"},
	} {
		if _, err := v.Write(ctx, "web", p, strings.NewReader(c[0]), ""); err != nil {
			t.Fatal(err)
		}
		x.Apply(ctx, vault.Change{Op: vault.OpCreate, Path: p})
		var title string
		if err := x.db.QueryRow(`SELECT title FROM files WHERE path = ?`, p).Scan(&title); err != nil || title != c[1] {
			t.Errorf("%s: title %q, %v, want %q", p, title, err, c[1])
		}
	}
}
