package history

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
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

// Mirror pushes the history to the main branch of a git repository, in the
// background after each commit. It pushes with git from jj's own store, so
// jj keeps no remote state that a cut-off push could leave stale. It never
// forces, never pushes a file over the limit and never pushes to a public
// repository.
type Mirror struct {
	repo   *Repo
	git    string // the git binary
	gitDir string // jj's git store
	opts   MirrorOptions
	env    []string
	kick   chan struct{}
	pushed string // the commit last pushed, used only by Run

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
	store := filepath.Join(repo.dir, ".jj", "repo", "store")
	target, err := os.ReadFile(filepath.Join(store, "git_target"))
	if err != nil {
		return nil, fmt.Errorf("find jj's git store: %w", err)
	}
	gitDir := strings.TrimSpace(string(target))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(store, gitDir)
	}
	env := append(slices.Clone(repo.env), "GIT_TERMINAL_PROMPT=0")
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
		gitDir: gitDir,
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
	big, err := m.oversized(ctx, tip)
	if err != nil {
		m.fail(ctx, "could not check file sizes: "+err.Error())
		return
	}
	if big != "" {
		m.fail(ctx, fmt.Sprintf("%s in the history is over the %d MiB limit. Remove it from the history to push again.", big, m.opts.Limit>>20))
		return
	}
	pctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	stderr := &capWriter{left: 4 << 10}
	cmd := m.command(pctx, "push", "--quiet", "--", m.opts.URL, tip+":refs/heads/main")
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		reason := gitSays(stderr.b.String())
		if pctx.Err() != nil || reason == "" {
			reason = err.Error()
		}
		m.fail(ctx, "git push failed: "+reason)
		return
	}
	m.pushed = tip
	m.mu.Lock()
	m.state = MirrorState{URL: m.opts.URL, Commit: tip, PushedAt: time.Now().UTC()}
	m.mu.Unlock()
	m.opts.Logger.Info("pushed the history", "commit", tip)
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
// tip not pushed yet, or "".
func (m *Mirror) oversized(ctx context.Context, tip string) (string, error) {
	revs := []string{tip}
	if m.pushed != "" {
		revs = append(revs, "--not", m.pushed)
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

// command runs git on jj's store with no hooks and no user config.
func (m *Mirror) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.git, slices.Concat([]string{"--git-dir=" + m.gitDir, "-c", "core.hooksPath=/dev/null"}, args)...)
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

// gitSays turns git's error output into one short line, without its hints.
func gitSays(s string) string {
	var parts []string
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "hint:") {
			parts = append(parts, line)
		}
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
