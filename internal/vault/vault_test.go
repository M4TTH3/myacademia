package vault

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

func newVault(t *testing.T, leases Leases) (*Vault, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "vault")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	v, err := Open(Options{Dir: dir, MaxFileSize: 1 << 20, Leases: leases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return v, dir
}

func write(t *testing.T, v *Vault, p, content, base string) Written {
	t.Helper()
	w, err := v.Write(ctx, "web", p, strings.NewReader(content), base)
	if err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	return w
}

func readAll(t *testing.T, v *Vault, p string) string {
	t.Helper()
	f, err := v.Read(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	defer f.Close()
	b, _ := io.ReadAll(f)
	return string(b)
}

func TestClean(t *testing.T) {
	good := []string{"", "a.md", "Fall 2026/CS451/Q&A.md", "-dash.md", `a "quoted" (1) ü.md`, ".trash/x.md", "a*[b].md"}
	for _, p := range good {
		if got, err := Clean(p); err != nil || got != p {
			t.Errorf("Clean(%q) = %q, %v", p, got, err)
		}
	}
	bad := []string{
		"/etc/passwd", "../x", "a/../../x", "a/..", "./a", "a/./b", "a//b", "a/", "/",
		"a\x00b", "a\nb", "a\\b", "\x7f", ".jj", ".jj/repo", "a/.jj/x", ".JJ/x",
		".academia-tmp-123", "a/.academia-tmp-x", string([]byte{0xff, 'a'}), strings.Repeat("x", 256),
	}
	for _, p := range bad {
		if _, err := Clean(p); !errors.Is(err, ErrBadPath) {
			t.Errorf("Clean(%q) accepted", p)
		}
	}
}

func TestWriteCreateConflict(t *testing.T) {
	v, dir := newVault(t, nil)
	w := write(t, v, "notes/a.md", "one", "")
	if !w.Created || w.Hash != HashBytes([]byte("one")) || w.Path != "notes/a.md" || w.Size != 3 {
		t.Fatalf("create: %+v", w)
	}

	// Creating again fails and reports the current hash.
	_, err := v.Write(ctx, "web", "notes/a.md", strings.NewReader("two"), "")
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Reason != "exists" || ce.Current != w.Hash {
		t.Fatalf("second create: %v", err)
	}
	// A stale base hash is a conflict.
	_, err = v.Write(ctx, "web", "notes/a.md", strings.NewReader("two"), HashBytes([]byte("other")))
	if !errors.As(err, &ce) || ce.Reason != "changed" || ce.Current != w.Hash {
		t.Fatalf("stale base: %v", err)
	}
	if readAll(t, v, "notes/a.md") != "one" {
		t.Fatal("refused write changed the file")
	}
	// The right base hash replaces it.
	w2 := write(t, v, "notes/a.md", "two", w.Hash)
	if w2.Created || w2.Hash != HashBytes([]byte("two")) || readAll(t, v, "notes/a.md") != "two" {
		t.Fatalf("replace: %+v", w2)
	}
	// A base hash for a file that does not exist is a conflict.
	_, err = v.Write(ctx, "web", "notes/gone.md", strings.NewReader("x"), w.Hash)
	if !errors.As(err, &ce) || ce.Reason != "missing" || ce.Current != "" {
		t.Fatalf("missing: %v", err)
	}
	// Changed on disk behind the vault's back: the cached hash must not hide it.
	if err := os.WriteFile(filepath.Join(dir, "notes/a.md"), []byte("three"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = v.Write(ctx, "web", "notes/a.md", strings.NewReader("four"), w2.Hash)
	if !errors.As(err, &ce) || ce.Current != HashBytes([]byte("three")) {
		t.Fatalf("outside change not detected: %v", err)
	}
	// No temporary files are left behind.
	assertNoTemps(t, dir)
}

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), tmpPrefix) {
			t.Errorf("temporary file left: %s", p)
		}
		return nil
	})
}

func TestWriteTooLarge(t *testing.T) {
	v, dir := newVault(t, nil)
	_, err := v.Write(ctx, "web", "big.bin", strings.NewReader(strings.Repeat("x", 1<<20+1)), "")
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if _, err := v.Stat("big.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatal("too-large file was written")
	}
	assertNoTemps(t, dir)
	// Exactly the limit is fine.
	write(t, v, "max.bin", strings.Repeat("x", 1<<20), "")
}

