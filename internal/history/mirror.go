package history

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// GitHubHostKeys are GitHub's SSH host keys, as published at
// https://api.github.com/meta, in known_hosts form.
const GitHubHostKeys = `github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl
github.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=
github.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=
[ssh.github.com]:443 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl
[ssh.github.com]:443 ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=
[ssh.github.com]:443 ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=
`

const (
	pushTimeout  = 30 * time.Minute // the first push sends the whole history
	checkTimeout = 5 * time.Minute
)

// MirrorOptions say where and how the history is pushed.
type MirrorOptions struct {
	URL        string // the repository, as git takes it
	Key        string // the deploy key file, or "" to leave ssh to git
	KnownHosts string // the known_hosts file that goes with Key
	Limit      int64  // the largest file pushed, in bytes

	// Public reports whether anyone can read the repository. Nil skips the
	// check.
	Public func(ctx context.Context) (bool, error)
	Logger *slog.Logger
}

// The jj remote and bookmark the history is pushed with.
const (
	remoteName = "origin"
	bookmark   = "main"
)

// Mirror pushes the history to the main branch of a git repository with jj
// git push, in the background after each commit. It never forces, never
// pushes a file over the limit and never pushes to a public repository.
type Mirror struct {
	repo   *Repo
	git    string   // the git binary
	config []string // jj flags for the git it runs
	opts   MirrorOptions
	env    []string
	kick   chan struct{}
	pushed string // the commit last pushed, used only by Run
	gitDir string // jj's git store, set up by the first push

	mu    sync.Mutex
	state MirrorState
}

// MirrorState is how pushing goes.
type MirrorState struct {
	URL      string    `json:"url"`
	Commit   string    `json:"commit,omitempty"` // the commit last pushed
	PushedAt time.Time `json:"pushedAt,omitzero"`
	Problem  string    `json:"problem,omitempty"` // why the last push did not happen
}

// NewMirror returns a Mirror that pushes repo's history as o says.
func NewMirror(repo *Repo, o MirrorOptions) (*Mirror, error) {
	git, err := lookAbs("git")
	if err != nil {
		return nil, err
	}
	// git runs no hooks, and no gc in jj's store while commits write to it,
	// here or when jj runs it.
	env := append(slices.Clone(repo.env), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/dev/null",
		"GIT_CONFIG_KEY_1=gc.auto", "GIT_CONFIG_VALUE_1=0",
		"GIT_CONFIG_KEY_2=maintenance.auto", "GIT_CONFIG_VALUE_2=false")
	if o.Key != "" {
		ssh, err := lookAbs("ssh")
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(ssh, "'") || strings.ContainsAny(o.Key+o.KnownHosts, "'\"%") {
			return nil, errors.New("the key and known_hosts paths must not hold quotes or %")
		}
		// git runs this with sh, and ssh reads each path in double quotes.
		// ssh reads no config, agent or other key, even when the key is
		// missing, as it would with -i. It trusts only the given host keys.
		env = append(env, "GIT_SSH_COMMAND="+strings.Join([]string{
			quote(ssh), "-F", "/dev/null",
			"-o", quote(`IdentityFile="` + o.Key + `"`),
			"-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
			"-o", quote(`UserKnownHostsFile="` + o.KnownHosts + `"`), "-o", "GlobalKnownHostsFile=/dev/null",
			"-o", "StrictHostKeyChecking=yes", "-o", "UpdateHostKeys=no",
			"-o", "BatchMode=yes", "-o", "ConnectTimeout=30",
		}, " "))
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	return &Mirror{
		repo:   repo,
		git:    git,
		config: []string{"--config", "git.executable-path=" + git},
		opts:   o,
		env:    env,
		kick:   make(chan struct{}, 1),
		state:  MirrorState{URL: o.URL},
	}, nil
}

func lookAbs(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s is not on PATH: pushing the history needs git and ssh", name)
	}
	return filepath.Abs(p)
}

func quote(s string) string { return "'" + s + "'" }

// Kick asks for a push. It never blocks. Kicks during a push make one more.
func (m *Mirror) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Run pushes after each kick until ctx is done.
func (m *Mirror) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
			m.push(ctx)
		}
	}
}

