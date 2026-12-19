package lease

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"myacademia/internal/store"
)

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	db, err := store.OpenDB(context.Background(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := time.Unix(1_800_000_000, 0)
	s := New(db, time.Minute)
	s.now = func() time.Time { return now }
	return s, &now
}

func TestLeaseLifecycle(t *testing.T) {
	ctx := context.Background()
	s, now := newStore(t)

	l, err := s.Acquire(ctx, "a/b.md", "web")
	if err != nil || l.Holder != "web" || !l.ExpiresAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("acquire: %+v %v", l, err)
	}
	// Another actor is busy, on the file and on a folder holding it.
	var busy *BusyError
	if _, err := s.Acquire(ctx, "a/b.md", "key:claude"); !errors.As(err, &busy) || busy.Holder != "web" {
		t.Fatalf("second holder: %v", err)
	}
	for _, p := range []string{"a/b.md", "a"} {
		if err := s.Check(ctx, "key:claude", p); !errors.As(err, &busy) {
			t.Errorf("check %s: %v", p, err)
		}
	}
	// Not busy for the holder, for siblings, or for a prefix that is not a folder.
	for _, c := range []struct{ actor, path string }{{"web", "a/b.md"}, {"key:claude", "a/c.md"}, {"key:claude", "a/b"}, {"key:claude", "a/b.md.bak"}} {
		if err := s.Check(ctx, c.actor, c.path); err != nil {
			t.Errorf("check %s by %s: %v", c.path, c.actor, err)
		}
	}
	// Renewal extends it.
	*now = now.Add(50 * time.Second)
	if l, err = s.Acquire(ctx, "a/b.md", "web"); err != nil || !l.ExpiresAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("renew: %+v %v", l, err)
	}
	// Only the holder can release.
	if err := s.Release(ctx, "a/b.md", "key:claude"); !errors.As(err, &busy) {
		t.Fatalf("release by other: %v", err)
	}
	if err := s.Release(ctx, "a/b.md", "web"); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, "key:claude", "a/b.md"); err != nil {
		t.Fatalf("after release: %v", err)
	}

	// Expiry frees it without a release.
	s.Acquire(ctx, "c.md", "web")
	*now = now.Add(61 * time.Second)
	if err := s.Check(ctx, "key:claude", "c.md"); err != nil {
		t.Fatalf("expired lease still busy: %v", err)
	}
	if _, ok, _ := s.Get(ctx, "c.md"); ok {
		t.Fatal("expired lease returned")
	}
	if _, err := s.Acquire(ctx, "c.md", "key:claude"); err != nil {
		t.Fatalf("acquire after expiry: %v", err)
	}
}

// Subtree checks compare bytes, so non-ASCII folder names work.
func TestLeaseUnicodeFolder(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	s.Acquire(ctx, "Übung/Blatt 1.md", "web")
	var busy *BusyError
	if err := s.Check(ctx, "key:claude", "Übung"); !errors.As(err, &busy) {
		t.Fatalf("check: %v", err)
	}
}