func TestObserversSeeEveryChange(t *testing.T) {
	v, _ := newVault(t, nil)
	var got []string
	v.Observe(func(_ context.Context, c Change) {
		got = append(got, string(c.Op)+" "+c.Path+" "+c.To)
	})
	w := write(t, v, "a.md", "1", "")
	w = write(t, v, "a.md", "2", w.Hash)
	write(t, v, "a.md", "2", w.Hash) // same content: no change
	v.Mkdir(ctx, "web", "f")
	v.Move(ctx, "web", "a.md", "f/b.md", w.Hash)
	v.Delete(ctx, "web", "f", "")
	want := []string{"create a.md ", "write a.md ", "mkdir f ", "move a.md f/b.md", "delete f .trash/f"}
	if !slices.Equal(got, want) {
		t.Fatalf("changes:\n%q\nwant\n%q", got, want)
	}
}

func TestMoveAndDelete(t *testing.T) {
	v, dir := newVault(t, nil)
	a := write(t, v, "a.md", "A", "")
	write(t, v, "b.md", "B", "")

	var ce *ConflictError
	if _, err := v.Move(ctx, "web", "a.md", "x/a.md", ""); !errors.As(err, &ce) || ce.Reason != "base_required" {
		t.Fatalf("move without base: %v", err)
	}
	var ee *ExistsError
	if _, err := v.Move(ctx, "web", "a.md", "b.md", a.Hash); !errors.As(err, &ee) {
		t.Fatalf("move onto existing: %v", err)
	}
	if _, err := v.Move(ctx, "web", "a.md", "x/y/a.md", a.Hash); err != nil {
		t.Fatal(err)
	}
	if readAll(t, v, "x/y/a.md") != "A" {
		t.Fatal("moved content")
	}
	// Folders move without a hash, but not into themselves.
	if _, err := v.Move(ctx, "web", "x", "x/y/z", ""); !errors.Is(err, ErrBadPath) {
		t.Fatalf("into itself: %v", err)
	}
	if _, err := v.Move(ctx, "web", "x", "z", ""); err != nil {
		t.Fatal(err)
	}

	// Delete moves to the trash, keeping the path. Clashes get a suffix.
	if _, err := v.Delete(ctx, "web", "z/y/a.md", ""); !errors.As(err, &ce) {
		t.Fatalf("delete without base: %v", err)
	}
	tp, err := v.Delete(ctx, "web", "z/y/a.md", a.Hash)
	if err != nil || tp != ".trash/z/y/a.md" {
		t.Fatalf("delete: %q %v", tp, err)
	}
	a2 := write(t, v, "z/y/a.md", "A2", "")
	tp, err = v.Delete(ctx, "web", "z/y/a.md", a2.Hash)
	if err != nil || tp != ".trash/z/y/a (trash 2).md" {
		t.Fatalf("second delete: %q %v", tp, err)
	}
	if readAll(t, v, ".trash/z/y/a (trash 2).md") != "A2" {
		t.Fatal("trash content")
	}
	// The trash is listable, and things can be moved back.
	es, err := v.List(".trash/z/y")
	if err != nil || len(es) != 2 {
		t.Fatalf("list trash: %v %v", es, err)
	}
	if _, err := v.Move(ctx, "web", ".trash/z/y/a.md", "a.md", a.Hash); err != nil {
		t.Fatal(err)
	}
	// Deleting inside the trash is permanent.
	if tp, err := v.Delete(ctx, "web", ".trash/z", ""); err != nil || tp != "" {
		t.Fatalf("permanent delete: %q %v", tp, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".trash/z")); !os.IsNotExist(err) {
		t.Fatal("not deleted for good")
	}
	// The trash folder itself cannot move, and the root cannot be deleted.
	if _, err := v.Move(ctx, "web", ".trash", "t", ""); !errors.Is(err, ErrBadPath) {
		t.Fatalf("moved the trash: %v", err)
	}
	if _, err := v.Delete(ctx, "web", "", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("deleted the root: %v", err)
	}
}

func TestMkdir(t *testing.T) {
	v, _ := newVault(t, nil)
	if _, err := v.Mkdir(ctx, "web", "a/b/c"); err != nil {
		t.Fatal(err)
	}
	var ee *ExistsError
	if _, err := v.Mkdir(ctx, "web", "a/b"); !errors.As(err, &ee) {
		t.Fatalf("existing: %v", err)
	}
	write(t, v, "f.md", "x", "")
	if _, err := v.Mkdir(ctx, "web", "f.md/sub"); !errors.Is(err, ErrNotFolder) {
		t.Fatalf("under a file: %v", err)
	}
	if _, err := v.Write(ctx, "web", "f.md/x.md", strings.NewReader("x"), ""); !errors.Is(err, ErrNotFolder) {
		t.Fatalf("write under a file: %v", err)
	}
	if _, err := v.Write(ctx, "web", "a/b", strings.NewReader("x"), ""); !errors.Is(err, ErrIsFolder) {
		t.Fatalf("write onto a folder: %v", err)
	}
}

