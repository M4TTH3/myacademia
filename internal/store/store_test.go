package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenCreatesLayoutAndMigrates(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")

	d, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{d.Vault, d.State} {
		st, err := os.Stat(p)
		if err != nil || !st.IsDir() {
			t.Fatalf("%s not created: %v", p, err)
		}
		if st.Mode().Perm() != 0o700 {
			t.Errorf("%s has mode %v, want 0700", p, st.Mode().Perm())
		}
	}
	var version int
	if err := d.DB.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != len(migrations) {
		t.Fatalf("user_version = %d, want %d", version, len(migrations))
	}
	if _, err := d.DB.Exec("INSERT INTO sessions (token_hash, created_at, expires_at) VALUES ('x', 1, 2)"); err != nil {
		t.Fatal(err)
	}
	d.Close()

	// Reopening is a no-op for migrations and keeps the data.
	d, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	if err := d.DB.QueryRow("SELECT count(*) FROM sessions").Scan(&n); err != nil || n != 1 {
		t.Fatalf("after reopen: n=%d err=%v", n, err)
	}
}

func TestRefusesNewerSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := OpenDB(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := OpenDB(ctx, path); err == nil {
		t.Fatal("opened a database from a newer server")
	}
}

// Everything the server writes under state/ is private: the database and
// SQLite's -wal and -shm files are 0600.
func TestStateFilesArePrivate(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	d, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Write something so the WAL and shared-memory files exist.
	if _, err := d.DB.Exec("INSERT INTO sessions (token_hash, created_at, expires_at) VALUES ('x', 1, 2)"); err != nil {
		t.Fatal(err)
	}
	seen := 0
	err = filepath.WalkDir(d.State, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		want := os.FileMode(0o600)
		if de.IsDir() {
			want = 0o700
		} else {
			seen++
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v", p, st.Mode().Perm(), want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 2 {
		t.Fatalf("expected the database and its WAL files, saw %d files", seen)
	}
}

// Older installs created the database with 0644. Opening tightens it.
func TestOpenTightensExistingDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "x.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := OpenDB(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", st.Mode().Perm())
	}
}

// The index needs FTS5, which the pure-Go driver must have built in.
func TestFTS5(t *testing.T) {
	db, err := OpenDB(context.Background(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO files_fts (rowid, path, title, body) VALUES (1, 'a.md', 'A', 'breadth first search')`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM files_fts WHERE files_fts MATCH '"search"'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}
