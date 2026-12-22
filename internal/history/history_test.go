package history

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"myacademia/internal/store"
	"myacademia/internal/vault"
)

var ctx = context.Background()

func jjPath(t *testing.T) string {
	t.Helper()
	p, err := LookJJ()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type fixture struct {
	repo *Repo
	hist *History
	v    *vault.Vault
	dir  string
}

func newFixture(t *testing.T, vaultDir string) *fixture {
	t.Helper()
	data, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { data.Close() })
	if vaultDir == "" {
		vaultDir = data.Vault
	}
	const max = 4 << 20
	repo, err := Open(ctx, jjPath(t), vaultDir, max)
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(vault.Options{Dir: vaultDir, MaxFileSize: max})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	h := New(repo, data.DB, v, slog.New(slog.NewTextHandler(io.Discard, nil)))
	v.Observe(h.Record)
	return &fixture{repo: repo, hist: h, v: v, dir: vaultDir}
}

func (f *fixture) write(t *testing.T, actor, p, content, base string) string {
	t.Helper()
	w, err := f.v.Write(ctx, actor, p, strings.NewReader(content), base)
	if err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	return w.Hash
}

func (f *fixture) commit(t *testing.T, title string) string {
	t.Helper()
	id, err := f.hist.Commit(ctx, title)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// restart opens the vault's repository again, as after a crash.
func (f *fixture) restart(t *testing.T) {
	t.Helper()
	if _, err := Open(ctx, jjPath(t), f.dir, f.repo.max); err != nil {
		t.Fatal(err)
	}
}

// wantFiles checks the files at the vault's root, on disk and in the latest
// commit.
func (f *fixture) wantFiles(t *testing.T, want map[string]string) {
	t.Helper()
	tip, err := f.repo.tip(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for p, content := range want {
		if b, err := os.ReadFile(filepath.Join(f.dir, p)); err != nil || string(b) != content {
			t.Errorf("%s on disk is %q, %v, want %q", p, b, err, content)
		}
		var b bytes.Buffer
		if err := f.repo.Show(ctx, tip, p, &b); err != nil || b.String() != content {
			t.Errorf("%s in the history is %q, %v, want %q", p, b.String(), err, content)
		}
	}
}

// opCount counts the operations in a repository's operation log.
func opCount(t *testing.T, r *Repo) int {
	t.Helper()
	out, err := r.read(ctx, nil, "op", "log", "--no-graph", "-T", `"x\n"`)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(out), "x\n")
}

// jj searches parent directories for a repository. A vault without .jj
// inside another repository (this project is one) must never reach it.
func TestNeverActsOnAParentRepository(t *testing.T) {
	parentDir := filepath.Join(t.TempDir(), "project")
	os.Mkdir(parentDir, 0o700)
	parent, err := Open(ctx, jjPath(t), parentDir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(parentDir, "code.go"), []byte("package x"), 0o644)
	before := opCount(t, parent)

	vaultDir := filepath.Join(parentDir, "data", "vault")
	os.MkdirAll(vaultDir, 0o700)
	os.WriteFile(filepath.Join(vaultDir, "note.md"), []byte("hi"), 0o644)

	// A Repo whose vault has no .jj refuses to run anything.
	r := &Repo{dir: vaultDir, jj: parent.jj, args: parent.args, env: parent.env}
	if _, err := r.read(ctx, nil, "log", "-r", "@"); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("read without .jj: %v", err)
	}
	r.mu.Lock()
	_, err = r.mutate(ctx, "commit", "-m", "should never happen")
	r.mu.Unlock()
	if !errors.Is(err, ErrNoRepo) {
		t.Fatalf("mutate without .jj: %v", err)
	}
	if _, _, err := r.commit(ctx, func(_, _ []string) string { return "x" }); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("commit without .jj: %v", err)
	}
	// .jj as a file or symlink does not count either.
	os.WriteFile(filepath.Join(vaultDir, ".jj"), []byte("not a repo"), 0o600)
	if _, err := r.read(ctx, nil, "log"); !errors.Is(err, ErrNoRepo) {
		t.Fatalf(".jj file: %v", err)
	}
	os.Remove(filepath.Join(vaultDir, ".jj"))
	os.Symlink(filepath.Join(parentDir, ".jj"), filepath.Join(vaultDir, ".jj"))
	if _, err := r.read(ctx, nil, "log"); !errors.Is(err, ErrNoRepo) {
		t.Fatalf(".jj symlink: %v", err)
	}
	os.Remove(filepath.Join(vaultDir, ".jj"))

	// Opening creates the vault's own repository, and commits land there.
	f := newFixture(t, vaultDir)
	if id := f.commit(t, ""); id == "" {
		t.Fatal("nothing committed")
	}
	if got := opCount(t, parent); got != before {
		t.Fatalf("the parent repository's operation log changed: %d -> %d operations", before, got)
	}
	out, _ := parent.read(ctx, nil, "file", "list", "-r", "@")
	if strings.Contains(string(out), "note.md") {
		t.Fatal("the parent repository saw the vault's files")
	}
	if _, err := os.Stat(filepath.Join(vaultDir, ".git")); err == nil {
		t.Fatal("the vault repository is colocated")
	}
}

