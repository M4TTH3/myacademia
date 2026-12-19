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
	"strings"
	"time"
)

// Environment variables that carry the sign-in credentials.
const (
	EnvUsername = "ACADEMIA_USERNAME"
	EnvPassword = "ACADEMIA_PASSWORD"
)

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
	if c.SyncInterval <= 0 {
		return Config{}, errors.New("-sync-interval must be positive")
	}
	if c.MaxUploadMB < 1 || c.MaxUploadMB > 1<<20 {
		return Config{}, errors.New("-max-upload-mb must be between 1 and 1048576")
	}
	if c.DataDir == "" || c.FrontendDir == "" {
		return Config{}, errors.New("-data and -frontend must not be empty")
	}

	var err error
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
