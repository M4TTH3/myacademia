package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The fixed identity on every commit the server makes.
const (
	authorName  = "MyAcademia"
	authorEmail = "academia@localhost"
)

const (
	readTimeout   = 30 * time.Second
	mutateTimeout = 5 * time.Minute // the first snapshot of a large vault hashes every file
	maxOutput     = 8 << 20
)

var (
	// ErrNoRepo means the vault has no .jj directory. No jj command runs then,
	// because jj would search parent directories and act on another repository.
	ErrNoRepo = errors.New("the vault is not a jj repository")

	// ErrNotFound means a version or a file in a version does not exist.
	ErrNotFound = errors.New("no such version")

	// ErrBadVersion means a version id is not a commit id.
	ErrBadVersion = errors.New("invalid version id")
)

// LookJJ finds the jj binary on PATH.
func LookJJ() (string, error) {
	p, err := exec.LookPath("jj")
	if err != nil {
		return "", errors.New("jj is not on PATH: install Jujutsu (https://jj-vcs.github.io/jj/), which keeps the vault's history")
	}
	return filepath.Abs(p)
}

// Repo runs jj against one vault and never a parent repository. Every
// command gets -R, a check that <vault>/.jj exists, a timeout, and a fixed
// environment and config instead of the user's. There is no shell, and paths
// only appear as fileset literals after "--". jj's output can hold file
// contents, so it is never logged.
type Repo struct {
	dir  string   // the vault, absolute
	jj   string   // the jj binary, absolute
	args []string // --config flags for every command
	env  []string
	max  int64      // the largest file a commit may hold
	mu   sync.Mutex // held around every command that changes the repository
}

// Open returns the Repo for the vault at dir, creating a non-colocated jj
// repository there if it has none. No commit holds a file over maxFileSize.
func Open(ctx context.Context, jjPath, dir string, maxFileSize int64) (*Repo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("vault directory %s does not exist", abs)
	}
	config := []string{
		"user.name=" + authorName,
		"user.email=" + authorEmail,
		// Keep the machine's host and user names out of the operation log.
		"operation.hostname=myacademia",
		"operation.username=academia",
		"ui.color=never",
		"ui.paginate=never",
		"signing.behavior=drop",
		// A fetch must not drop the vault's own commits when the repository's
		// main was deleted, moved back or replaced.
		"git.abandon-unreachable-commits=false",
		// jj tracks new files up to this size, rather than its 1 MiB default.
		fmt.Sprintf("snapshot.max-new-file-size=%d", maxFileSize),
		// A snapshot must never pick up a write's temporary file.
		`snapshot.auto-track='all() ~ root-glob:"**/.academia-tmp-*"'`,
	}
	r := &Repo{
		dir: abs,
		jj:  jjPath,
		max: maxFileSize,
		env: []string{
			"PATH=/usr/local/bin:/usr/bin:/bin",
			// Set but empty, so no user or system jj config is read.
			"JJ_CONFIG=",
			// jj's Git backend must not read the machine's git config either.
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=/dev/null",
			"LANG=C.UTF-8",
		},
	}
	for _, c := range config {
		r.args = append(r.args, "--config", c)
	}
	if !r.hasRepo() {
		if err := r.init(ctx); err != nil {
			return nil, err
		}
		return r, nil
	}
	if _, err := r.snapshot(ctx); err != nil {
		return nil, fmt.Errorf("snapshot the vault: %w", err)
	}
	return r, nil
}

// staleRE finds the operation the working copy is at when jj calls it stale.
var staleRE = regexp.MustCompile(`working copy is stale \(not updated since operation ([0-9a-f]+)\)`)