func TestCommitMessagesAndEmptyCommits(t *testing.T) {
	f := newFixture(t, "")
	h := f.write(t, "web", "Fall 2026/a.md", "one", "")
	f.write(t, "key:claude", "Fall 2026/b.md", "bee", "")
	f.write(t, "web", "Fall 2026/a.md", "two", h)
	os.WriteFile(filepath.Join(f.dir, "outside.md"), []byte("edited on disk"), 0o644)

	id := f.commit(t, "")
	if id == "" {
		t.Fatal("nothing committed")
	}
	vs, err := f.repo.Versions(ctx, "Fall 2026/a.md", 10)
	if err != nil || len(vs) != 1 || vs[0].ID != id || time.Since(vs[0].Time).Abs() > time.Hour || vs[0].Time.Location() != time.UTC {
		t.Fatalf("versions: %+v %v", vs, err)
	}
	want := "Sync: web, key:claude, outside the app\n\n" +
		"web: created Fall 2026/a.md\n" +
		"key:claude: created Fall 2026/b.md\n" +
		"web: edited Fall 2026/a.md\n" +
		"outside the app: changed outside.md"
	if vs[0].Message != want {
		t.Fatalf("message:\n%s\nwant:\n%s", vs[0].Message, want)
	}

	// Nothing changed: no commit.
	if id := f.commit(t, ""); id != "" {
		t.Fatalf("empty commit %s", id)
	}
	// Changed and changed back: no commit, and the journal is cleared.
	h2 := f.write(t, "web", "Fall 2026/b.md", "bee 2", HashOf("bee"))
	f.write(t, "web", "Fall 2026/b.md", "bee", h2)
	if id := f.commit(t, ""); id != "" {
		t.Fatalf("commit of a net-zero change %s", id)
	}
	var n int
	f.hist.db.QueryRow(`SELECT count(*) FROM vault_changes`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d journal rows left", n)
	}

	// A checkpoint uses the user's message as its first line.
	f.write(t, "web", "c.md", "see", "")
	id = f.commit(t, "Before the midterm")
	vs, _ = f.repo.Versions(ctx, "c.md", 10)
	if len(vs) != 1 || vs[0].ID != id || vs[0].Message != "Before the midterm\n\nweb: created c.md" {
		t.Fatalf("checkpoint: %+v", vs)
	}
}

// Changes made in an open session name it.
func TestCommitMessageNamesSession(t *testing.T) {
	f := newFixture(t, "")
	f.hist.NameSessions(func(_ context.Context, actor string) string {
		if actor == "key:claude" {
			return "Graph theory"
		}
		return ""
	})
	f.write(t, "key:claude", "a.md", "one", "")
	f.write(t, "web", "b.md", "bee", "")
	id := f.commit(t, "")
	vs, _ := f.repo.Versions(ctx, "a.md", 10)
	want := "Sync: key:claude (session Graph theory), web\n\n" +
		"key:claude (session Graph theory): created a.md\n" +
		"web: created b.md"
	if len(vs) != 1 || vs[0].ID != id || vs[0].Message != want {
		t.Fatalf("message: %+v", vs)
	}
}

// jj runs with a fixed author and none of the machine's identity or config.
func TestFixedIdentity(t *testing.T) {
	t.Setenv("JJ_USER", "Machine User")
	t.Setenv("JJ_EMAIL", "machine@example.com")
	f := newFixture(t, "")
	f.write(t, "web", "a.md", "a", "")
	id := f.commit(t, "")
	out, err := f.repo.read(ctx, nil, "log", "--no-graph", "-r", "commit_id("+id+")",
		"-T", `author.name() ++ "|" ++ author.email() ++ "|" ++ committer.email()`)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "MyAcademia|academia@localhost|academia@localhost" {
		t.Fatalf("identity: %s", out)
	}
	out, _ = f.repo.read(ctx, nil, "op", "log", "--no-graph", "-n", "1", "-T", `json(self) ++ "\n"`)
	host, _ := os.Hostname()
	user := os.Getenv("USER")
	if bytes.Contains(out, []byte(`"hostname":"`+host+`"`)) || (user != "" && bytes.Contains(out, []byte(`"username":"`+user+`"`))) {
		t.Fatalf("operation log carries the machine's identity: %s", out)
	}
	if !bytes.Contains(out, []byte(`"hostname":"myacademia"`)) {
		t.Fatalf("operation log: %s", out)
	}
}