// .jj is never listed, read, written, moved or walked.
func TestJJIsOffLimits(t *testing.T) {
	v, dir := newVault(t, nil)
	os.MkdirAll(filepath.Join(dir, ".jj/repo"), 0o700)
	os.WriteFile(filepath.Join(dir, ".jj/repo/secret"), []byte("x"), 0o600)
	write(t, v, "a.md", "A", "")

	es, _ := v.List("")
	for _, e := range es {
		if e.Name == ".jj" {
			t.Fatal(".jj listed")
		}
	}
	v.Walk("", func(e Entry) error {
		if strings.HasPrefix(e.Path, ".jj") {
			t.Fatalf("walked %s", e.Path)
		}
		return nil
	})
	if _, err := v.Read(".jj/repo/secret"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("read: %v", err)
	}
	if _, err := v.Write(ctx, "web", ".jj/x", strings.NewReader("x"), ""); !errors.Is(err, ErrBadPath) {
		t.Fatalf("write: %v", err)
	}
	if _, err := v.Move(ctx, "web", "a.md", ".jj/a.md", ""); !errors.Is(err, ErrBadPath) {
		t.Fatalf("move in: %v", err)
	}
	if _, err := v.Move(ctx, "web", ".jj", "x", ""); !errors.Is(err, ErrBadPath) {
		t.Fatalf("move out: %v", err)
	}
	if _, err := v.Delete(ctx, "web", ".jj", ""); !errors.Is(err, ErrBadPath) {
		t.Fatalf("delete: %v", err)
	}
}

// A symlink pointing outside the vault is not followed: not listed, not
// readable, not walked, and not usable as a folder to write through.
func TestSymlinkOutsideNotFollowed(t *testing.T) {
	v, dir := newVault(t, nil)
	outside := filepath.Join(filepath.Dir(dir), "outside")
	os.Mkdir(outside, 0o700)
	os.WriteFile(filepath.Join(outside, "secret.md"), []byte("OUTSIDE"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "link"))
	os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(dir, "file-link.md"))
	write(t, v, "real.md", "x", "")

	es, _ := v.List("")
	if len(es) != 1 || es[0].Name != "real.md" {
		t.Fatalf("listed: %+v", es)
	}
	v.Walk("", func(e Entry) error {
		if e.Path != "real.md" {
			t.Fatalf("walked %s", e.Path)
		}
		return nil
	})
	for _, p := range []string{"link/secret.md", "file-link.md", "link"} {
		if _, err := v.Read(p); err == nil {
			t.Errorf("read %s", p)
		}
	}
	if _, err := v.Write(ctx, "web", "link/new.md", strings.NewReader("x"), ""); err == nil {
		t.Fatal("wrote through a symlink out of the vault")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.md")); err == nil {
		t.Fatal("file created outside the vault")
	}
	if _, err := v.Delete(ctx, "web", "file-link.md", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete symlink: %v", err)
	}
}

type fakeLeases map[string]string // path -> holder

func (f fakeLeases) Check(_ context.Context, actor string, paths ...string) error {
	for _, p := range paths {
		for lp, holder := range f {
			if holder != actor && Within(lp, p) {
				return errors.New("busy")
			}
		}
	}
	return nil
}

func TestLeasesAreChecked(t *testing.T) {
	leases := fakeLeases{}
	v, _ := newVault(t, leases)
	a := write(t, v, "f/a.md", "A", "")
	leases["f/a.md"] = "web"

	if _, err := v.Write(ctx, "key:claude", "f/a.md", strings.NewReader("B"), a.Hash); err == nil {
		t.Fatal("key wrote a leased file")
	}
	if _, err := v.Move(ctx, "key:claude", "f", "g", ""); err == nil {
		t.Fatal("key moved a folder holding a leased file")
	}
	if _, err := v.Delete(ctx, "key:claude", "f/a.md", a.Hash); err == nil {
		t.Fatal("key deleted a leased file")
	}
	// The holder can still save.
	write(t, v, "f/a.md", "B", a.Hash)
}