// State says how pushing goes.
func (m *Mirror) State() MirrorState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Mirror) push(ctx context.Context) {
	tip, err := m.repo.tip(ctx)
	if err != nil {
		m.fail(ctx, "could not read the history: "+err.Error())
		return
	}
	// Already pushed, or no commit yet.
	if tip == m.pushed || strings.Trim(tip, "0") == "" {
		return
	}
	if m.opts.Public != nil {
		public, err := m.opts.Public(ctx)
		if err != nil {
			m.fail(ctx, "could not check that the repository is private: "+err.Error())
			return
		}
		if public {
			m.fail(ctx, "the repository is public, so anyone could read the vault. Make it private.")
			return
		}
	}
	if err := m.setup(ctx); err != nil {
		m.fail(ctx, "could not set up pushing: "+err.Error())
		return
	}
	// jj's record of main in the repository is stale after a push cut off
	// late, and jj git push then refuses, so it is fetched first.
	if err := m.remote(ctx, "jj git fetch", "git", "fetch", "--remote", remoteName, "--branch", bookmark); err != nil {
		m.fail(ctx, err.Error())
		return
	}
	// jj refuses to push to a main it did not push or track, as when an
	// earlier version pushed with git. It does nothing once tracked.
	if _, err := m.repo.read(ctx, nil, "bookmark", "track", bookmark+"@"+remoteName); err != nil {
		m.fail(ctx, "could not track the repository's main: "+err.Error())
		return
	}
	theirs, ok, err := m.remoteMain(ctx, tip)
	if err != nil {
		m.fail(ctx, "could not read the repository's main: "+err.Error())
		return
	}
	// jj git push would move main sideways over commits it lacks.
	if !ok {
		m.fail(ctx, "main in the repository has commits the vault's history lacks, and pushing would overwrite them. Use an empty repository.")
		return
	}
	if theirs != tip {
		big, err := m.oversized(ctx, tip, theirs)
		if err != nil {
			m.fail(ctx, "could not check file sizes: "+err.Error())
			return
		}
		if big != "" {
			m.fail(ctx, fmt.Sprintf("%s in the history is over the %d MiB limit. Remove it from the history to push again.", big, m.opts.Limit>>20))
			return
		}
		// A fetch can leave the bookmark conflicted, which this resolves.
		// main in the repository only moves forward, as checked above.
		if _, err := m.repo.read(ctx, nil, "bookmark", "set", bookmark, "--allow-backwards", "-r", tip); err != nil {
			m.fail(ctx, "could not set the bookmark: "+err.Error())
			return
		}
		if err := m.remote(ctx, "jj git push", "git", "push", "--remote", remoteName, "--bookmark", bookmark); err != nil {
			m.fail(ctx, err.Error())
			return
		}
	}
	m.pushed = tip
	m.mu.Lock()
	m.state = MirrorState{URL: m.opts.URL, Commit: tip, PushedAt: time.Now().UTC()}
	m.mu.Unlock()
	m.opts.Logger.Info("pushed the history", "commit", tip)
}

// setup points the jj remote at the URL and finds jj's git store, once. A
// remote with another URL is replaced, so no record of the old
// repository's main is left.
func (m *Mirror) setup(ctx context.Context) error {
	if m.gitDir != "" {
		return nil
	}
	out, err := m.repo.read(ctx, nil, "git", "remote", "list")
	if err != nil {
		return err
	}
	url := ""
	for line := range strings.Lines(string(out)) {
		if name, u, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " "); name == remoteName {
			url = u
		}
	}
	if url != m.opts.URL {
		if url != "" {
			if _, err := m.repo.read(ctx, nil, "git", "remote", "remove", remoteName); err != nil {
				return err
			}
		}
		if _, err := m.repo.read(ctx, nil, "git", "remote", "add", "--", remoteName, m.opts.URL); err != nil {
			return err
		}
	}
	root, err := m.repo.read(ctx, nil, "git", "root")
	if err != nil {
		return err
	}
	m.gitDir = strings.TrimSpace(string(root))
	return nil
}

// remote runs a jj git command that reaches the repository. Its error
// says what jj and git said.
func (m *Mirror) remote(ctx context.Context, what string, args ...string) error {
	stderr := &capWriter{left: 4 << 10}
	err := m.repo.remote(ctx, pushTimeout, m.env, stderr, slices.Concat(m.config, args)...)
	if err == nil {
		return nil
	}
	reason := gitSays(stderr.b.String())
	if reason == "" || errors.Is(err, context.DeadlineExceeded) {
		reason = err.Error()
	}
	return fmt.Errorf("%s failed: %s", what, reason)
}