// File names with spaces, quotes, parentheses, globs, unicode and leading
// dashes reach jj as literal paths.
func TestOddFileNames(t *testing.T) {
	f := newFixture(t, "")
	names := []string{
		`-rf (1) "quoted" ü.md`,
		`--help.md`,
		`a*[b]?.md`,
		`back\slash.md`,
		`it's ~x | y & z.md`,
		"Fall 2026/CS451/Q&A.md",
	}
	for _, n := range names {
		full := filepath.Join(f.dir, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte("v1 "+n+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Decoys a glob or prefix match would also pick up.
	os.WriteFile(filepath.Join(f.dir, "aX[b]Y.md"), []byte("decoy"), 0o644)
	os.WriteFile(filepath.Join(f.dir, "-rf (1) \"quoted\" ü.md.bak"), []byte("decoy"), 0o644)
	v1 := f.commit(t, "")
	for _, n := range names {
		os.WriteFile(filepath.Join(f.dir, filepath.FromSlash(n)), []byte("v1 "+n+"\nv2\n"), 0o644)
	}
	v2 := f.commit(t, "")

	for _, n := range names {
		vs, err := f.repo.Versions(ctx, n, 10)
		if err != nil || len(vs) != 2 || vs[0].ID != v2 || vs[1].ID != v1 {
			t.Errorf("%q versions: %+v %v", n, vs, err)
			continue
		}
		var buf bytes.Buffer
		if err := f.repo.Show(ctx, v1, n, &buf); err != nil || buf.String() != "v1 "+n+"\n" {
			t.Errorf("%q show: %q %v", n, buf.String(), err)
		}
		d, err := f.repo.Diff(ctx, v1, v2, n)
		if err != nil || !strings.Contains(d, "\n+v2\n") || strings.Count(d, "diff --git") != 1 {
			t.Errorf("%q diff: %q %v", n, d, err)
		}
	}
}

func TestShowAndDiffErrors(t *testing.T) {
	f := newFixture(t, "")
	f.write(t, "web", "a.md", "one\n", "")
	v1 := f.commit(t, "")
	f.write(t, "web", "a.md", "two\n", HashOf("one\n"))

	var buf bytes.Buffer
	for _, c := range []struct{ id, path string }{
		{v1, "missing.md"},
		{strings.Repeat("0", 40), "a.md"}, // the root commit: no files
		{strings.Repeat("e", 40), "a.md"}, // no such commit
	} {
		if err := f.repo.Show(ctx, c.id, c.path, &buf); !errors.Is(err, ErrNotFound) {
			t.Errorf("show %s %s: %v", c.id, c.path, err)
		}
	}
	for _, bad := range []string{"@", "main", "abc", "all()", "-r", v1 + " | root()", strings.ToUpper(v1)} {
		if err := f.repo.Show(ctx, bad, "a.md", &buf); !errors.Is(err, ErrBadVersion) {
			t.Errorf("show %q: %v", bad, err)
		}
		if _, err := f.repo.Diff(ctx, bad, "", "a.md"); !errors.Is(err, ErrBadVersion) {
			t.Errorf("diff %q: %v", bad, err)
		}
	}
	missing := strings.Repeat("e", 40)
	for _, c := range [][2]string{{missing, ""}, {missing, v1}, {v1, missing}} {
		if _, err := f.repo.Diff(ctx, c[0], c[1], "a.md"); !errors.Is(err, ErrNotFound) {
			t.Errorf("diff %.12s..%.12s: %v", c[0], c[1], err)
		}
	}
	// A cancelled request is not a missing version.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.repo.HasFile(cancelled, v1, "a.md"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	// Against the file as it is now (uncommitted).
	d, err := f.repo.Diff(ctx, v1, "", "a.md")
	if err != nil || !strings.Contains(d, "-one\n+two\n") {
		t.Fatalf("diff to now: %q %v", d, err)
	}
}

// Restore writes the old content back through the vault, as a new change.
func TestRestoreThroughTheVault(t *testing.T) {
	f := newFixture(t, "")
	h1 := f.write(t, "web", "a.md", "first", "")
	v1 := f.commit(t, "")
	h2 := f.write(t, "web", "a.md", "second", h1)
	f.commit(t, "")

	w, err := f.v.WriteFunc(ctx, "web", "a.md", h2, vault.OpRestore, v1[:12], func(w io.Writer) error {
		return f.repo.Show(ctx, v1, "a.md", w)
	})
	if err != nil || w.Hash != h1 {
		t.Fatalf("restore: %+v %v", w, err)
	}
	id := f.commit(t, "")
	vs, _ := f.repo.Versions(ctx, "a.md", 10)
	if len(vs) != 3 || vs[0].ID != id || !strings.Contains(vs[0].Message, "web: restored a.md to version "+v1[:12]) {
		t.Fatalf("versions after restore: %+v", vs)
	}
}

// Files bigger than jj's default 1 MiB limit are versioned, and the
// server's temporary files never are.
// A server killed between commits keeps what was saved since the last one.
func TestRestartKeepsUncommittedFiles(t *testing.T) {
	f := newFixture(t, "")
	base := f.write(t, "web", "a.md", "one", "")
	f.write(t, "web", "gone.md", "x", "")
	f.commit(t, "")
	f.write(t, "web", "a.md", "edited", base)
	f.write(t, "web", "new.md", "new", "")
	os.Remove(filepath.Join(f.dir, "gone.md"))

	f.restart(t)
	f.commit(t, "")
	f.wantFiles(t, map[string]string{"a.md": "edited", "new.md": "new"})
	if _, err := os.Stat(filepath.Join(f.dir, "gone.md")); !os.IsNotExist(err) {
		t.Fatalf("a deleted file is back: %v", err)
	}
}

// jj killed after it records a snapshot, but before its working copy does,
// calls the working copy stale.
func TestCutOffSnapshotKeepsFiles(t *testing.T) {
	for _, next := range []string{"commit", "restart"} {
		t.Run(next, func(t *testing.T) {
			f := newFixture(t, "")
			base := f.write(t, "web", "a.md", "one", "")
			first := f.commit(t, "")

			state := filepath.Join(f.dir, ".jj", "working_copy")
			before := t.TempDir()
			if err := os.CopyFS(before, os.DirFS(state)); err != nil {
				t.Fatal(err)
			}
			f.write(t, "web", "b.md", "two", "")
			if _, err := f.repo.snapshot(ctx); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(state); err != nil {
				t.Fatal(err)
			}
			if err := os.CopyFS(state, os.DirFS(before)); err != nil {
				t.Fatal(err)
			}
			if _, at, err := f.repo.trySnapshot(ctx); err == nil || at == "" {
				t.Fatalf("not stale: %q, %v", at, err)
			}

			f.write(t, "web", "a.md", "edited", base)
			f.write(t, "web", "c.md", "three", "")
			if next == "restart" {
				f.restart(t)
			}
			last := f.commit(t, "")
			f.wantFiles(t, map[string]string{"a.md": "edited", "b.md": "two", "c.md": "three"})
			vs, err := f.repo.Versions(ctx, "a.md", 10)
			if err != nil || len(vs) != 2 || vs[0].ID != last || vs[1].ID != first {
				t.Fatalf("versions %+v, %v", vs, err)
			}
		})
	}
}

// Stale for any other reason, the vault is left alone and the error shows.
func TestStaleWorkingCopyIsNotOverwritten(t *testing.T) {
	f := newFixture(t, "")
	f.write(t, "web", "a.md", "one", "")
	f.commit(t, "")
	if _, err := f.repo.read(ctx, nil, "new", "root()"); err != nil {
		t.Fatal(err)
	}
	f.write(t, "web", "b.md", "two", "")
	if _, err := f.hist.Commit(ctx, ""); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("commit: %v", err)
	}
	for _, p := range []string{"a.md", "b.md"} {
		if _, err := os.Stat(filepath.Join(f.dir, p)); err != nil {
			t.Errorf("%s left the disk: %v", p, err)
		}
	}
}

func TestLargeFilesTrackedTempsIgnored(t *testing.T) {
	f := newFixture(t, "")
	big := strings.Repeat("x", 3<<20)
	f.write(t, "web", "slides.pdf", big, "")
	os.WriteFile(filepath.Join(f.dir, ".academia-tmp-0123"), []byte("partial"), 0o644)
	os.MkdirAll(filepath.Join(f.dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(f.dir, "sub", ".academia-tmp-4567"), []byte("partial"), 0o644)
	id := f.commit(t, "")
	out, err := f.repo.read(ctx, nil, "file", "list", "-r", "commit_id("+id+")")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "slides.pdf\n" {
		t.Fatalf("committed files: %q", out)
	}
}

func TestFileset(t *testing.T) {
	cases := map[string]string{
		"a.md":           `root-file:"a.md"`,
		`-x "q" \ ü.md`:  `root-file:"-x \"q\" \\ ü.md"`,
		"tab\there\n.md": `root-file:"tab\x09here\x0a.md"`,
	}
	for in, want := range cases {
		if got := fileset(in); got != want {
			t.Errorf("fileset(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestLookJJWithoutPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := LookJJ()
	if err == nil || !strings.Contains(err.Error(), "jj is not on PATH") {
		t.Fatalf("err = %v", err)
	}
}

// HashOf is the vault's hash of a string, for tests.
func HashOf(s string) string { return vault.HashBytes([]byte(s)) }