// snapshot records the vault's files in the working-copy commit and lists
// the changed ones, one JSON string a line, so any name survives.
//
// jj records a snapshot first and its working copy's state second. Killed in
// between, it calls the working copy stale from then on, so that snapshot is
// taken back. jj workspace update-stale is never used: it overwrites the
// files on disk, and they are the truth.
//
// The caller holds r.mu or has not shared r yet.
func (r *Repo) snapshot(ctx context.Context) ([]byte, error) {
	out, at, err := r.trySnapshot(ctx)
	if at == "" {
		return out, err
	}
	ops, opErr := r.read(ctx, nil, "op", "log", "--no-graph", "-n", "100", "-T", `if(snapshot, id ++ "\n")`)
	if opErr != nil {
		return nil, opErr
	}
	last, _, _ := strings.Cut(string(ops), "\n")
	// The last snapshot finished, so something else made it stale.
	if last == "" || strings.HasPrefix(last, at) {
		return nil, fmt.Errorf("the working copy is stale, and repairing it could change files in the vault: %w", err)
	}
	if _, err := r.read(ctx, nil, "op", "revert", "--what", "repo", last); err != nil {
		return nil, err
	}
	out, _, err = r.trySnapshot(ctx)
	return out, err
}

// changedFiles is the template that lists the files a commit changed.
const changedFiles = `self.diff().files().map(|e| json(e.path().display()) ++ "\n").join("")`

// trySnapshot is snapshot without the repair. If the working copy is stale,
// at is the operation it is at.
func (r *Repo) trySnapshot(ctx context.Context) (out []byte, at string, err error) {
	if !r.hasRepo() {
		return nil, "", ErrNoRepo
	}
	var stderr bytes.Buffer
	out, err = r.execEnv(ctx, mutateTimeout, r.env, nil, &stderr, slices.Concat(r.args, []string{"-R", r.dir,
		"log", "--no-graph", "-r", "@", "-T", changedFiles}))
	if err != nil {
		if m := staleRE.FindSubmatch(stderr.Bytes()); m != nil {
			at = string(m[1])
		}
	}
	return out, at, err
}

// hasRepo reports whether <vault>/.jj is a real directory.
func (r *Repo) hasRepo() bool {
	st, err := os.Lstat(filepath.Join(r.dir, ".jj"))
	return err == nil && st.IsDir()
}

func (r *Repo) init(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	// The one command without -R, as there is no repository yet. jj creates
	// it exactly at the path given.
	args := slices.Concat(r.args, []string{"git", "init", "--no-colocate", "--", r.dir})
	if _, err := r.exec(ctx, mutateTimeout, nil, args); err != nil {
		return fmt.Errorf("create the vault's jj repository: %w", err)
	}
	if !r.hasRepo() {
		return errors.New("jj git init did not create .jj in the vault")
	}
	return nil
}

// read runs a jj command that never snapshots the working copy, so it needs
// no lock.
func (r *Repo) read(ctx context.Context, stdout io.Writer, args ...string) ([]byte, error) {
	return r.run(ctx, readTimeout, stdout, append([]string{"--ignore-working-copy"}, args...))
}

// mutate runs a jj command that may change the repository, as any snapshot
// does. The caller holds r.mu.
func (r *Repo) mutate(ctx context.Context, args ...string) ([]byte, error) {
	return r.run(ctx, mutateTimeout, nil, args)
}

func (r *Repo) run(ctx context.Context, timeout time.Duration, stdout io.Writer, args []string) ([]byte, error) {
	if !r.hasRepo() {
		return nil, ErrNoRepo
	}
	return r.exec(ctx, timeout, stdout, slices.Concat(r.args, []string{"-R", r.dir}, args))
}

// remote runs a jj git command that reaches a remote repository, with env
// in place of r's own for git and ssh. It never snapshots the working copy,
// so it needs no lock and commits go on meanwhile. stderr gets jj's and
// git's messages.
func (r *Repo) remote(ctx context.Context, timeout time.Duration, env []string, stderr io.Writer, args ...string) error {
	if !r.hasRepo() {
		return ErrNoRepo
	}
	_, err := r.execEnv(ctx, timeout, env, nil, stderr, slices.Concat(r.args, []string{"-R", r.dir, "--ignore-working-copy"}, args))
	return err
}

// jjError is a failed jj command. It leaves out jj's output.
type jjError struct {
	sub  string
	code int
}

