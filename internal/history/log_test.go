package history

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestChangeLog(t *testing.T) {
	f := newFixture(t, "")
	start := time.Now().Add(-time.Second)
	a := f.write(t, "web", "a.md", "a\n", "")
	f.write(t, "web", "a.md", "a2\n", a)
	f.write(t, "key:claude", "mine.md", "mine\n", "")
	f.write(t, "key:phone", "b.md", "b\n", "")
	if _, err := f.v.Move(ctx, "web", "b.md", "c.md", HashOf("b\n")); err != nil {
		t.Fatal(err)
	}
	f.commit(t, "")
	// Changes kept after the commit, and one made outside the app.
	if err := os.WriteFile(filepath.Join(f.dir, "outside.md"), []byte("o\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.commit(t, "")
	if _, err := f.v.Delete(ctx, "web", "c.md", HashOf("b\n")); err != nil {
		t.Fatal(err)
	}

	sum, err := f.hist.Changes(ctx, start, "key:claude", 10)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Changes != 6 || sum.Files != 4 || sum.ByActor["web"] != 4 || sum.ByActor["key:phone"] != 1 || sum.ByActor[OutsideActor] != 1 || sum.ByActor["key:claude"] != 0 {
		t.Fatalf("summary: %+v", sum)
	}
	got := map[string]FileChange{}
	var order []string
	for _, c := range sum.Latest {
		got[c.Path] = c
		order = append(order, c.Path)
	}
	if !slices.Equal(order, []string{"c.md", "outside.md", "b.md", "a.md"}) {
		t.Fatalf("order: %v", order)
	}
	if c := got["a.md"]; c.Op != "write" || c.Times != 2 || !slices.Equal(c.By, []string{"web"}) {
		t.Fatalf("a.md: %+v", c)
	}
	if c := got["b.md"]; c.Op != "move" || c.To != "c.md" || c.Times != 2 || len(c.By) != 2 {
		t.Fatalf("b.md: %+v", c)
	}
	if c := got["c.md"]; c.Op != "delete" || c.To != ".trash/c.md" {
		t.Fatalf("c.md: %+v", c)
	}
	if c := got["outside.md"]; c.Op != OpOutside || !slices.Equal(c.By, []string{OutsideActor}) {
		t.Fatalf("outside.md: %+v", c)
	}

	// The limit keeps the newest paths, and a later start leaves out older changes.
	if sum, _ := f.hist.Changes(ctx, start, "", 1); len(sum.Latest) != 1 || sum.Files != 5 || sum.Latest[0].Path != "c.md" {
		t.Fatalf("limit: %+v", sum)
	}
	if sum, _ := f.hist.Changes(ctx, time.Now(), "", 10); sum.Changes != 0 || sum.Latest == nil {
		t.Fatalf("nothing since now: %+v", sum)
	}

	// A commit drops entries older than LogKeep.
	if _, err := f.hist.db.ExecContext(ctx, `UPDATE vault_log SET at = at - ? WHERE path = 'a.md'`, (LogKeep + time.Hour).Milliseconds()); err != nil {
		t.Fatal(err)
	}
	f.write(t, "web", "d.md", "d\n", "")
	f.commit(t, "")
	var n int
	f.hist.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_log WHERE path = 'a.md'`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d old entries kept", n)
	}
}
