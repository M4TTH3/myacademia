package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"myacademia/internal/store"
	"myacademia/internal/vault"
)

var ctx = context.Background()

func newStore(t *testing.T) *Store {
	t.Helper()
	data, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { data.Close() })
	return NewStore(data.DB, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func place(p string, line int) *Place { return &Place{Path: p, Spot: Spot{Line: line}} }

func paths(w Workspace) []string {
	var out []string
	for _, t := range w.Tabs {
		out = append(out, t.Path)
	}
	return out
}

func TestValid(t *testing.T) {
	for name, w := range map[string]Workspace{
		"escapes":      {Tabs: []Place{{Path: "../x.md"}}},
		"absolute":     {Tabs: []Place{{Path: "/x.md"}}},
		"empty":        {Tabs: []Place{{Path: ""}}},
		"not clean":    {Tabs: []Place{{Path: "a//b.md"}}},
		"trailing":     {Tabs: []Place{{Path: "a/"}}},
		"repeated":     {Tabs: []Place{{Path: "a.md"}, {Path: "a.md"}}},
		"negative":     {Tabs: []Place{{Path: "a.md", Spot: Spot{Line: -1}}}},
		"huge page":    {Tabs: []Place{{Path: "a.pdf", Spot: Spot{Page: maxPage + 1}}}},
		"frac":         {Main: &Place{Path: "a.png", Spot: Spot{Frac: 1.5}}},
		"bad side":     {Side: &Place{Path: ".jj/x"}},
		"too many":     {Tabs: make([]Place, MaxTabs+1)},
		"main escapes": {Main: &Place{Path: "a/../../b"}},
	} {
		if err := w.Valid(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	w := Workspace{Main: place("Fall 2026/CS451/Q&A.md", 12), Side: &Place{Path: "a.pdf", Spot: Spot{Page: 3}}}
	if err := w.Valid(); err != nil || w.Tabs == nil {
		t.Fatalf("valid workspace: %v %+v", err, w)
	}
}

func TestPutAndGet(t *testing.T) {
	s := newStore(t)
	w, v, err := s.Get(ctx, "")
	if err != nil || v != 0 || len(w.Tabs) != 0 || w.Main != nil || w.Tabs == nil {
		t.Fatalf("empty: %+v %d %v", w, v, err)
	}
	// A version past what was ever saved is stale.
	if _, err := s.Put(ctx, "", 3, w); !errors.Is(err, ErrStale) {
		t.Fatalf("base 3 on nothing: %v", err)
	}
	w.Tabs = []Place{{Path: "a.md", Spot: Spot{Line: 40}}, {Path: "b.pdf", Spot: Spot{Page: 2}}}
	w.Main = place("a.md", 40)
	if v, err = s.Put(ctx, "", 0, w); err != nil || v != 1 {
		t.Fatalf("first put: %d %v", v, err)
	}
	if _, err := s.Put(ctx, "", 0, w); !errors.Is(err, ErrStale) {
		t.Fatalf("second base 0: %v", err)
	}
	w.Tabs = w.Tabs[:1]
	if v, err = s.Put(ctx, "", 1, w); err != nil || v != 2 {
		t.Fatalf("put on 1: %d %v", v, err)
	}
	if _, err := s.Put(ctx, "", 1, w); !errors.Is(err, ErrStale) {
		t.Fatalf("stale put: %v", err)
	}
	got, v, err := s.Get(ctx, "")
	if err != nil || v != 2 || !slices.Equal(paths(got), []string{"a.md"}) || got.Main.Line != 40 || got.Side != nil {
		t.Fatalf("get: %+v %d %v", got, v, err)
	}
	// Each session has its own.
	if got, v, _ := s.Get(ctx, "CS451 questions"); v != 0 || len(got.Tabs) != 0 {
		t.Fatalf("session workspace: %+v %d", got, v)
	}
	if _, err := s.Put(ctx, "", 2, Workspace{Tabs: []Place{{Path: "../x"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid put: %v", err)
	}
	// Valid paths, but too much in all.
	long := Workspace{}
	for i := range MaxTabs {
		long.Tabs = append(long.Tabs, Place{Path: strings.Repeat("folder/", 250) + fmt.Sprint(i) + ".md"})
	}
	if err := long.Valid(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "", 2, long); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized put: %v", err)
	}
}

func TestEnter(t *testing.T) {
	s := newStore(t)
	if cur, err := s.Current(ctx); err != nil || cur != "" {
		t.Fatalf("current: %q %v", cur, err)
	}
	if _, err := s.Put(ctx, "", 0, Workspace{Tabs: []Place{{Path: "a.md"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Enter(ctx, "CS451 questions"); err != nil {
		t.Fatal(err)
	}
	if cur, _ := s.Current(ctx); cur != "CS451 questions" {
		t.Fatalf("current: %q", cur)
	}
	// Entering made an empty row at version 0, which a first save takes.
	if v, err := s.Put(ctx, "CS451 questions", 0, Workspace{Tabs: []Place{{Path: "b.md"}}}); err != nil || v != 1 {
		t.Fatalf("put after enter: %d %v", v, err)
	}
	if err := s.Enter(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Enter(ctx, "CS451 questions"); err != nil {
		t.Fatal(err)
	}
	got, v, _ := s.Get(ctx, "CS451 questions")
	if cur, _ := s.Current(ctx); cur != "CS451 questions" || v != 1 || !slices.Equal(paths(got), []string{"b.md"}) {
		t.Fatalf("re-entered: %q %d %+v", cur, v, got)
	}
	if got, _, _ := s.Get(ctx, ""); !slices.Equal(paths(got), []string{"a.md"}) {
		t.Fatalf("default kept: %+v", got)
	}
}

func move(s *Store, from, to string, folder bool) {
	s.Apply(ctx, vault.Change{Op: vault.OpMove, Path: from, To: to, Folder: folder})
}

func TestFollowMoves(t *testing.T) {
	s := newStore(t)
	w := Workspace{
		Tabs: []Place{{Path: "Fall 2026/CS451/a.md", Spot: Spot{Line: 7}}, {Path: "Fall 2026/CS4510/b.md"}, {Path: "c.md"}},
		Main: place("Fall 2026/CS451/a.md", 7),
		Side: &Place{Path: "Fall 2026/CS451/Slides/d.pdf", Spot: Spot{Page: 4}},
	}
	if _, err := s.Put(ctx, "", 0, w); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "S", 0, Workspace{Tabs: []Place{{Path: "Fall 2026/CS451/a.md"}}}); err != nil {
		t.Fatal(err)
	}

	// A folder move takes everything under it, in every workspace, and
	// nothing in a folder that only starts the same.
	move(s, "Fall 2026/CS451", "Fall 2026/Done/CS451", true)
	got, v, _ := s.Get(ctx, "")
	want := []string{"Fall 2026/Done/CS451/a.md", "Fall 2026/CS4510/b.md", "c.md"}
	if v != 2 || !slices.Equal(paths(got), want) || got.Main.Path != want[0] || got.Main.Line != 7 ||
		got.Side.Path != "Fall 2026/Done/CS451/Slides/d.pdf" || got.Side.Page != 4 || got.Tabs[0].Line != 7 {
		t.Fatalf("after folder move: %d %+v", v, got)
	}
	if got, v, _ := s.Get(ctx, "S"); v != 2 || got.Tabs[0].Path != want[0] {
		t.Fatalf("other workspace: %d %+v", v, got)
	}

	// A move that touches nothing leaves the version alone.
	move(s, "elsewhere.md", "there.md", false)
	if _, v, _ := s.Get(ctx, ""); v != 2 {
		t.Fatalf("version after an unrelated move: %d", v)
	}

	// Deleting keeps the tab, so it can show the file is gone.
	s.Apply(ctx, vault.Change{Op: vault.OpDelete, Path: "c.md", To: ".trash/c.md"})
	if got, v, _ := s.Get(ctx, ""); v != 2 || len(got.Tabs) != 3 {
		t.Fatalf("after delete: %d %+v", v, got)
	}

	// A file moved onto a path a gone tab still holds becomes that one tab.
	move(s, "Fall 2026/CS4510/b.md", "c.md", false)
	if got, _, _ := s.Get(ctx, ""); !slices.Equal(paths(got), []string{"Fall 2026/Done/CS451/a.md", "c.md"}) {
		t.Fatalf("after a move onto a gone tab: %+v", got)
	}
}

func TestFollowSessionRename(t *testing.T) {
	s := newStore(t)
	if err := s.Enter(ctx, "Old name"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "Old name", 0, Workspace{Tabs: []Place{{Path: "Sessions/Old name/Recap.md"}}}); err != nil {
		t.Fatal(err)
	}
	// A stale row under the new name, from a session deleted before.
	if _, err := s.Put(ctx, "New name", 0, Workspace{Tabs: []Place{{Path: "stale.md"}}}); err != nil {
		t.Fatal(err)
	}
	move(s, "Sessions/Old name", "Sessions/New name", true)
	if cur, _ := s.Current(ctx); cur != "New name" {
		t.Fatalf("current after rename: %q", cur)
	}
	got, v, _ := s.Get(ctx, "New name")
	if !slices.Equal(paths(got), []string{"Sessions/New name/Recap.md"}) || v != 3 {
		t.Fatalf("renamed workspace: %d %+v", v, got)
	}
	if _, v, _ := s.Get(ctx, "Old name"); v != 0 {
		t.Fatalf("old row left: %d", v)
	}
	// A session folder moved out of Sessions/ keeps its row under the old id,
	// so restoring it brings the tabs back.
	move(s, "Sessions/New name", ".trash/New name", true)
	if _, v, _ := s.Get(ctx, "New name"); v == 0 {
		t.Fatal("row lost when the session went to the trash")
	}
}

func TestCorruptRow(t *testing.T) {
	s := newStore(t)
	if _, err := s.db.Exec(`INSERT INTO workspaces (session, data, version) VALUES ('', '{"tabs":[{"path":"../x"}]}', 4)`); err != nil {
		t.Fatal(err)
	}
	got, v, err := s.Get(ctx, "")
	if err != nil || v != 4 || len(got.Tabs) != 0 {
		t.Fatalf("corrupt row: %+v %d %v", got, v, err)
	}
	// It can be saved over.
	if _, err := s.Put(ctx, "", 4, Workspace{}); err != nil {
		t.Fatal(err)
	}
}

// Saves from many windows on one version: at most one lands (none when the move goes first and
// changes the version), the rest are told they are stale. A move running alongside never loses
// the save that landed or leaves an old path behind.
func TestConcurrentPuts(t *testing.T) {
	s := newStore(t)
	if _, err := s.Put(ctx, "", 0, Workspace{Tabs: []Place{{Path: "Notes/a.md"}}}); err != nil {
		t.Fatal(err)
	}
	for round := range 10 {
		_, base, err := s.Get(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		from, to := "Notes", "Old"
		if round%2 == 1 {
			from, to = to, from
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		landed, stale, kept := 0, 0, ""
		for i := range 8 {
			wg.Go(func() {
				w, _, err := s.Get(ctx, "")
				if err != nil {
					t.Error(err)
					return
				}
				w.Tabs = append(w.Tabs, Place{Path: fmt.Sprintf("%s/new-%d-%d.md", from, round, i)})
				_, err = s.Put(ctx, "", base, w)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil:
					landed++
					kept = fmt.Sprintf("new-%d-%d.md", round, i)
				case errors.Is(err, ErrStale):
					stale++
				default:
					t.Error(err)
				}
			})
		}
		wg.Go(func() { s.Apply(ctx, vault.Change{Op: vault.OpMove, Path: from, To: to, Folder: true}) })
		wg.Wait()
		if landed > 1 || landed+stale != 8 {
			t.Fatalf("round %d: %d landed, %d stale", round, landed, stale)
		}
		w, _, err := s.Get(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		// A save that landed before the move was moved with it. One sent after it was stale, since
		// the move changed the row and so its version.
		for _, p := range paths(w) {
			if strings.HasPrefix(p, from+"/") {
				t.Fatalf("round %d: %s was not moved: %v", round, p, paths(w))
			}
		}
		if kept != "" && !slices.Contains(paths(w), to+"/"+kept) {
			t.Fatalf("round %d: the save that landed is lost: %v", round, paths(w))
		}
	}
}

// A save sent under a session's old name goes to the name it has now, and
// never to another session that took a name over.
func TestRenamedNames(t *testing.T) {
	s := newStore(t)
	move := func(from, to string) {
		s.Apply(ctx, vault.Change{Op: vault.OpMove, Path: from, To: to, Folder: true})
	}
	names := func(id string) []string {
		n := s.Names(id)
		slices.Sort(n[1:])
		return n
	}
	for _, id := range []string{"X", "A", "B"} {
		if err := s.Enter(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	move("Sessions/X", "Sessions/Y")
	move("Sessions/Y", "Sessions/Z")
	if s.Renamed("X") != "Z" || s.Renamed("Y") != "Z" || !slices.Equal(names("X"), []string{"Z", "X", "Y"}) {
		t.Fatalf("chain: %q %q %v", s.Renamed("X"), s.Renamed("Y"), names("X"))
	}
	// A new session named Y is another session.
	s.Apply(ctx, vault.Change{Op: vault.OpCreate, Path: "Sessions/Y/session.yaml"})
	if s.Renamed("Y") != "" || s.Renamed("X") != "Z" || !slices.Equal(names("Z"), []string{"Z", "X"}) {
		t.Fatalf("new Y: %q %q %v", s.Renamed("Y"), s.Renamed("X"), names("Z"))
	}
	// So is a folder brought back from the trash as Z.
	move(".trash/Sessions/Q", "Sessions/Z")
	if s.Renamed("X") != "" || !slices.Equal(names("Z"), []string{"Z"}) {
		t.Fatalf("restored Z: %q %v", s.Renamed("X"), names("Z"))
	}
	// And one renamed onto a name another left: A to C, then C deleted, B to C.
	move("Sessions/A", "Sessions/C")
	move("Sessions/B", "Sessions/C")
	if s.Renamed("A") != "" || s.Renamed("B") != "C" {
		t.Fatalf("renamed onto: %q %q", s.Renamed("A"), s.Renamed("B"))
	}
	// A move inside a session's folder is not a rename.
	move("Sessions/C/Notes", "Sessions/C/Old notes")
	if s.Renamed("C") != "" || len(s.Names("C")) != 2 {
		t.Fatalf("inside: %v", s.Names("C"))
	}
}