func (e *jjError) Error() string {
	return fmt.Sprintf("jj %s failed (exit %d)", e.sub, e.code)
}

// exec runs jj with stdout to w, or else returns it. stderr is discarded.
func (r *Repo) exec(ctx context.Context, timeout time.Duration, w io.Writer, args []string) ([]byte, error) {
	return r.execEnv(ctx, timeout, r.env, w, nil, args)
}

func (r *Repo) execEnv(ctx context.Context, timeout time.Duration, env []string, w, stderr io.Writer, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.jj, args...)
	cmd.Dir = r.dir
	cmd.Env = env
	cmd.Stderr = stderr
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	lw := &limitedWriter{w: &out, left: maxOutput}
	cmd.Stdout = w
	if w == nil {
		cmd.Stdout = lw
	}
	if err := cmd.Run(); err != nil {
		// These are not jj's verdict on the arguments, so no jjError.
		switch {
		case ctx.Err() != nil:
			return nil, fmt.Errorf("jj %s did not finish: %w", subcommand(args), ctx.Err())
		case lw.over:
			return nil, fmt.Errorf("jj %s: %w", subcommand(args), errTooMuchOutput)
		}
		code := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		return nil, &jjError{sub: subcommand(args), code: code}
	}
	return out.Bytes(), nil
}

// subcommand names the jj subcommand in args, for errors.
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--config" || a == "-R":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			if a == "git" || a == "file" || a == "op" {
				if i+1 < len(args) {
					return a + " " + args[i+1]
				}
			}
			return a
		}
	}
	return "?"
}

var errTooMuchOutput = errors.New("jj printed too much")

type limitedWriter struct {
	w    io.Writer
	left int
	over bool
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if len(p) > l.left {
		l.over = true
		return 0, errTooMuchOutput
	}
	l.left -= len(p)
	return l.w.Write(p)
}

// fileset matches exactly the vault path p. Quoted after root-file:, every
// character of p is literal and the argument never starts with a dash.
func fileset(p string) string { return "root-file:" + jjString(p) }

