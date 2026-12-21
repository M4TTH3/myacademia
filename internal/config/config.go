// Package config reads the server's flags and environment.
// The credentials come only from the environment, and the password is a
// Secret so printing or logging a Config never reveals it.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Environment variables that carry the sign-in credentials.
const (
	EnvUsername = "ACADEMIA_USERNAME"
	EnvPassword = "ACADEMIA_PASSWORD"
)

// Environment variables for the git repository the history is pushed to.
const (
	EnvRepoURL        = "ACADEMIA_REPO_URL"
	EnvRepoKey        = "ACADEMIA_REPO_KEY"
	EnvRepoKnownHosts = "ACADEMIA_REPO_KNOWN_HOSTS"
)

// GitHub refuses files over 100 MiB.
const gitHubMaxMB = 100

// Config is the server's configuration.
type Config struct {
	Listen       string        // address to listen on, e.g. 127.0.0.1:8080
	DataDir      string        // holds vault/ and state/
	FrontendDir  string        // prebuilt frontend, served as static files
	SyncInterval time.Duration // how often the vault is committed to jj and the index reconciled
	MaxUploadMB  int64         // largest file an upload or write may create, in MiB

	// PlainHTTP drops Secure and the __Host- prefix from the session cookie
	// and turns off HSTS. Local development only.
	PlainHTTP bool

	// TrustedProxies are the proxies whose X-Forwarded-For is believed for
	// sign-in rate limiting.
	TrustedProxies []netip.Prefix

	Username string
	Password Secret

	// Repo is where the history is pushed. Its URL is empty when it is not.
	Repo Repo
}

// Repo is a git repository reached over SSH with a deploy key.
type Repo struct {
	URL        string
	Key        string // the private key file
	KnownHosts string // a known_hosts file, or "" for GitHub's built-in keys
	GitHub     string // owner/name when the repository is on GitHub
}

// Load parses args (without the program name) and reads the credentials
// through getenv. Usage and flag errors go to out.
func Load(args []string, getenv func(string) string, out io.Writer) (Config, error) {
	var c Config
	var proxies string

	fs := flag.NewFlagSet("academia", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&c.Listen, "listen", "127.0.0.1:8080", "address to listen on")
	fs.StringVar(&c.DataDir, "data", "./data", "data directory; holds vault/ and state/")
	fs.StringVar(&c.FrontendDir, "frontend", "./web/dist", "directory of the prebuilt frontend")
	fs.DurationVar(&c.SyncInterval, "sync-interval", 5*time.Minute, "how often changes in the vault are committed to jj")
	fs.Int64Var(&c.MaxUploadMB, "max-upload-mb", 256, "largest file an upload or write may create, in MiB")
	fs.BoolVar(&c.PlainHTTP, "plain-http", false, "local development over plain HTTP: session cookie without Secure (never use on a public server)")
	fs.StringVar(&proxies, "trusted-proxies", "", "comma-separated IPs or CIDRs of reverse proxies whose X-Forwarded-For is trusted")
	fs.Usage = func() {
		fmt.Fprintf(out, "Usage: academia [flags]\n\nThe sign-in username and password are read from %s and %s.\n\nFlags:\n", EnvUsername, EnvPassword)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	var err error
	if c.Repo, err = loadRepo(getenv, c.DataDir); err != nil {
		return Config{}, err
	}
	if c.Repo.URL != "" && !flagSet(fs, "max-upload-mb") {
		c.MaxUploadMB = gitHubMaxMB
	}
	if c.Repo.GitHub != "" && c.MaxUploadMB > gitHubMaxMB {
		return Config{}, fmt.Errorf("-max-upload-mb is %d, but GitHub refuses files over %d MiB: set it to %d or less", c.MaxUploadMB, gitHubMaxMB, gitHubMaxMB)
	}
	if c.SyncInterval <= 0 {
		return Config{}, errors.New("-sync-interval must be positive")
	}
	if c.MaxUploadMB < 1 || c.MaxUploadMB > 1<<20 {
		return Config{}, errors.New("-max-upload-mb must be between 1 and 1048576")
	}
	if c.DataDir == "" || c.FrontendDir == "" {
		return Config{}, errors.New("-data and -frontend must not be empty")
	}

	if c.TrustedProxies, err = parseProxies(proxies); err != nil {
		return Config{}, err
	}

	c.Username = getenv(EnvUsername)
	c.Password = Secret(getenv(EnvPassword))
	if c.Username == "" {
		return Config{}, fmt.Errorf("%s is not set or empty", EnvUsername)
	}
	if c.Password == "" {
		return Config{}, fmt.Errorf("%s is not set or empty", EnvPassword)
	}
	return c, nil
}

func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

var (
	// git@github.com:owner/name.git
	scpURL  = regexp.MustCompile(`^([A-Za-z0-9._][A-Za-z0-9._-]*)@([A-Za-z0-9.][A-Za-z0-9.-]*):([A-Za-z0-9._/~-]+)$`)
	hostRE  = regexp.MustCompile(`^[A-Za-z0-9.][A-Za-z0-9.-]*$`)
	userRE  = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)
	pathRE  = regexp.MustCompile(`^/[A-Za-z0-9._/~-]+$`)
	ghOwner = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	ghName  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	errRepo = fmt.Errorf("%s must be an SSH address such as git@github.com:you/vault.git, with no token or password in it", EnvRepoURL)
)