// remoteMain returns the commit main has in the repository, as last
// fetched, or "", and whether tip's history has it.
func (m *Mirror) remoteMain(ctx context.Context, tip string) (string, bool, error) {
	out, err := m.repo.read(ctx, nil, "log", "--no-graph", "-r", "present("+bookmark+"@"+remoteName+")",
		"-T", `commit_id ++ if(self.contained_in("::`+tip+`"), " in") ++ "\n"`)
	if err != nil {
		return "", false, err
	}
	theirs, ok := "", true
	for line := range strings.Lines(string(out)) {
		id, in, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		theirs, ok = id, ok && in == "in"
	}
	return theirs, ok, nil
}

// fail records why a push did not happen, and logs it when it is new.
func (m *Mirror) fail(ctx context.Context, reason string) {
	if ctx.Err() != nil {
		return // shutting down
	}
	m.mu.Lock()
	same := m.state.Problem == reason
	m.state.Problem = reason
	m.mu.Unlock()
	if !same {
		m.opts.Logger.Warn("the history was not pushed", "reason", reason)
	}
}

// oversized returns the path of a file over the limit in the commits up to
// tip that are not in theirs, or "".
func (m *Mirror) oversized(ctx context.Context, tip, theirs string) (string, error) {
	revs := []string{tip}
	if theirs != "" {
		revs = append(revs, "--not", theirs)
	}
	// Blobs of at least limit+1 bytes are left out, and listed with a ~.
	var oid string
	err := m.lines(ctx, func(line string) bool {
		o, found := strings.CutPrefix(line, "~")
		if found {
			oid = o
		}
		return !found
	}, slices.Concat([]string{"rev-list", "--objects", "--no-object-names",
		fmt.Sprintf("--filter=blob:limit=%d", m.opts.Limit+1), "--filter-print-omitted"}, revs)...)
	if err != nil || oid == "" {
		return "", err
	}
	name := "a file (blob " + oid + ")"
	err = m.lines(ctx, func(line string) bool {
		p, found := strings.CutPrefix(line, oid+" ")
		if found {
			name = p
		}
		return !found
	}, slices.Concat([]string{"rev-list", "--objects"}, revs)...)
	return name, err
}

// lines runs git and calls each on every line it prints until each returns
// false.
func (m *Mirror) lines(ctx context.Context, each func(string) bool, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := m.command(ctx, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	stopped := false
	for !stopped && sc.Scan() {
		stopped = !each(sc.Text())
	}
	if stopped {
		cancel()
		cmd.Wait()
		return nil
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return sc.Err()
}

// command runs git on jj's store with no user config.
func (m *Mirror) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.git, slices.Concat([]string{"--git-dir=" + m.gitDir}, args)...)
	cmd.Dir = m.gitDir
	cmd.Env = m.env
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// capWriter keeps the first bytes written to it.
type capWriter struct {
	b    strings.Builder
	left int
}

func (c *capWriter) Write(p []byte) (int, error) {
	n := min(len(p), c.left)
	c.b.Write(p[:n])
	c.left -= n
	return len(p), nil
}

// gitSays turns jj's and git's error output into one short line, without
// hints or progress.
func gitSays(s string) string {
	var parts []string
	for line := range strings.Lines(strings.ReplaceAll(s, "\r", "\n")) {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimPrefix(line, "git:"))
		lower := strings.ToLower(line)
		if line == "" || strings.HasPrefix(lower, "hint:") || strings.HasPrefix(line, "Fetching from") ||
			strings.HasPrefix(line, "Changes to push") || strings.HasPrefix(line, "bookmark:") ||
			strings.HasPrefix(line, "Error: Git process failed") {
			continue
		}
		parts = append(parts, line)
	}
	out := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.Join(strings.Fields(strings.Join(parts, " ")), " "))
	if r := []rune(out); len(r) > 300 {
		out = string(r[:300]) + "…"
	}
	return out
}

// gitHubAPI is GitHub's REST API, changed by tests.
var gitHubAPI = "https://api.github.com"

// GitHubPublic returns a check of whether the GitHub repository owner/name
// can be read by anyone. GitHub answers 404 for a private repository asked
// for without credentials.
func GitHubPublic(repo string) func(ctx context.Context) (bool, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	return func(ctx context.Context) (bool, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, gitHubAPI+"/repos/"+repo, nil)
		if err != nil {
			return false, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "myacademia")
		resp, err := client.Do(req)
		if err != nil {
			return false, err
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		switch resp.StatusCode {
		case http.StatusOK:
			return true, nil
		case http.StatusNotFound:
			return false, nil
		}
		return false, fmt.Errorf("GitHub answered %s", resp.Status)
	}
}