// jjString is s as a string literal of jj's fileset and template languages.
func jjString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(s) {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

var commitIDRE = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

// revision turns a version id from a request into a revset that can only
// name a commit by id.
func revision(id string) (string, error) {
	if !commitIDRE.MatchString(id) {
		return "", ErrBadVersion
	}
	// Only the vault's own history: a fetch can bring in other commits.
	return "commit_id(" + id + ") & ::@", nil
}

// Version is one committed version of a file.
type Version struct {
	ID      string
	Time    time.Time
	Message string
	Path    string // where the file was in that version
}

// versionTemplate prints a version as JSON, then the path p was renamed
// from in it, if it was.
func versionTemplate(p string) string {
	return `json({"id" => commit_id, "time" => committer.timestamp(), "message" => description})
		++ self.diff(` + jjString(fileset(p)) + `).files().map(|f| if(f.status() == "renamed", json(f.source().path()))).join("")
		++ "\n"`
}

// Versions lists the committed versions in which the file at p changed,
// newest first, up to limit. It follows the file back through renames.
func (r *Repo) Versions(ctx context.Context, p string, limit int) ([]Version, error) {
	vs := []Version{}
	for rev := "::@-"; p != "" && len(vs) < limit; {
		got, from, err := r.versionsAt(ctx, rev, p, limit-len(vs))
		if err != nil {
			return nil, err
		}
		vs = append(vs, got...)
		if p = from; p != "" {
			rev = "::" + vs[len(vs)-1].ID + "-"
		}
	}
	return vs, nil
}

// versionsAt lists the versions in rev of the file at p, back to the one
// that renamed it from another path, if there is one.
func (r *Repo) versionsAt(ctx context.Context, rev, p string, limit int) (vs []Version, from string, err error) {
	out, err := r.read(ctx, nil, "log", "--no-graph", "-r", rev, "-n", fmt.Sprint(limit),
		"-T", versionTemplate(p), "--", fileset(p))
	if err != nil {
		return nil, "", err
	}
	for line := range bytes.Lines(out) {
		v := Version{Path: p}
		dec := json.NewDecoder(bytes.NewReader(line))
		if err := dec.Decode(&v); err != nil {
			return nil, "", fmt.Errorf("parse jj log: %w", err)
		}
		v.Time, v.Message = v.Time.UTC(), strings.TrimRight(v.Message, "\n")
		vs = append(vs, v)
		if err := dec.Decode(&from); err == nil {
			return vs, from, nil
		} else if err != io.EOF {
			return nil, "", fmt.Errorf("parse jj log: %w", err)
		}
	}
	return vs, "", nil
}

// PathIn is where the file now at p was in version id, p if it had no
// other name or the history does not say.
func (r *Repo) PathIn(ctx context.Context, id, p string, limit int) (string, error) {
	if _, err := revision(id); err != nil {
		return "", err
	}
	vs, err := r.Versions(ctx, p, limit)
	if err != nil {
		return "", err
	}
	for _, v := range vs {
		if v.ID == id {
			return v.Path, nil
		}
	}
	return p, nil
}

// HasFile reports whether version id has a file at p.
func (r *Repo) HasFile(ctx context.Context, id, p string) error {
	rev, err := revision(id)
	if err != nil {
		return err
	}
	out, err := r.read(ctx, nil, "file", "list", "-r", rev, "--", fileset(p))
	if err != nil {
		return notFound(err)
	}
	if string(out) != p+"\n" {
		return ErrNotFound
	}
	return nil
}

// Show writes the content of the file at p in version id to w.
func (r *Repo) Show(ctx context.Context, id, p string, w io.Writer) error {
	if err := r.HasFile(ctx, id, p); err != nil {
		return err
	}
	rev, _ := revision(id)
	_, err := r.read(ctx, w, "file", "show", "-r", rev, "--", fileset(p))
	return err
}

// notFound maps a failed jj command to ErrNotFound. The ids are well formed,
// so jj failing means an unknown or ambiguous commit.
func notFound(err error) error {
	var je *jjError
	if errors.As(err, &je) {
		return ErrNotFound
	}
	return err
}

// commit snapshots the working copy and, if anything changed, commits it
// with message(changed, big). It returns the new commit's id, or "" if
// nothing changed. A changed file over the size limit stays out of the
// commit and is returned in big. jj only stops new files that size, and a
// tracked file can grow on disk.
func (r *Repo) commit(ctx context.Context, message func(changed, big []string) string) (id string, big []string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// This takes the snapshot that gets committed, and the commit takes no
	// other. The vault lock keeps API writes out until then.
	out, err := r.snapshot(ctx)
	if err != nil {
		return "", nil, err
	}
	var changed []string
	for line := range bytes.Lines(out) {
		var p string
		if err := json.Unmarshal(line, &p); err != nil {
			return "", nil, fmt.Errorf("parse jj's changed files: %w", err)
		}
		if r.tooBig(p) {
			big = append(big, p)
			continue
		}
		changed = append(changed, p)
	}
	if len(changed) == 0 {
		return "", big, nil
	}
	args := []string{"--ignore-working-copy", "commit", "--message=" + message(changed, big)}
	if len(big) > 0 {
		sets := make([]string, len(big))
		for i, p := range big {
			sets[i] = fileset(p)
		}
		args = append(args, "--", "all() ~ ("+strings.Join(sets, " | ")+")")
	}
	if _, err := r.mutate(ctx, args...); err != nil {
		return "", big, err
	}
	id, err = r.tip(ctx)
	return id, big, err
}

// tooBig reports whether the file at vault path p is over the size limit.
func (r *Repo) tooBig(p string) bool {
	st, err := os.Lstat(filepath.Join(r.dir, p))
	return err == nil && st.Size() > r.max
}

// tip returns the id of the latest commit.
func (r *Repo) tip(ctx context.Context) (string, error) {
	out, err := r.read(ctx, nil, "log", "--no-graph", "-r", "@-", "-T", "commit_id")
	return strings.TrimSpace(string(out)), err
}
