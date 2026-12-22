package history

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bare makes an empty bare git repository.
func bare(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	return dir
}

// remoteMain returns the commit on main in a bare repository, or "".
func remoteMain(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "--git-dir="+dir, "rev-parse", "--verify", "-q", "refs/heads/main").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func newMirror(t *testing.T, f *fixture, o MirrorOptions) *Mirror {
	t.Helper()
	if o.Limit == 0 {
		o.Limit = 4 << 20
	}
	m, err := NewMirror(f.repo, o)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMirrorPushes(t *testing.T) {
	f := newFixture(t, "")
	remote := bare(t)
	m := newMirror(t, f, MirrorOptions{URL: remote})

	m.push(ctx) // nothing committed yet
	if s := m.State(); s.Commit != "" || s.Problem != "" || remoteMain(t, remote) != "" {
		t.Fatalf("pushed an empty history: %+v", s)
	}

	f.write(t, "web", "a.md", "one", "")
	first := f.commit(t, "")
	m.push(ctx)
	s := m.State()
	if s.Commit != first || s.Problem != "" || s.PushedAt.IsZero() || s.URL != remote || remoteMain(t, remote) != first {
		t.Fatalf("first push: %+v, remote at %q", s, remoteMain(t, remote))
	}

	// A push with nothing new does nothing.
	before := s.PushedAt
	m.push(ctx)
	if m.State().PushedAt != before {
		t.Fatal("pushed again with nothing new")
	}

	f.write(t, "web", "b.md", "two", "")
	second := f.commit(t, "")
	m.push(ctx)
	if m.State().Commit != second || remoteMain(t, remote) != second {
		t.Fatalf("second push: %+v", m.State())
	}

	// A restart forgets what was pushed and finds the remote up to date.
	m = newMirror(t, f, MirrorOptions{URL: remote})
	m.push(ctx)
	if s := m.State(); s.Commit != second || s.Problem != "" {
		t.Fatalf("after a restart: %+v", s)
	}
}

func TestMirrorRunsAfterCommits(t *testing.T) {
	f := newFixture(t, "")
	remote := bare(t)
	m := newMirror(t, f, MirrorOptions{URL: remote})
	f.hist.Push(m)
	if f.hist.Mirror() != m {
		t.Fatal("Mirror")
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { m.Run(runCtx); close(done) }()
	defer func() { stop(); <-done }()

	base := ""
	for i := range 3 {
		base = f.write(t, "web", "a.md", strings.Repeat("x", i+1), base)
		id := f.commit(t, "")
		deadline := time.Now().Add(20 * time.Second)
		for remoteMain(t, remote) != id {
			if time.Now().After(deadline) {
				t.Fatalf("commit %d was not pushed: %+v", i, m.State())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// Kicks never block, even with no one running.
	for range 10 {
		m.Kick()
	}
}

func TestMirrorRefusesPublicRepositories(t *testing.T) {
	f := newFixture(t, "")
	remote := bare(t)
	f.write(t, "web", "a.md", "secret notes", "")
	f.commit(t, "")

	public := true
	var checkErr error
	m := newMirror(t, f, MirrorOptions{URL: remote, Public: func(context.Context) (bool, error) { return public, checkErr }})
	m.push(ctx)
	if p := m.State().Problem; !strings.Contains(p, "the repository is public") || remoteMain(t, remote) != "" {
		t.Fatalf("public: %q", p)
	}
	public, checkErr = false, errors.New("GitHub answered 403 Forbidden")
	m.push(ctx)
	if p := m.State().Problem; p != "could not check that the repository is private: GitHub answered 403 Forbidden" || remoteMain(t, remote) != "" {
		t.Fatalf("check failed: %q", p)
	}
	checkErr = nil
	m.push(ctx)
	if s := m.State(); s.Problem != "" || remoteMain(t, remote) == "" {
		t.Fatalf("private: %+v", s)
	}
}

func TestMirrorRefusesOversizedHistory(t *testing.T) {
	f := newFixture(t, "")
	remote := bare(t)
	f.write(t, "web", "notes.md", "small", "")
	f.write(t, "web", "Slides/deck.pdf", strings.Repeat("p", 2<<20), "")
	f.commit(t, "")
	// The limit was lowered after the deck went in.
	m := newMirror(t, f, MirrorOptions{URL: remote, Limit: 1 << 20})
	m.push(ctx)
	want := "Slides/deck.pdf in the history is over the 1 MiB limit. Remove it from the history to push again."
	if p := m.State().Problem; p != want || remoteMain(t, remote) != "" {
		t.Fatalf("problem %q", p)
	}
	// A file of exactly the limit is fine.
	f2 := newFixture(t, "")
	f2.write(t, "web", "deck.pdf", strings.Repeat("p", 1<<20), "")
	f2.commit(t, "")
	m2 := newMirror(t, f2, MirrorOptions{URL: bare(t), Limit: 1 << 20})
	m2.push(ctx)
	if s := m2.State(); s.Problem != "" || s.Commit == "" {
		t.Fatalf("a file at the limit: %+v", s)
	}
}

func TestMirrorNeverForces(t *testing.T) {
	remote := bare(t)
	other := newFixture(t, "")
	other.write(t, "web", "theirs.md", "someone else's", "")
	theirs := other.commit(t, "")
	newMirror(t, other, MirrorOptions{URL: remote}).push(ctx)

	f := newFixture(t, "")
	f.write(t, "web", "mine.md", "mine", "")
	f.commit(t, "")
	m := newMirror(t, f, MirrorOptions{URL: remote})
	m.push(ctx)
	if p := m.State().Problem; !strings.Contains(p, "pushing would overwrite them") {
		t.Fatalf("problem %q", p)
	}
	if remoteMain(t, remote) != theirs {
		t.Fatal("the remote's main was overwritten")
	}
	// The fetch brought their commit in, but it is not the vault's history.
	if err := f.repo.HasFile(ctx, theirs, "theirs.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("their commit is readable: %v", err)
	}

	// A commit added on top of the vault's own pushed history is kept too.
	f2 := newFixture(t, "")
	f2.write(t, "web", "a.md", "one", "")
	f2.commit(t, "")
	remote2 := bare(t)
	m2 := newMirror(t, f2, MirrorOptions{URL: remote2})
	m2.push(ctx)
	ahead := gitCommit(t, remote2, remoteMain(t, remote2))
	f2.write(t, "web", "b.md", "two", "")
	f2.commit(t, "")
	m2.push(ctx)
	if p := m2.State().Problem; !strings.Contains(p, "pushing would overwrite them") || remoteMain(t, remote2) != ahead {
		t.Fatalf("ahead: %q", p)
	}
}

// gitCommit adds an empty commit on parent to main in a bare repository.
func gitCommit(t *testing.T, dir, parent string) string {
	t.Helper()
	out, err := exec.Command("git", "--git-dir="+dir, "-c", "user.name=x", "-c", "user.email=x@y",
		"commit-tree", parent+"^{tree}", "-p", parent, "-m", "theirs").Output()
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(out))
	if err := exec.Command("git", "--git-dir="+dir, "update-ref", "refs/heads/main", id).Run(); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMirrorRecoversFromACutOffPush(t *testing.T) {
	f := newFixture(t, "")
	remote := bare(t)
	m := newMirror(t, f, MirrorOptions{URL: remote})
	f.write(t, "web", "a.md", "one", "")
	f.commit(t, "")
	m.push(ctx)

	// git updated the remote, but jj was stopped before it noted that.
	f.write(t, "web", "b.md", "two", "")
	second := f.commit(t, "")
	if out, err := m.command(ctx, "push", "-q", remote, second+":refs/heads/main").CombinedOutput(); err != nil {
		t.Fatalf("git push: %v %s", err, out)
	}
	f.write(t, "web", "c.md", "three", "")
	third := f.commit(t, "")
	m.push(ctx)
	if s := m.State(); s.Problem != "" || remoteMain(t, remote) != third {
		t.Fatalf("after a cut-off push: %+v", s)
	}

	// main deleted in the repository, to start it over.
	if err := exec.Command("git", "--git-dir="+remote, "update-ref", "-d", "refs/heads/main").Run(); err != nil {
		t.Fatal(err)
	}
	f.write(t, "web", "d.md", "four", "")
	fourth := f.commit(t, "")
	m.push(ctx)
	if s := m.State(); s.Problem != "" || remoteMain(t, remote) != fourth {
		t.Fatalf("after main was deleted: %+v", s)
	}
}

// Whatever happens to main in the repository, no file leaves the vault.
func TestMirrorNeverTouchesTheVault(t *testing.T) {
	for _, how := range []string{"deleted", "moved back", "replaced"} {
		for _, next := range []string{"commit", "restart"} {
			t.Run(how+" then "+next, func(t *testing.T) {
				f := newFixture(t, "")
				remote := bare(t)
				m := newMirror(t, f, MirrorOptions{URL: remote})
				f.write(t, "web", "a.md", "one", "")
				first := f.commit(t, "")
				m.push(ctx)
				f.write(t, "web", "b.md", "two", "")
				f.commit(t, "")
				m.push(ctx)

				args := []string{"--git-dir=" + remote, "update-ref", "refs/heads/main", first}
				if how != "moved back" {
					args = []string{"--git-dir=" + remote, "update-ref", "-d", "refs/heads/main"}
				}
				if err := exec.Command("git", args...).Run(); err != nil {
					t.Fatal(err)
				}
				if how == "replaced" {
					other := newFixture(t, "")
					other.write(t, "web", "theirs.md", "someone else's", "")
					other.commit(t, "")
					newMirror(t, other, MirrorOptions{URL: remote}).push(ctx)
				}

				f.write(t, "web", "c.md", "three", "")
				third := f.commit(t, "")
				m.push(ctx)
				f.write(t, "web", "d.md", "four", "")
				if next == "restart" {
					f.restart(t)
				}
				last := f.commit(t, "")
				f.wantFiles(t, map[string]string{"a.md": "one", "b.md": "two", "c.md": "three", "d.md": "four"})
				for id, p := range map[string]string{first: "a.md", third: "c.md", last: "d.md"} {
					if err := f.repo.HasFile(ctx, id, p); err != nil {
						t.Errorf("%s left the history: %v", p, err)
					}
				}
			})
		}
	}
}

// A repository whose main jj did not push, such as one an earlier version
// pushed with git, is taken over once its main is in the vault's history.
func TestMirrorTakesOverAnExistingMain(t *testing.T) {
	f := newFixture(t, "")
	remote := bare(t)
	m := newMirror(t, f, MirrorOptions{URL: remote})
	f.write(t, "web", "a.md", "one", "")
	first := f.commit(t, "")
	m.setup(ctx)
	if out, err := m.command(ctx, "push", "-q", remote, first+":refs/heads/main").CombinedOutput(); err != nil {
		t.Fatalf("git push: %v %s", err, out)
	}

	m.push(ctx) // up to date, so nothing to push
	if s := m.State(); s.Problem != "" || s.Commit != first {
		t.Fatalf("up to date: %+v", s)
	}
	f.write(t, "web", "b.md", "two", "")
	second := f.commit(t, "")
	m.push(ctx)
	if s := m.State(); s.Problem != "" || remoteMain(t, remote) != second {
		t.Fatalf("next push: %+v", s)
	}
}

func TestMirrorFollowsANewURL(t *testing.T) {
	f := newFixture(t, "")
	old, fresh := bare(t), bare(t)
	f.write(t, "web", "a.md", "one", "")
	f.commit(t, "")
	newMirror(t, f, MirrorOptions{URL: old}).push(ctx)

	f.write(t, "web", "b.md", "two", "")
	tip := f.commit(t, "")
	m := newMirror(t, f, MirrorOptions{URL: fresh})
	m.push(ctx)
	if s := m.State(); s.Problem != "" || remoteMain(t, fresh) != tip {
		t.Fatalf("new URL: %+v", s)
	}
	out, _ := f.repo.read(ctx, nil, "git", "remote", "list")
	if string(out) != "origin "+fresh+"\n" {
		t.Fatalf("remotes %q", out)
	}
}

// Pushes run beside commits without the history lock, as jj merges
// concurrent operations.
func TestMirrorPushesWhileCommitting(t *testing.T) {
	f := newFixture(t, "")
	remote := bare(t)
	m := newMirror(t, f, MirrorOptions{URL: remote})
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { m.Run(runCtx); close(done) }()
	defer func() { stop(); <-done }()

	base, last := "", ""
	for i := range 15 {
		base = f.write(t, "web", "a.md", strings.Repeat("x", i+1), base)
		last = f.commit(t, "")
		m.Kick()
	}
	deadline := time.Now().Add(30 * time.Second)
	for remoteMain(t, remote) != last {
		if time.Now().After(deadline) {
			t.Fatalf("the last commit was not pushed: %+v", m.State())
		}
		m.Kick()
		time.Sleep(20 * time.Millisecond)
	}
	vs, err := f.repo.Versions(ctx, "a.md", 100)
	if err != nil || len(vs) != 15 || vs[0].ID != last {
		t.Fatalf("history %d %v", len(vs), err)
	}
	f.write(t, "web", "b.md", "after", "")
	if f.commit(t, "") == "" {
		t.Fatal("no commit after the pushes")
	}
}

func TestMirrorUsesOnlyTheGivenKey(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}
	f := newFixture(t, "")
	dir := t.TempDir()
	key, hosts := filepath.Join(dir, "deploy key"), filepath.Join(dir, "known_hosts")
	os.WriteFile(key, []byte("not a key"), 0o600)
	os.WriteFile(hosts, []byte(GitHubHostKeys), 0o600)
	m := newMirror(t, f, MirrorOptions{URL: "ssh://git@127.0.0.1:1/alice/vault.git", Key: key, KnownHosts: hosts})
	var command string
	for _, e := range m.env {
		if c, ok := strings.CutPrefix(e, "GIT_SSH_COMMAND="); ok {
			command = c
		}
	}
	for _, want := range []string{"-F /dev/null", `'IdentityFile="` + key + `"'`, `'UserKnownHostsFile="` + hosts + `"'`, "StrictHostKeyChecking=yes", "IdentityAgent=none", "BatchMode=yes"} {
		if !strings.Contains(command, want) {
			t.Errorf("ssh command %q lacks %q", command, want)
		}
	}
	f.write(t, "web", "a.md", "one", "")
	f.commit(t, "")
	m.push(ctx)
	if p := m.State().Problem; !strings.Contains(p, "127.0.0.1") || !strings.Contains(p, "refused") {
		t.Fatalf("problem %q", p)
	}

	for _, bad := range []string{"/it's", `/a"b`, "/%d"} {
		if _, err := NewMirror(f.repo, MirrorOptions{URL: "x", Key: dir + bad, KnownHosts: hosts}); err == nil {
			t.Fatalf("key path %q", bad)
		}
	}

	// With the key gone, ssh offers no other key, such as one in ~/.ssh.
	home := t.TempDir()
	ssh, _ := lookAbs("ssh")
	cmd := exec.Command("sh", "-c", strings.Replace(command, quote(ssh), quote(ssh)+" -G", 1)+" git@127.0.0.1")
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	os.Remove(key)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ssh -G: %v", err)
	}
	var ids []string
	for line := range strings.Lines(string(out)) {
		if v, ok := strings.CutPrefix(line, "identityfile "); ok {
			ids = append(ids, strings.TrimSpace(v))
		}
	}
	if len(ids) != 1 || ids[0] != key {
		t.Fatalf("identity files %q", ids)
	}
}

func TestGitHubPublic(t *testing.T) {
	status := http.StatusNotFound
	var path, agent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, agent = r.URL.Path, r.Header.Get("User-Agent")
		w.WriteHeader(status)
	}))
	defer srv.Close()
	defer func(old string) { gitHubAPI = old }(gitHubAPI)
	gitHubAPI = srv.URL

	check := GitHubPublic("alice/vault")
	if public, err := check(ctx); public || err != nil {
		t.Fatalf("404: %v %v", public, err)
	}
	if path != "/repos/alice/vault" || agent != "myacademia" {
		t.Fatalf("asked %q as %q", path, agent)
	}
	status = http.StatusOK
	if public, err := check(ctx); !public || err != nil {
		t.Fatalf("200: %v %v", public, err)
	}
	status = http.StatusForbidden
	if _, err := check(ctx); err == nil || err.Error() != "GitHub answered 403 Forbidden" {
		t.Fatalf("403: %v", err)
	}
}

