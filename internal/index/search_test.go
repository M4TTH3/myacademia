package index

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"myacademia/internal/vault"
)

// notes writes each path and text into an empty vault.
func notes(t *testing.T, files map[string]string) *Index {
	t.Helper()
	x, v, _ := newIndex(t, false)
	for p, text := range files {
		if _, err := v.Write(ctx, "web", p, strings.NewReader(text), ""); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	return x
}

func find(t *testing.T, x *Index, q, under string) ([]Found, bool) {
	t.Helper()
	fs, some, err := x.Find(ctx, q, under, 8)
	if err != nil {
		t.Fatalf("find %q: %v", q, err)
	}
	return fs, some
}

// said is each place found, as path:lines.
func said(fs []Found) []string {
	var out []string
	for _, f := range fs {
		for _, p := range f.Places {
			out = append(out, fmt.Sprintf("%s:%d-%d", f.Path, p.Line, p.Last))
		}
	}
	return out
}

func TestFindPlaces(t *testing.T) {
	x := notes(t, map[string]string{
		"CS451/PageRank.md": "# PageRank\n\nIntro.\n\n## Algorithm\n\n### Damping factor\n\nA surfer stops.\n\nThe {link}`damping factor <Slides>` is 0.85.\n\n## History\n\nPatents.\n",
		"CS480/Other.md":    "# Other\n\nThe factor alone.\n",
		"Skills/a/SKILL.md": "---\nname: a\n---\n\nThe damping factor.\n",
	})
	fs, some := find(t, x, "what is the damping factor?", "")
	if got := said(fs); !slices.Equal(got, []string{"CS451/PageRank.md:5-11", "CS480/Other.md:1-3"}) || some {
		t.Fatalf("places: %v some %v", got, some)
	}
	p := fs[0].Places[0]
	if p.Head != "Algorithm > Damping factor" || strings.Contains(p.Snippet, "{link}") || !strings.Contains(p.Snippet, "The damping factor is 0.85.") {
		t.Errorf("place: %+v", p)
	}

	// Only some words match, or none do.
	if fs, some := find(t, x, "damping zebra", ""); len(fs) != 1 || !some {
		t.Errorf("some words: %v %v", said(fs), some)
	}
	if fs, some := find(t, x, "zebra", ""); len(fs) != 0 || some {
		t.Errorf("no words: %v %v", said(fs), some)
	}
	// Word endings, in either.
	for _, q := range []string{"patent", "patenting", "surfers stopping"} {
		if fs, some := find(t, x, q, ""); len(fs) != 1 || some {
			t.Errorf("%s: %v some %v", q, said(fs), some)
		}
	}
	// A folder, a file, and skills only when asked for.
	for under, want := range map[string]string{"CS480": "CS480/Other.md:1-3", "CS48": "", "CS480/Other.md": "CS480/Other.md:1-3", "Skills": "Skills/a/SKILL.md:1-5"} {
		if fs, _ := find(t, x, "factor", under); strings.Join(said(fs), ",") != want {
			t.Errorf("under %s: %v", under, said(fs))
		}
	}
}

// One long note does not push the others out, and gives more places when it is the only one searched.
func TestFindManyPlaces(t *testing.T) {
	files := map[string]string{"Long.md": "# Kernel\n" + strings.Repeat("\n## Part\n\nkernel trick\n", 300)}
	for i := range 5 {
		files[fmt.Sprintf("N%d.md", i)] = "# Note\n\n## A\n\nThe kernel once.\n\n## B\n\nThe kernel twice.\n"
	}
	x := notes(t, files)
	fs, _ := find(t, x, "kernel", "")
	var counts []int
	for _, f := range fs {
		counts = append(counts, len(f.Places))
	}
	if len(fs) != 6 || fs[0].Path != "Long.md" || !slices.Equal(counts, []int{3, 2, 2, 1, 1, 1}) {
		t.Errorf("%v", said(fs))
	}
	if fs, _ := find(t, x, "kernel", "Long.md"); len(fs) != 1 || len(fs[0].Places) != 8 {
		t.Errorf("one file: %v", said(fs))
	}
}

// The web app opens a note at the line that matched, not where its part
// starts. One found by its name has no line.
func TestSearchLine(t *testing.T) {
	long := "# T\n\n" + strings.Repeat("filler words here\n", 30) + "\nthe zebra crossing\nand more\n"
	x := notes(t, map[string]string{"a.md": long, "Zebra.md": "# Stripes\n\nNothing.\n", "b.html": "<style>\na\n</style>\n<p>a\n<b>gnu</b></p>"})
	line := map[string]int{}
	for _, q := range []string{"zebra", "gnu"} {
		for _, h := range search(t, x, q) {
			line[h.Path] = h.Line
		}
	}
	if line["a.md"] != 34 || line["Zebra.md"] != 0 || line["b.html"] != 5 {
		t.Errorf("lines: %v", line)
	}
	// Half a word, as it is typed.
	if hs := search(t, x, "cross"); len(hs) != 1 {
		t.Errorf("half a word: %v", paths(hs))
	}
}

// A changed, moved or deleted note leaves none of its old parts behind.
func TestPartsFollowTheFile(t *testing.T) {
	x := notes(t, map[string]string{"d/a.md": "# A\n\n## One\n\nalpha\n\n## Two\n\nbeta\n"})
	count := func() (n int) {
		if err := x.db.QueryRow(`SELECT (SELECT count(*) FROM parts) * 100 + (SELECT count(*) FROM parts_fts)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count() != 202 {
		t.Fatalf("parts: %d", count())
	}
	f, err := x.v.Read("d/a.md")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := x.v.Write(ctx, "web", "d/a.md", strings.NewReader("gamma\n"), f.Hash); err != nil {
		t.Fatal(err)
	}
	if count() != 101 || len(search(t, x, "alpha")) != 0 {
		t.Errorf("after a change: %d", count())
	}
	if _, err := x.v.Move(ctx, "web", "d", "e", ""); err != nil {
		t.Fatal(err)
	}
	if hs := search(t, x, "gamma"); count() != 101 || len(hs) != 1 || hs[0].Path != "e/a.md" {
		t.Errorf("after a move: %d %v", count(), paths(hs))
	}
	if _, err := x.v.Delete(ctx, "web", "e", ""); err != nil {
		t.Fatal(err)
	}
	if count() != 0 {
		t.Errorf("after a delete: %d", count())
	}
	x.Apply(ctx, vault.Change{Op: vault.OpDelete, Path: "never"})
}

func TestTrimEnding(t *testing.T) {
	for w, want := range map[string]string{
		"clusters": "cluster", "overfitting": "overfit", "splines": "splin", "policies": "polic", "gradient?": "gradient",
		"bias": "bias", "BFS": "BFS", "A*": "A*", `\kappa(A)`: `\kappa(A)`, "naïves": "naïves",
	} {
		if got := trimEnding(w); got != want {
			t.Errorf("%s: %s, want %s", w, got, want)
		}
	}
}

func TestNear(t *testing.T) {
	x := notes(t, map[string]string{
		"Fall 2026/CS451/Q&A.md":                    "a",
		"Fall 2026/CS486/Q&A.md":                    "b",
		"Fall 2026/CS451/Notes/05 - Graphs.md":      "c",
		"Fall 2026/CS451/Notes/05 - Graphs long.md": "d",
	})
	for p, want := range map[string][]string{
		"CS451/graphs.md": {"Fall 2026/CS451/Notes/05 - Graphs.md", "Fall 2026/CS451/Notes/05 - Graphs long.md"},
		"q&a.md":          {"Fall 2026/CS451/Q&A.md", "Fall 2026/CS486/Q&A.md"},
		"Fall/cs451":      {"Fall 2026/CS451"},
		"zebra.md":        {},
		"---.md":          nil,
	} {
		if got, err := x.Near(ctx, p, 2); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q %v", p, got, err)
		}
	}
}