func TestCommitIsAllOrNothing(t *testing.T) {
	v, dir := newVault(t, nil)
	write(t, v, "up/taken.md", "old", "")
	s1, err := v.Stage("up/new.md", func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err })
	if err != nil {
		t.Fatal(err)
	}
	s2, err := v.Stage("up/taken.md", func(w io.Writer) error { _, err := io.WriteString(w, "replaced"); return err })
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.Commit(ctx, "web", []Put{{Staged: s1}, {Staged: s2}})
	var be *BatchError
	if !errors.As(err, &be) || be.Errs[0] != nil || be.Errs[1] == nil {
		t.Fatalf("err = %v", err)
	}
	if _, err := v.Stat("up/new.md"); !errors.Is(err, ErrNotFound) {
		t.Fatal("partial commit")
	}
	assertNoTemps(t, dir)
}

func TestCommitFileInTheWayOfAnother(t *testing.T) {
	v, dir := newVault(t, nil)
	var puts []Put
	for _, p := range []string{"x/a", "x/a/b.md"} {
		s, err := v.Stage(p, func(w io.Writer) error { _, err := io.WriteString(w, p); return err })
		if err != nil {
			t.Fatal(err)
		}
		puts = append(puts, Put{Staged: s})
	}
	_, err := v.Commit(ctx, "web", puts)
	var be *BatchError
	if !errors.As(err, &be) || be.Errs[0] != nil || !errors.Is(be.Errs[1], ErrNotFolder) {
		t.Fatalf("err = %v", err)
	}
	if _, err := v.Stat("x"); !errors.Is(err, ErrNotFound) {
		t.Fatal("partial commit")
	}
	assertNoTemps(t, dir)
}

func TestStaleTempsRemovedAtOpen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	os.MkdirAll(filepath.Join(dir, "a"), 0o700)
	os.WriteFile(filepath.Join(dir, "a", tmpPrefix+"abc"), []byte("partial"), 0o600)
	v, err := Open(Options{Dir: dir, MaxFileSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	assertNoTemps(t, dir)
}

func TestHidden(t *testing.T) {
	for p, want := range map[string]bool{"a.md": false, ".trash/a.md": true, "a/.obsidian/x": true, "a/b.c/d.md": false} {
		if Hidden(p) != want {
			t.Errorf("Hidden(%q) = %v", p, !want)
		}
	}
}

// A file moved onto a path whose old file is still cached, with the same
// size and mtime, must not be read with the old hash.
func TestMoveForgetsDestinationHash(t *testing.T) {
	v, dir := newVault(t, nil)
	write(t, v, "a.md", "AAAA", "")
	b := write(t, v, "b.md", "BBBB", "")
	same := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, p := range []string{"a.md", "b.md"} {
		os.Chtimes(filepath.Join(dir, p), same, same)
	}
	readAll(t, v, "a.md") // caches a.md
	os.Remove(filepath.Join(dir, "a.md"))
	if _, err := v.Move(ctx, "web", "b.md", "a.md", b.Hash); err != nil {
		t.Fatal(err)
	}
	f, err := v.Read("a.md")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if f.Hash != b.Hash {
		t.Fatal("read the moved file with the old file's cached hash")
	}
}

// A refused or failed write leaves no folders behind.
func TestRefusedWriteCreatesNoFolders(t *testing.T) {
	v, dir := newVault(t, nil)
	write(t, v, "taken.md", "old", "")
	s1, err := v.Stage("new/deep/a.md", func(w io.Writer) error { _, err := io.WriteString(w, "a"); return err })
	if err != nil {
		t.Fatal(err)
	}
	s2, err := v.Stage("taken.md", func(w io.Writer) error { _, err := io.WriteString(w, "b"); return err })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Commit(ctx, "web", []Put{{Staged: s1}, {Staged: s2}}); err == nil {
		t.Fatal("commit should be refused")
	}
	if _, err := v.Write(ctx, "web", "big/x.bin", strings.NewReader(strings.Repeat("x", 1<<20+1)), ""); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	for _, p := range []string{"new", "big"} {
		if _, err := v.Stat(p); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s was created", p)
		}
	}
	assertNoTemps(t, dir)
	write(t, v, "new/deep/a.md", "a", "")
}

// A file in the trash where a deleted item's folder should go must not
// block the delete.
func TestDeleteAroundFileInTrash(t *testing.T) {
	v, _ := newVault(t, nil)
	w := write(t, v, "Notes", "a file", "")
	if _, err := v.Delete(ctx, "web", "Notes", w.Hash); err != nil {
		t.Fatal(err)
	}
	w = write(t, v, "Notes/a.md", "a note", "")
	got, err := v.Delete(ctx, "web", "Notes/a.md", w.Hash)
	if err != nil || got != ".trash/Notes (trash 2)/a.md" {
		t.Fatalf("got %q, %v", got, err)
	}
	if readAll(t, v, got) != "a note" || readAll(t, v, ".trash/Notes") != "a file" {
		t.Fatal("wrong content in the trash")
	}
}

