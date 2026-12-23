package sessions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"myacademia/internal/store"
	"myacademia/internal/vault"
)

var ctx = context.Background()

type fixture struct {
	t   *testing.T
	v   *vault.Vault
	s   *Store
	dir string
	at  time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	data, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { data.Close() })
	v, err := vault.Open(vault.Options{Dir: data.Vault, MaxFileSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	// The clock starts now, as files written meanwhile get real times.
	f := &fixture{t: t, v: v, dir: data.Vault, at: time.Now().UTC().Truncate(time.Second)}
	f.s = NewStore(data.DB, v, slog.New(slog.DiscardHandler))
	f.s.now = func() time.Time { return f.at }
	return f
}

func (f *fixture) write(p, content string) {
	f.t.Helper()
	base := ""
	if r, err := f.v.Read(p); err == nil {
		r.Close()
		base = r.Hash
	}
	if _, err := f.v.Write(ctx, "web", p, strings.NewReader(content), base); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(p string) string {
	f.t.Helper()
	r, err := f.v.Read(p)
	if err != nil {
		f.t.Fatal(err)
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

func (f *fixture) open(actor, title, course, parent string) Session {
	f.t.Helper()
	s, err := f.s.Open(ctx, actor, title, course, parent)
	if err != nil {
		f.t.Fatalf("open %q: %v", title, err)
	}
	return s
}

func (f *fixture) detail(id string) Detail {
	f.t.Helper()
	d, err := f.s.Get(ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func TestOpenWritesPlainFiles(t *testing.T) {
	f := newFixture(t)
	s := f.open("key:claude", "CS451 questions", "CS451", "")
	if s.ID != "CS451 questions" || s.Folder != "Sessions/CS451 questions" || s.Recap != "Sessions/CS451 questions/Recap.md" ||
		s.Status != StatusOpen || s.Course != "CS451" || !s.Started.Equal(f.at) {
		t.Fatalf("%+v", s)
	}
	meta := f.read("Sessions/CS451 questions/session.yaml")
	for _, want := range []string{"# A learning session", "title: CS451 questions\n", "course: CS451\n", "status: open\n", "started: " + f.at.Format(time.RFC3339) + "\n"} {
		if !strings.Contains(meta, want) {
			t.Errorf("session.yaml lacks %q:\n%s", want, meta)
		}
	}
	if got := f.read(s.Recap); got != "# CS451 questions\n" {
		t.Fatalf("recap %q", got)
	}
	if s.Notes != "Sessions/CS451 questions/Notes.md" || f.read(s.Notes) != "# CS451 questions: notes\n" {
		t.Fatalf("notes %q", s.Notes)
	}
	if id, _ := f.s.Current(ctx, "key:claude"); id != s.ID {
		t.Fatalf("not open for the key: %q", id)
	}
	if id, _ := f.s.Current(ctx, "key:other"); id != "" {
		t.Fatalf("open for another key: %q", id)
	}

	// Titles are unique, ignoring case. Folder names lose characters some systems refuse.
	if _, err := f.s.Open(ctx, "key:claude", "cs451  QUESTIONS", "", ""); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if s := f.open("key:claude", "What is O(n)? A/B: tests", "", ""); s.ID != "What is O(n)- A-B- tests" || s.Title != "What is O(n)? A/B: tests" {
		t.Fatalf("%+v", s)
	}
	f.write("Sessions/Graphs/notes.md", "x")
	if s := f.open("key:claude", "Graphs", "", ""); s.ID != "Graphs (2)" {
		t.Fatalf("taken folder: %q", s.ID)
	}
	if s := f.open("key:claude", "..hidden", "", ""); s.ID != "hidden" {
		t.Fatalf("dots: %q", s.ID)
	}
	var ie *InputError
	for _, bad := range [][2]string{{"", ""}, {"   ", ""}, {"a\x00b", ""}, {strings.Repeat("x", 121), ""}, {"ok", strings.Repeat("C", 33)}, {"ok2", "CS\n451"}} {
		if _, err := f.s.Open(ctx, "key:claude", bad[0], bad[1], ""); !errors.As(err, &ie) {
			t.Errorf("open %q %q: %v", bad[0], bad[1], err)
		}
	}
	if _, err := f.s.Open(ctx, "key:claude", "Child", "", "no such parent"); !errors.As(err, &ie) {
		t.Fatalf("missing parent: %v", err)
	}
}

func TestTouchesAreRecorded(t *testing.T) {
	f := newFixture(t)
	f.write("Fall 2026/CS451/Slides/05 - Graphs.pdf", "%PDF")
	f.write("Fall 2026/CS451/Q&A.md", "# Q&A\n")

	// No session open: nothing is recorded.
	f.s.Touch(ctx, "key:claude", "Fall 2026/CS451/Q&A.md", Read)
	s := f.open("key:claude", "CS451 questions", "CS451", "")
	if d := f.detail(s.ID); len(d.Files) != 0 {
		t.Fatalf("touched before opening: %+v", d.Files)
	}

	f.at = f.at.Add(time.Minute)
	f.s.Touch(ctx, "key:claude", "Fall 2026/CS451/Slides/05 - Graphs.pdf", Read)
	f.s.Touch(ctx, "key:claude", "Fall 2026/CS451/Q&A.md", Read)
	f.s.Touch(ctx, "key:claude", "Fall 2026/CS451/Q&A.md", Edited)
	f.s.Touch(ctx, "key:claude", "Fall 2026/CS451/Q&A.md", Read) // a weaker touch keeps edited
	f.s.Touch(ctx, "key:claude", s.Folder+"/pagerank.svg", Created)
	f.s.Touch(ctx, "key:claude", s.Recap, Edited)                  // the recap is not one of its files
	f.s.Touch(ctx, "key:claude", s.Folder+"/session.yaml", Edited) // nor is its record
	f.s.Touch(ctx, "web", "Fall 2026/CS451/Lectures.md", Edited)   // the web app has no session open
	d := f.detail(s.ID)
	got := map[string]Touch{}
	for _, fi := range d.Files {
		got[fi.Path] = fi.Touch
		if !fi.At.Equal(f.at) {
			t.Errorf("%s at %v", fi.Path, fi.At)
		}
	}
	want := map[string]Touch{
		"Fall 2026/CS451/Slides/05 - Graphs.pdf": Read,
		"Fall 2026/CS451/Q&A.md":                 Edited,
		s.Folder + "/pagerank.svg":               Created,
	}
	if len(got) != len(want) {
		t.Fatalf("files %v", got)
	}
	for p, k := range want {
		if got[p] != k {
			t.Errorf("%s: %q, want %q", p, got[p], k)
		}
	}
	if d.Files[2].Exists || !d.Files[0].Exists {
		t.Fatalf("exists: %+v", d.Files)
	}
	if !d.LastActive.Equal(f.at) {
		t.Fatalf("last active %v", d.LastActive)
	}

	// Which sessions touched a file, most recent first.
	f.at = f.at.Add(time.Minute)
	other := f.open("key:claude", "Other", "", "")
	f.s.Touch(ctx, "key:claude", "Fall 2026/CS451/Q&A.md", Read)
	ts, _ := f.s.Touching(ctx, "Fall 2026/CS451/Q&A.md")
	if len(ts) != 2 || ts[0].ID != other.ID {
		t.Fatalf("touching: %+v", ts)
	}
	if ts, _ := f.s.Touching(ctx, "Fall 2026/CS451/Slides/05 - Graphs.pdf"); len(ts) != 1 || ts[0].ID != s.ID {
		t.Fatalf("touching: %+v", ts)
	}

	// A session stops recording new files at the cap.
	f.at = f.at.Add(time.Minute)
	full := f.open("key:claude", "Full", "", "")
	m := Meta{Title: "Full", Status: StatusOpen, Started: f.at, Updated: f.at}
	for i := range maxFiles {
		m.Files = append(m.Files, File{Path: fmt.Sprintf("Many/%d.md", i), Touch: Read, At: f.at})
	}
	f.write(full.Folder+"/session.yaml", string(format(m)))
	f.s.Touch(ctx, "key:claude", "Many/one more.md", Read)
	f.s.Touch(ctx, "key:claude", "Many/0.md", Edited) // a known file still gets its stronger touch
	if d := f.detail(full.ID); len(d.Files) != maxFiles || d.Files[0].Touch != Edited {
		t.Fatalf("%d files, first %+v", len(d.Files), d.Files[0])
	}

	// An idle key loses its session, which stays open for a later resume.
	f.at = f.at.Add(IdleTimeout + time.Minute)
	if id, _ := f.s.Current(ctx, "key:claude"); id != "" {
		t.Fatalf("still open after the idle timeout: %q", id)
	}
	f.s.Touch(ctx, "key:claude", "Fall 2026/late.md", Read)
	if ts, _ := f.s.Touching(ctx, "Fall 2026/late.md"); len(ts) != 0 {
		t.Fatal("recorded after the idle timeout")
	}
}

func TestResumeCloseAndAttach(t *testing.T) {
	f := newFixture(t)
	a := f.open("key:claude", "CS451 questions", "CS451", "")
	b := f.open("key:claude", "CS370 practice", "CS370", "")
	if id, _ := f.s.Current(ctx, "key:claude"); id != b.ID {
		t.Fatalf("the last open wins: %q", id)
	}

	// Close the open one, then nothing is open.
	f.at = f.at.Add(time.Minute)
	closed, err := f.s.Close(ctx, "key:claude", "")
	if err != nil || closed.ID != b.ID || closed.Status != StatusClosed {
		t.Fatalf("close: %+v %v", closed, err)
	}
	if _, err := f.s.Close(ctx, "key:claude", ""); !errors.Is(err, ErrNone) {
		t.Fatalf("close with none open: %v", err)
	}

	// Resume by title or folder name, ignoring case. A closed one reopens.
	if _, err := f.s.Resume(ctx, "key:claude", "no such"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resume missing: %v", err)
	}
	r, err := f.s.Resume(ctx, "key:claude", "  cs370   PRACTICE ")
	if err != nil || r.ID != b.ID || r.Status != StatusOpen {
		t.Fatalf("resume: %+v %v", r, err)
	}

	// Entering a session attaches the web app's edits to it. Closing ends it for everyone.
	if err := f.s.Attach(ctx, "web", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("attach missing: %v", err)
	}
	if err := f.s.Attach(ctx, "web", b.ID); err != nil {
		t.Fatal(err)
	}
	f.write("Fall 2026/mine.md", "x")
	f.s.Touch(ctx, "web", "Fall 2026/mine.md", Created)
	if d := f.detail(b.ID); len(d.Files) != 1 || d.Files[0].Touch != Created {
		t.Fatalf("web edit: %+v", d.Files)
	}
	if _, err := f.s.Close(ctx, "web", b.Title); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"web", "key:claude"} {
		if id, _ := f.s.Current(ctx, actor); id != "" {
			t.Fatalf("%s still has %q", actor, id)
		}
	}
	if err := f.s.Attach(ctx, "web", a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Attach(ctx, "web", ""); err != nil {
		t.Fatal(err)
	}
	if id, _ := f.s.Current(ctx, "web"); id != "" {
		t.Fatalf("detached: %q", id)
	}
}

func TestNestingAndOrder(t *testing.T) {
	f := newFixture(t)
	q := f.open("key:claude", "CS451 questions", "CS451", "")
	f.at = f.at.Add(time.Hour)
	deck := f.open("key:claude", "Graphs deck", "CS451", "cs451 questions")
	f.at = f.at.Add(time.Hour)
	f.open("key:claude", "CS370 practice", "CS370", "")
	if deck.Parent != q.ID {
		t.Fatalf("parent %q", deck.Parent)
	}

	// Writing the recap makes a session the most recent.
	f.at = f.at.Add(time.Hour)
	f.write(q.Recap, "# CS451 questions\n\n## Graphs\n\n### Does v equal 1?\nNo.\n\n```md\n### not an entry\n```\n\n### Why one pass per hop?\nBecause.\n")
	os.Chtimes(filepath.Join(f.dir, filepath.FromSlash(q.Recap)), f.at, f.at)
	all, err := f.s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, s := range all {
		order = append(order, s.ID)
	}
	if !slices.Equal(order, []string{"CS451 questions", "CS370 practice", "Graphs deck"}) {
		t.Fatalf("order %v", order)
	}
	if all[0].Points != 2 || !all[0].LastActive.Equal(f.at) {
		t.Fatalf("points %d, last active %v", all[0].Points, all[0].LastActive)
	}

	// So does writing its notes.
	f.at = f.at.Add(time.Hour)
	os.Chtimes(filepath.Join(f.dir, filepath.FromSlash(deck.Notes)), f.at, f.at)
	if all, _ := f.s.List(ctx); all[0].ID != deck.ID || !all[0].LastActive.Equal(f.at) {
		t.Fatalf("after its notes changed: %s, %v", all[0].ID, all[0].LastActive)
	}

	// A missing parent or a loop leaves a session at the top.
	f.write(deck.Folder+"/session.yaml", "title: Graphs deck\nparent: Nowhere\nstatus: open\n")
	f.write(q.Folder+"/session.yaml", "title: CS451 questions\nparent: Loop\n")
	f.write("Sessions/Loop/session.yaml", "title: Loop\nparent: CS451 questions\n")
	all, _ = f.s.List(ctx)
	for _, s := range all {
		if s.Parent != "" && s.ID != "Loop" {
			t.Errorf("%s keeps parent %q", s.ID, s.Parent)
		}
	}
}

func TestAliasesNeverTouchTheFiles(t *testing.T) {
	f := newFixture(t)
	const deck = "Fall 2026/CS451/Slides/05 - Graphs.pdf"
	f.write(deck, "%PDF")
	s := f.open("key:claude", "CS451 questions", "", "")
	f.s.Touch(ctx, "key:claude", deck, Read)

	d, err := f.s.SetAliases(ctx, "key:claude", s.ID, map[string]string{deck: "  Decks / Graphs   deck "})
	if err != nil || d.Files[0].Alias != "Decks/Graphs deck" {
		t.Fatalf("set: %+v %v", d.Files, err)
	}
	if f.read(deck) != "%PDF" {
		t.Fatal("the real file changed")
	}
	if _, err := f.v.Stat("Decks"); !errors.Is(err, vault.ErrNotFound) {
		t.Fatal("an alias made a folder")
	}
	// Renamed, then cleared.
	if d, _ = f.s.SetAliases(ctx, "web", s.ID, map[string]string{deck: "Slides/Week 5 graphs"}); d.Files[0].Alias != "Slides/Week 5 graphs" {
		t.Fatalf("rename: %+v", d.Files)
	}
	if d, _ = f.s.SetAliases(ctx, "web", s.ID, map[string]string{deck: ""}); d.Files[0].Alias != "" {
		t.Fatalf("clear: %+v", d.Files)
	}

	var ie *InputError
	for _, bad := range []string{"a//b", "/a", "a/", "a/../b", "a\tb", strings.Repeat("x", 201)} {
		if _, err := f.s.SetAliases(ctx, "web", s.ID, map[string]string{deck: bad}); !errors.As(err, &ie) {
			t.Errorf("alias %q: %v", bad, err)
		}
	}
	if _, err := f.s.SetAliases(ctx, "web", s.ID, map[string]string{"Fall 2026/other.md": "X"}); !errors.As(err, &ie) {
		t.Fatalf("a file the session never touched: %v", err)
	}
	if _, err := f.s.SetAliases(ctx, "web", "nope", map[string]string{deck: "X"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session: %v", err)
	}
}

func TestSessionsFollowMoves(t *testing.T) {
	f := newFixture(t)
	f.write("Fall 2026/CS451/Q&A.md", "# Q&A\n")
	parent := f.open("key:claude", "CS451 questions", "", "")
	child := f.open("key:claude", "Graphs deck", "", parent.Title)
	f.s.Touch(ctx, "key:claude", "Fall 2026/CS451/Q&A.md", Edited)
	f.write(child.Folder+"/draft.md", "# Draft\n")
	f.s.Touch(ctx, "key:claude", child.Folder+"/draft.md", Created)
	f.s.SetAliases(ctx, "key:claude", child.ID, map[string]string{child.Folder + "/draft.md": "Working material/Draft"})

	// A file moved through the app, and a folder holding one.
	if _, err := f.v.Move(ctx, "key:claude", child.Folder+"/draft.md", "Fall 2026/CS451/Graphs.md", vault.HashBytes([]byte("# Draft\n"))); err != nil {
		t.Fatal(err)
	}
	f.s.FollowMove(ctx, "key:claude", child.Folder+"/draft.md", "Fall 2026/CS451/Graphs.md")
	if _, err := f.v.Move(ctx, "web", "Fall 2026/CS451", "Fall 2026/CS 451", ""); err != nil {
		t.Fatal(err)
	}
	f.s.FollowMove(ctx, "web", "Fall 2026/CS451", "Fall 2026/CS 451")
	d := f.detail(child.ID)
	if len(d.Files) != 2 || d.Files[0].Path != "Fall 2026/CS 451/Q&A.md" || d.Files[1].Path != "Fall 2026/CS 451/Graphs.md" ||
		d.Files[1].Alias != "Working material/Draft" || !d.Files[1].Exists {
		t.Fatalf("files %+v", d.Files)
	}

	// A session folder renamed on its own: its children and open callers follow.
	f.s.Attach(ctx, "web", parent.ID)
	if _, err := f.v.Move(ctx, "web", parent.Folder, "Sessions/CS451 Q", ""); err != nil {
		t.Fatal(err)
	}
	f.s.FollowMove(ctx, "web", parent.Folder, "Sessions/CS451 Q")
	if d := f.detail(child.ID); d.Parent != "CS451 Q" {
		t.Fatalf("child's parent %q", d.Parent)
	}
	if id, _ := f.s.Current(ctx, "web"); id != "CS451 Q" {
		t.Fatalf("web's session %q", id)
	}
}

func TestBrokenSessionFile(t *testing.T) {
	f := newFixture(t)
	s := f.open("key:claude", "CS451 questions", "", "")
	f.write(s.Folder+"/session.yaml", "title: [unclosed\n")
	all, err := f.s.List(ctx)
	if err != nil || len(all) != 1 || all[0].Problem == "" || all[0].Title != s.ID {
		t.Fatalf("%+v %v", all, err)
	}
	f.write("Fall 2026/x.md", "x")
	f.s.Touch(ctx, "key:claude", "Fall 2026/x.md", Read) // logged, not fatal
	if got := f.read(s.Folder + "/session.yaml"); got != "title: [unclosed\n" {
		t.Fatalf("a broken file was overwritten: %q", got)
	}
	// A folder with no session.yaml is not a session.
	f.write("Sessions/loose.md", "x")
	f.write("Sessions/Notes/a.md", "x")
	if all, _ := f.s.List(ctx); len(all) != 1 {
		t.Fatalf("%+v", all)
	}
}

func TestFormatRoundTrips(t *testing.T) {
	at := time.Date(2026, 10, 28, 14, 5, 0, 0, time.UTC)
	m := Meta{Title: "CS451: questions", Course: "CS451", Parent: "Top", Status: StatusClosed, Started: at, Updated: at,
		Files: []File{{Path: "Fall 2026/a.md", Alias: "Notes/A", Touch: Edited, At: at}}}
	got, err := parse(format(m))
	if err != nil || got.Title != m.Title || got.Parent != "Top" || got.Status != StatusClosed || len(got.Files) != 1 ||
		got.Files[0] != m.Files[0] || !got.Started.Equal(at) {
		t.Fatalf("%+v %v\n%s", got, err, format(m))
	}
	// What a person might type is put right: bad paths and touches, repeats, odd status.
	got, _ = parse([]byte("title: '  A   b '\nstatus: done\nfiles:\n  - path: ../x\n  - path: a.md\n    touch: poked\n  - path: a.md\n    touch: edited\n"))
	if got.Title != "A b" || got.Status != StatusOpen || len(got.Files) != 1 || got.Files[0].Touch != Read {
		t.Fatalf("%+v", got)
	}
	// A typed title, course or parent gets the limits of one made in the app.
	long := strings.Repeat("x", 5000)
	got, _ = parse([]byte("title: \"a\\x1bb\\u0000c " + long + "\"\ncourse: " + long + "\nparent: a/b\n"))
	if !strings.HasPrefix(got.Title, "abc x") || len([]rune(got.Title)) != maxTitle || got.Course != "" || got.Parent != "" {
		t.Fatalf("%q %q %q", got.Title, got.Course, got.Parent)
	}
}

// A title heads the recap note, so it cannot hold calls or Obsidian syntax.
func TestTitleIsPlainText(t *testing.T) {
	for _, bad := range []string{"Graphs [[Lectures]]", "Euler $e$", "Due {due}`2026-10-26`", "{math}`x`"} {
		if _, err := cleanTitle(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	for _, good := range []string{"CS451 questions", "Graphs: `BFS` and DFS", "Price $5"} {
		if _, err := cleanTitle(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}
