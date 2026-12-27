package history

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// restore runs Restore on dir and checks that it leaves nothing in temp.
func restore(t *testing.T, ctx context.Context, dir string, o MirrorOptions) (bool, error) {
	t.Helper()
	temp := t.TempDir()
	if o.Limit == 0 {
		o.Limit = 4 << 20
	}
	ok, err := Restore(ctx, jjPath(t), dir, temp, o)
	if left := names(t, temp); len(left) > 0 {
		t.Errorf("left in temp: %q", left)
	}
	return ok, err
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// contents maps every file under dir to its text, jj's own left out.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.Name() == ".jj" {
			return filepath.SkipDir
		}
		if !e.IsDir() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			out[rel] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRestore(t *testing.T) {
	remote := bare(t)
	f := newFixture(t, "")
	hash := f.write(t, "web", "Fall 2026/CS451/Q&A.md", "one", "")
	f.commit(t, "")
	f.write(t, "web", "Fall 2026/CS451/Q&A.md", "two", hash)
	f.write(t, "web", "Skills/é — ü.md", "name", "")
	// Over jj's own 1 MiB limit for new files.
	f.write(t, "web", "deck.pdf", strings.Repeat("slide ", 400_000), "")
	if _, err := f.v.Delete(ctx, "web", "gone.md", f.write(t, "web", "gone.md", "trashed", "")); err != nil {
		t.Fatal(err)
	}
	tip := f.commit(t, "")
	newMirror(t, f, MirrorOptions{URL: remote}).push(ctx)
	if remoteMain(t, remote) != tip {
		t.Fatal("not pushed")
	}

	dir := t.TempDir()
	if ok, err := restore(t, ctx, dir, MirrorOptions{URL: remote}); err != nil || !ok {
		t.Fatalf("restored %v, %v", ok, err)
	}
	want, got := contents(t, f.dir), contents(t, dir)
	if len(got) != len(want) || len(got) != 4 || got[".trash/gone.md"] != "trashed" {
		t.Fatalf("%d files restored of %d", len(got), len(want))
	}
	for p, text := range want {
		if got[p] != text {
			t.Errorf("%s differs", p)
		}
	}

	// The history came too, and nothing is left to commit.
	r := newFixture(t, dir)
	if vs, err := r.repo.Versions(ctx, "Fall 2026/CS451/Q&A.md", 10); err != nil || len(vs) != 2 {
		t.Fatalf("%d versions, %v", len(vs), err)
	}
	if id := r.commit(t, ""); id != "" {
		t.Fatalf("committed %s with nothing changed", id)
	}
	m := newMirror(t, r, MirrorOptions{URL: remote})
	m.push(ctx)
	if s := m.State(); s.Problem != "" || s.Commit != tip {
		t.Fatalf("up to date: %+v", s)
	}
	// The next change goes on top of the old history.
	r.write(t, "web", "new.md", "after", "")
	next := r.commit(t, "")
	m.push(ctx)
	if s := m.State(); s.Problem != "" || remoteMain(t, remote) != next {
		t.Fatalf("next push: %+v", s)
	}
}

// A repository without main has no vault in it, so the vault starts blank.
func TestRestoreFromARepositoryWithoutMain(t *testing.T) {
	remote := bare(t)
	dir := t.TempDir()
	if ok, err := restore(t, ctx, dir, MirrorOptions{URL: remote}); err != nil || ok {
		t.Fatalf("empty repository: %v, %v", ok, err)
	}

	f := newFixture(t, "")
	f.write(t, "web", "a.md", "one", "")
	id := f.commit(t, "")
	m := newMirror(t, f, MirrorOptions{URL: remote})
	m.setup(ctx)
	if out, err := m.command(ctx, "push", "-q", remote, id+":refs/heads/other").CombinedOutput(); err != nil {
		t.Fatalf("git push: %v %s", err, out)
	}
	if ok, err := restore(t, ctx, dir, MirrorOptions{URL: remote}); err != nil || ok {
		t.Fatalf("another branch: %v, %v", ok, err)
	}
	if left := names(t, dir); len(left) > 0 {
		t.Fatalf("vault holds %q", left)
	}
}

