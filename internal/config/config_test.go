package config

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testPassword = "made-up-test-password-41"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

var goodEnv = env(map[string]string{EnvUsername: "alice", EnvPassword: testPassword})

func TestLoadDefaults(t *testing.T) {
	c, err := Load(nil, goodEnv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:8080" || c.DataDir != "./data" || c.FrontendDir != "./web/dist" ||
		c.SyncInterval != 5*time.Minute || c.MaxUploadMB != 256 || c.PlainHTTP || c.TrustedProxies != nil {
		t.Fatalf("defaults: %+v", c)
	}
	if c.Username != "alice" || c.Password.Reveal() != testPassword {
		t.Fatal("credentials not read from the environment")
	}
}

func TestLoadFlags(t *testing.T) {
	c, err := Load([]string{
		"-listen", ":9000", "-data", "/srv/data", "-frontend", "/srv/web",
		"-sync-interval", "90s", "-plain-http", "-trusted-proxies", "10.0.0.0/8, 172.18.0.2,::1",
		"-max-upload-mb", "64",
	}, goodEnv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":9000" || c.DataDir != "/srv/data" || c.FrontendDir != "/srv/web" ||
		c.SyncInterval != 90*time.Second || c.MaxUploadMB != 64 || !c.PlainHTTP {
		t.Fatalf("flags: %+v", c)
	}
	var got []string
	for _, p := range c.TrustedProxies {
		got = append(got, p.String())
	}
	if strings.Join(got, " ") != "10.0.0.0/8 172.18.0.2/32 ::1/128" {
		t.Fatalf("trusted proxies = %v", got)
	}
}

func TestLoadRefuses(t *testing.T) {
	cases := map[string]struct {
		args []string
		env  map[string]string
	}{
		"no username":     {nil, map[string]string{EnvPassword: testPassword}},
		"empty username":  {nil, map[string]string{EnvUsername: "", EnvPassword: testPassword}},
		"no password":     {nil, map[string]string{EnvUsername: "alice"}},
		"empty password":  {nil, map[string]string{EnvUsername: "alice", EnvPassword: ""}},
		"zero interval":   {[]string{"-sync-interval", "0s"}, nil},
		"zero upload":     {[]string{"-max-upload-mb", "0"}, nil},
		"bad proxy":       {[]string{"-trusted-proxies", "proxy.local"}, nil},
		"stray argument":  {[]string{"serve"}, nil},
		"unknown flag":    {[]string{"-password", testPassword}, nil},
		"empty data path": {[]string{"-data", ""}, nil},
	}
	for name, tc := range cases {
		e := goodEnv
		if tc.env != nil {
			e = env(tc.env)
		}
		var out strings.Builder
		_, err := Load(tc.args, e, &out)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if name == "unknown flag" {
			continue // the flag package echoes its own arguments
		}
		if strings.Contains(err.Error(), testPassword) || strings.Contains(out.String(), testPassword) {
			t.Errorf("%s: error mentions the password", name)
		}
	}
}

func TestSecretNeverPrints(t *testing.T) {
	c, err := Load(nil, goodEnv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var outputs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10.3s"} {
		outputs = append(outputs, fmt.Sprintf(verb, c), fmt.Sprintf(verb, c.Password))
	}
	outputs = append(outputs, fmt.Sprint(c), fmt.Sprintln(c.Password))
	j, _ := json.Marshal(c)
	outputs = append(outputs, string(j))
	var logged strings.Builder
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("config", "cfg", c, "pw", c.Password)
	slog.New(slog.NewTextHandler(&logged, nil)).Info("config", "cfg", c, "pw", c.Password)
	outputs = append(outputs, logged.String())

	hexPW := fmt.Sprintf("%x", testPassword)
	for _, o := range outputs {
		if strings.Contains(o, testPassword) || strings.Contains(o, hexPW) {
			t.Fatalf("password printed: %s", o)
		}
	}
}

func TestLoadRepo(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "deploy key")
	hosts := filepath.Join(dir, "known_hosts")
	os.WriteFile(key, []byte("not a real key"), 0o600)
	os.WriteFile(hosts, []byte("example.org ssh-ed25519 AAAA"), 0o600)
	outside := t.TempDir()
	outsideKey, link := filepath.Join(outside, "key"), filepath.Join(outside, "link")
	os.WriteFile(outsideKey, []byte("not a real key"), 0o600)
	os.Symlink(key, link)
	load := func(args []string, vars map[string]string) (Config, error) {
		m := map[string]string{EnvUsername: "alice", EnvPassword: testPassword}
		for k, v := range vars {
			m[k] = v
		}
		return Load(args, env(m), io.Discard)
	}

	ok := []struct {
		url, known, github string
		args               []string
		mb                 int64
	}{
		{"git@github.com:alice/vault.git", "", "alice/vault", nil, 100},
		{"git@github.com:alice/vault", "", "alice/vault", []string{"-max-upload-mb", "40"}, 40},
		{"ssh://git@github.com/alice/my.vault.git", "", "alice/my.vault", nil, 100},
		{"ssh://git@ssh.github.com:443/alice/vault.git", "", "alice/vault", nil, 100},
		{"git@example.org:srv/vault.git", hosts, "", []string{"-max-upload-mb", "500"}, 500},
		{"ssh://example.org:2222/srv/vault.git", hosts, "", nil, 100},
	}
	for _, c := range ok {
		got, err := load(c.args, map[string]string{EnvRepoURL: c.url, EnvRepoKey: key, EnvRepoKnownHosts: c.known})
		if err != nil {
			t.Errorf("%s: %v", c.url, err)
			continue
		}
		want := Repo{URL: c.url, Key: key, KnownHosts: c.known, GitHub: c.github}
		if got.Repo != want || got.MaxUploadMB != c.mb {
			t.Errorf("%s: %+v, %d MiB", c.url, got.Repo, got.MaxUploadMB)
		}
	}

	bad := map[string]struct {
		args []string
		vars map[string]string
		want string
	}{
		"https":          {nil, map[string]string{EnvRepoURL: "https://github.com/alice/vault.git", EnvRepoKey: key}, "SSH address"},
		"token":          {nil, map[string]string{EnvRepoURL: "https://alice:ghp_x@github.com/alice/vault.git", EnvRepoKey: key}, "SSH address"},
		"ssh password":   {nil, map[string]string{EnvRepoURL: "ssh://git:pw@github.com/alice/vault.git", EnvRepoKey: key}, "SSH address"},
		"option host":    {nil, map[string]string{EnvRepoURL: "ssh://-oProxyCommand=x/a/b", EnvRepoKey: key}, "SSH address"},
		"option user":    {nil, map[string]string{EnvRepoURL: "-oProxyCommand=x@h:a/b", EnvRepoKey: key}, "SSH address"},
		"local path":     {nil, map[string]string{EnvRepoURL: "/srv/vault.git", EnvRepoKey: key}, "SSH address"},
		"file":           {nil, map[string]string{EnvRepoURL: "file:///srv/vault.git", EnvRepoKey: key}, "SSH address"},
		"space":          {nil, map[string]string{EnvRepoURL: "git@github.com:alice/my vault.git", EnvRepoKey: key}, "SSH address"},
		"no repo":        {nil, map[string]string{EnvRepoURL: "git@github.com:alice", EnvRepoKey: key}, "names no GitHub repository"},
		"no key":         {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git"}, EnvRepoKey},
		"relative key":   {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: "key"}, "absolute path"},
		"quoted key":     {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: dir + "/it's"}, "absolute path"},
		"missing key":    {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: dir + "/none"}, "cannot open"},
		"key is dir":     {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: dir}, "not a regular file"},
		"no known hosts": {nil, map[string]string{EnvRepoURL: "git@example.org:vault.git", EnvRepoKey: key}, EnvRepoKnownHosts},
		"key alone":      {nil, map[string]string{EnvRepoKey: key}, "do nothing"},
		"over GitHub":    {[]string{"-max-upload-mb", "101"}, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: key}, "GitHub refuses files over 100 MiB"},
		"GitHub dot":     {[]string{"-max-upload-mb", "200"}, map[string]string{EnvRepoURL: "git@GitHub.com.:alice/vault.git", EnvRepoKey: key}, "GitHub refuses files over 100 MiB"},
		"upper scheme":   {nil, map[string]string{EnvRepoURL: "SSH://git@github.com/alice/vault.git", EnvRepoKey: key}, "SSH address"},
		"escape":         {nil, map[string]string{EnvRepoURL: "ssh://git@github.com/alice/%2e%2e", EnvRepoKey: key}, "SSH address"},
		"upper .git":     {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.GIT", EnvRepoKey: key}, "names no GitHub repository"},
		"dot dot":        {nil, map[string]string{EnvRepoURL: "git@github.com:../vault.git", EnvRepoKey: key}, "names no GitHub repository"},
		"dot dot name":   {nil, map[string]string{EnvRepoURL: "git@github.com:alice/...git", EnvRepoKey: key}, "names no GitHub repository"},
		"deep path":      {nil, map[string]string{EnvRepoURL: "git@github.com:alice/x/vault.git", EnvRepoKey: key}, "names no GitHub repository"},
		"token user":     {nil, map[string]string{EnvRepoURL: "ghp_abc@github.com:alice/vault.git", EnvRepoKey: key}, "names no GitHub repository"},
		"no user":        {nil, map[string]string{EnvRepoURL: "ssh://github.com/alice/vault.git", EnvRepoKey: key}, "names no GitHub repository"},
		"percent key":    {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: dir + "/%d"}, "without quotes"},
		"quote key":      {nil, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: dir + `/a"b`}, "without quotes"},
		"key in data":    {[]string{"-data", dir}, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: key}, "outside the data directory"},
		"hosts in data":  {[]string{"-data", dir}, map[string]string{EnvRepoURL: "git@example.org:v.git", EnvRepoKey: outsideKey, EnvRepoKnownHosts: hosts}, "outside the data directory"},
		"link into data": {[]string{"-data", dir}, map[string]string{EnvRepoURL: "git@github.com:alice/vault.git", EnvRepoKey: link}, "outside the data directory"},
	}
	for name, c := range bad {
		_, err := load(c.args, c.vars)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "ghp_x") {
			t.Errorf("%s: the error repeats the token", name)
		}
	}
}