func TestCommitLeavesOutOversizedFiles(t *testing.T) {
	f := newFixture(t, "") // a 4 MiB limit
	f.write(t, "web", "deck.pdf", "small at first", "")
	os.WriteFile(filepath.Join(f.dir, "odd\nname.pdf"), []byte("small at first"), 0o644) // only outside the app
	base := f.write(t, "web", "a.md", "one", "")
	f.commit(t, "")

	// Both grow past the limit on disk, which jj would still snapshot.
	os.WriteFile(filepath.Join(f.dir, "deck.pdf"), []byte(strings.Repeat("p", 5<<20)), 0o644)
	os.WriteFile(filepath.Join(f.dir, "odd\nname.pdf"), []byte(strings.Repeat("p", 5<<20)), 0o644)
	if id := f.commit(t, ""); id != "" {
		t.Fatalf("committed a file over the limit alone: %s", id)
	}
	f.write(t, "web", "a.md", "two", base)
	id := f.commit(t, "")
	out, err := f.repo.read(ctx, nil, "diff", "--name-only", "-r", "commit_id("+id+")")
	if err != nil || string(out) != "a.md\n" {
		t.Fatalf("committed %q, %v", out, err)
	}
	if f.hist.big != "deck.pdf\nodd\nname.pdf" {
		t.Fatalf("logged big files %q", f.hist.big)
	}

	// A write the deck grew past the limit after is left out of the message.
	f.write(t, "web", "notes.md", "small", "")
	f.write(t, "web", "deck2.pdf", "small", "")
	os.WriteFile(filepath.Join(f.dir, "deck2.pdf"), []byte(strings.Repeat("p", 5<<20)), 0o644)
	id = f.commit(t, "")
	vs, err := f.repo.Versions(ctx, "notes.md", 1)
	if err != nil || len(vs) != 1 || vs[0].ID != id || vs[0].Message != "Sync: web\n\nweb: created notes.md" {
		t.Fatalf("message %+v %v", vs, err)
	}
	os.Remove(filepath.Join(f.dir, "deck2.pdf"))

	// Back under the limit, they are committed.
	os.WriteFile(filepath.Join(f.dir, "deck.pdf"), []byte("smaller"), 0o644)
	os.WriteFile(filepath.Join(f.dir, "odd\nname.pdf"), []byte("smaller"), 0o644)
	id = f.commit(t, "")
	out, _ = f.repo.read(ctx, nil, "log", "--no-graph", "-r", "commit_id("+id+")", "-T", changedFiles)
	if string(out) != "\"deck.pdf\"\n\"odd\\nname.pdf\"\n" || f.hist.big != "" {
		t.Fatalf("committed %q, big %q", out, f.hist.big)
	}
}