// A vault that holds anything is left alone, and the repository not asked.
func TestRestoreLeavesAVaultAlone(t *testing.T) {
	for _, name := range []string{"a.md", ".jj", ".trash", ".hidden"} {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if ok, err := restore(t, ctx, dir, MirrorOptions{URL: "/nowhere.git"}); err != nil || ok {
			t.Fatalf("%s: %v, %v", name, ok, err)
		}
		if got := names(t, dir); len(got) != 1 || got[0] != name {
			t.Fatalf("%s: vault holds %q", name, got)
		}
	}
}

// slowGit puts a git on PATH that fetches late enough for a test to act
// meanwhile. The file it returns appears when the fetch begins.
func slowGit(t *testing.T) (begun string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	begun = filepath.Join(dir, "begun")
	script := "#!/bin/sh\ncase \"$*\" in *fetch*) : > '" + begun + "'; sleep 1;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return begun
}

func waitFor(t *testing.T, file string) {
	t.Helper()
	for range 500 {
		if _, err := os.Stat(file); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the fetch did not begin")
}

// A restore that fails or is cut off changes nothing, and the next one works.
func TestRestoreFailsWhole(t *testing.T) {
	remote := bare(t)
	f := newFixture(t, "")
	f.write(t, "web", "a.md", "one", "")
	f.commit(t, "")
	newMirror(t, f, MirrorOptions{URL: remote}).push(ctx)
	dir := t.TempDir()
	untouched := func(what string) {
		t.Helper()
		if left := names(t, dir); len(left) > 0 {
			t.Fatalf("%s: vault holds %q", what, left)
		}
	}

	if ok, err := restore(t, ctx, dir, MirrorOptions{URL: remote + "x"}); ok || err == nil || !strings.Contains(err.Error(), "jj git fetch failed") {
		t.Fatalf("no repository: %v, %v", ok, err)
	}
	untouched("no repository")

	begun := slowGit(t)
	stopped, stop := context.WithCancel(ctx)
	go func() { waitFor(t, begun); stop() }()
	if ok, err := restore(t, stopped, dir, MirrorOptions{URL: remote}); ok || err == nil {
		t.Fatalf("stopped: %v, %v", ok, err)
	}
	untouched("stopped")

	// The vault must be a real directory on temp's disk.
	link := filepath.Join(t.TempDir(), "vault")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if ok, err := restore(t, ctx, link, MirrorOptions{URL: remote}); ok || err == nil || !strings.Contains(err.Error(), "could not move") {
		t.Fatalf("symlink: %v, %v", ok, err)
	}
	untouched("symlink")

	if ok, err := restore(t, ctx, dir, MirrorOptions{URL: remote}); err != nil || !ok {
		t.Fatalf("again: %v, %v", ok, err)
	}
	if got := contents(t, dir); got["a.md"] != "one" {
		t.Fatalf("restored %v", got)
	}
}

// A file put in the vault during the restore is not replaced.
func TestRestoreKeepsAFileThatAppears(t *testing.T) {
	remote := bare(t)
	f := newFixture(t, "")
	f.write(t, "web", "a.md", "one", "")
	f.commit(t, "")
	newMirror(t, f, MirrorOptions{URL: remote}).push(ctx)

	dir := t.TempDir()
	begun := slowGit(t)
	go func() {
		waitFor(t, begun)
		os.WriteFile(filepath.Join(dir, "mine.md"), []byte("mine"), 0o600)
	}()
	ok, err := restore(t, ctx, dir, MirrorOptions{URL: remote})
	if ok || err == nil {
		t.Fatalf("restored %v, %v", ok, err)
	}
	if got := contents(t, dir); len(got) != 1 || got["mine.md"] != "mine" {
		t.Fatalf("vault holds %v", got)
	}
}