// loadRepo reads the repository settings. Only SSH with a key file is
// accepted, so no token ever sits in the URL.
func loadRepo(getenv func(string) string, dataDir string) (Repo, error) {
	r := Repo{URL: getenv(EnvRepoURL), Key: getenv(EnvRepoKey), KnownHosts: getenv(EnvRepoKnownHosts)}
	if r.URL == "" {
		if r.Key != "" || r.KnownHosts != "" {
			return Repo{}, fmt.Errorf("%s is not set, so %s and %s do nothing", EnvRepoURL, EnvRepoKey, EnvRepoKnownHosts)
		}
		return r, nil
	}
	user, host, path, err := sshHost(r.URL)
	if err != nil {
		return Repo{}, err
	}
	if host == "github.com" || host == "ssh.github.com" {
		name, ok := gitHubRepo(path)
		if !ok || user != "git" {
			return Repo{}, fmt.Errorf("%s names no GitHub repository: write git@github.com:you/vault.git", EnvRepoURL)
		}
		r.GitHub = name
	}
	if r.Key == "" {
		return Repo{}, fmt.Errorf("%s needs %s, the path of a deploy key's private key file", EnvRepoURL, EnvRepoKey)
	}
	if err := readable(EnvRepoKey, r.Key, dataDir); err != nil {
		return Repo{}, err
	}
	if r.KnownHosts == "" && r.GitHub == "" {
		return Repo{}, fmt.Errorf("%s is not on GitHub, so it needs %s, a known_hosts file with the server's host key", EnvRepoURL, EnvRepoKnownHosts)
	}
	if r.KnownHosts != "" {
		if err := readable(EnvRepoKnownHosts, r.KnownHosts, dataDir); err != nil {
			return Repo{}, err
		}
	}
	return r, nil
}

// gitHubRepo returns the owner/name a GitHub repository path names. It
// refuses names GitHub might read another way, so the privacy check asks
// about the repository pushed to.
func gitHubRepo(path string) (string, bool) {
	owner, name, ok := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	name = strings.TrimSuffix(name, ".git")
	if !ok || !ghOwner.MatchString(owner) || !ghName.MatchString(name) ||
		name == "." || name == ".." || strings.HasSuffix(strings.ToLower(name), ".git") {
		return "", false
	}
	return owner + "/" + name, true
}

// sshHost checks that u is an SSH address and returns its user, host and
// path. The host is lower case, without a final dot.
func sshHost(u string) (user, host, path string, err error) {
	norm := func(h string) string { return strings.TrimSuffix(strings.ToLower(h), ".") }
	if m := scpURL.FindStringSubmatch(u); m != nil {
		return m[1], norm(m[2]), m[3], nil
	}
	// Escapes would let the path checked differ from the one read.
	p, perr := url.Parse(u)
	if perr != nil || !strings.HasPrefix(u, "ssh://") || strings.Contains(u, "%") || p.Opaque != "" || p.RawQuery != "" ||
		p.Fragment != "" || !hostRE.MatchString(p.Hostname()) || !pathRE.MatchString(p.Path) {
		return "", "", "", errRepo
	}
	if p.User != nil {
		if _, has := p.User.Password(); has || !userRE.MatchString(p.User.Username()) {
			return "", "", "", errRepo
		}
		user = p.User.Username()
	}
	if port := p.Port(); port != "" && strings.TrimLeft(port, "0123456789") != "" {
		return "", "", "", errRepo
	}
	return user, norm(p.Hostname()), p.Path, nil
}

// readable checks that the file at p can be opened, without reading it,
// and is outside the data directory, where the vault would keep and push
// it. ssh reads the path in quotes, so it holds no quote or %.
func readable(env, p, dataDir string) error {
	if !filepath.IsAbs(p) || strings.ContainsAny(p, "'\"%\x00\n\r") {
		return fmt.Errorf("%s must be an absolute path without quotes or %%", env)
	}
	if within(dataDir, p) {
		return fmt.Errorf("%s must be outside the data directory, or the vault could keep and push it", env)
	}
	f, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("%s: cannot open the file (the server runs as uid 10001): %w", env, errors.Unwrap(err))
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", env)
	}
	return nil
}

// within reports whether file p is inside dir, after symlinks.
func within(dir, p string) bool {
	d, err := filepath.Abs(dir)
	if err != nil {
		return true
	}
	if r, err := filepath.EvalSymlinks(d); err == nil {
		d = r
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	rel, err := filepath.Rel(d, p)
	if err != nil {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func parseProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(part)
		if err != nil {
			return nil, fmt.Errorf("-trusted-proxies: %q is not an IP or CIDR", part)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// Secret is a string that refuses to be printed, logged or marshalled.
type Secret string

const redacted = "[redacted]"

// Reveal returns the secret value.
func (s Secret) Reveal() string { return string(s) }

func (Secret) String() string               { return redacted }
func (Secret) GoString() string             { return redacted }
func (Secret) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (Secret) Format(f fmt.State, _ rune)   { io.WriteString(f, redacted) }