// A symlinked folder that stays inside the vault is not followed either, so
// it cannot reach .jj.
func TestSymlinkInsideNotFollowed(t *testing.T) {
	v, dir := newVault(t, nil)
	os.MkdirAll(filepath.Join(dir, ".jj", "repo"), 0o700)
	os.WriteFile(filepath.Join(dir, ".jj", "repo", "type"), []byte("secret"), 0o600)
	os.Symlink(".jj", filepath.Join(dir, "notes"))
	w := write(t, v, "a.md", "a", "")
	os.Symlink(".jj", filepath.Join(dir, TrashDir))

	if _, err := v.Read("notes/repo/type"); !errors.Is(err, ErrNotFound) {
		t.Errorf("read through link: %v", err)
	}
	if _, err := v.Write(ctx, "web", "notes/planted.md", strings.NewReader("x"), ""); err == nil {
		t.Error("wrote through link")
	}
	if _, err := v.Write(ctx, "web", "notes/repo/type", strings.NewReader("x"), ""); err == nil || strings.Contains(err.Error(), HashBytes([]byte("secret"))) {
		t.Errorf("replace through link: %v", err)
	}
	if _, err := v.Mkdir(ctx, "web", "notes/new"); err == nil {
		t.Error("mkdir through link")
	}
	if _, err := v.Move(ctx, "web", "a.md", "notes/a.md", w.Hash); err == nil {
		t.Error("moved through link")
	}
	if _, err := v.Delete(ctx, "web", "a.md", w.Hash); err == nil {
		t.Error("deleted into a linked trash")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".jj", "repo", "type")); string(b) != "secret" {
		t.Error(".jj changed")
	}
	if es, _ := os.ReadDir(filepath.Join(dir, ".jj")); len(es) != 1 {
		t.Errorf(".jj has %d entries", len(es))
	}
}

func TestProtectedFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	os.Mkdir(dir, 0o700)
	const p = "Skills/session-recap/SKILL.md"
	v, err := Open(Options{Dir: dir, MaxFileSize: 1 << 20, Protected: []string{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	w := write(t, v, p, "# Recap\n", "")
	write(t, v, "Skills/session-recap/extra.md", "x", "")

	// Never empty, never gone, never moved: not the file, its folder or Skills.
	for _, body := range []string{"", " \n\t\n", strings.Repeat(" \n", 5000)} {
		if _, err := v.Write(ctx, "web", p, strings.NewReader(body), w.Hash); !errors.Is(err, ErrProtected) {
			t.Fatalf("empty write: %v", err)
		}
	}
	for _, q := range []string{p, "Skills/session-recap", "Skills"} {
		if _, err := v.Delete(ctx, "web", q, w.Hash); !errors.Is(err, ErrProtected) {
			t.Fatalf("delete %s: %v", q, err)
		}
		if _, err := v.Move(ctx, "web", q, "Elsewhere", w.Hash); !errors.Is(err, ErrProtected) {
			t.Fatalf("move %s: %v", q, err)
		}
	}
	// It is edited freely, and its other files are ordinary.
	w = write(t, v, p, "# Mine\n", w.Hash)
	if readAll(t, v, p) != "# Mine\n" {
		t.Fatal("edit lost")
	}
	if _, err := v.Delete(ctx, "web", "Skills/session-recap/extra.md", HashBytes([]byte("x"))); err != nil {
		t.Fatal(err)
	}
	// An upload batch that would empty it writes nothing.
	s1, _ := v.Stage("a.md", func(w io.Writer) error { _, err := io.WriteString(w, "a"); return err })
	s2, _ := v.Stage(p, func(io.Writer) error { return nil })
	_, err = v.Commit(ctx, "web", []Put{{Staged: s1}, {Staged: s2, BaseHash: w.Hash}})
	var be *BatchError
	if !errors.As(err, &be) || !errors.Is(be.Errs[1], ErrProtected) {
		t.Fatalf("batch: %v", err)
	}
	if _, err := v.Stat("a.md"); !errors.Is(err, ErrNotFound) {
		t.Fatal("half a batch was written")
	}
}

func TestSameHash(t *testing.T) {
	h := HashBytes([]byte("a"))
	for base, want := range map[string]bool{h: true, ShortHash(h): true, h[:40]: true, h[:15]: false, "": false, h + "0": false, HashBytes([]byte("b")): false} {
		if SameHash(base, h) != want {
			t.Errorf("SameHash(%q) is %v", base, !want)
		}
	}
	if SameHash(ShortHash(h), "") {
		t.Error("a base matched no hash")
	}
}
