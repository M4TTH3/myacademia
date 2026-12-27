package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The server must refuse to start without both credentials, and must not
// print the password while refusing.
func TestRefusesToStartWithoutCredentials(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server")
	}
	const pw = "made-up-canary-password-for-startup"
	frontend, _ := filepath.Abs(filepath.Join("..", "..", "testdata", "frontend"))
	cases := map[string][]string{
		"neither":        {},
		"no password":    {"ACADEMIA_USERNAME=alice"},
		"empty password": {"ACADEMIA_USERNAME=alice", "ACADEMIA_PASSWORD="},
		"no username":    {"ACADEMIA_PASSWORD=" + pw},
		"empty username": {"ACADEMIA_USERNAME=", "ACADEMIA_PASSWORD=" + pw},
	}
	for name, env := range cases {
		dataDir := filepath.Join(t.TempDir(), "data")
		cmd := exec.Command(os.Args[0], "-listen", "127.0.0.1:0", "-data", dataDir, "-frontend", frontend)
		cmd.Env = append([]string{runMainEnv + "=1", "HOME=" + t.TempDir()}, env...)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Errorf("%s: server started", name)
			continue
		}
		if !strings.Contains(string(out), "ACADEMIA_") {
			t.Errorf("%s: error does not name the variable: %s", name, out)
		}
		if strings.Contains(string(out), pw) {
			t.Errorf("%s: output contains the password: %s", name, out)
		}
		if _, err := os.Stat(dataDir); err == nil {
			t.Errorf("%s: data directory created before the configuration was checked", name)
		}
	}
}

// A change made just before a clean shutdown is committed then, not lost
// until the next start. The timer is an hour, so only the shutdown commit
// can have done it.
func TestCommitsOnShutdown(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server")
	}
	h := startServer(t, "-sync-interval", "1h")
	h.signIn()
	h.put("Fall 2026/last.md", "written just before shutdown\n", "", "", 201)
	h.stop()

	vault := filepath.Join(h.dataDir, "vault")
	cmd := exec.Command("jj", "-R", vault, "--ignore-working-copy", "--config", "ui.color=never",
		"log", "--no-graph", "-r", "::@-", "-T", `description ++ "\n"`, "--", `root-file:"Fall 2026/last.md"`)
	cmd.Dir = vault
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "JJ_CONFIG="}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "Sync: web\n\nweb: created Fall 2026/last.md") {
		t.Fatalf("history of the file: %q", out)
	}
	found := false
	for line := range bytes.SplitSeq(h.logs.bytes(), []byte("\n")) {
		var m struct{ Msg, Reason string }
		if json.Unmarshal(line, &m) == nil && m.Msg == "committed" && m.Reason == "shutdown" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no shutdown commit logged:\n%s", h.logs.bytes())
	}
}

// Without jj on PATH the server refuses to start, says why, and creates
// nothing.
func TestRefusesToStartWithoutJJ(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server")
	}
	frontend, _ := filepath.Abs(filepath.Join("..", "..", "testdata", "frontend"))
	dataDir := filepath.Join(t.TempDir(), "data")
	cmd := exec.Command(os.Args[0], "-listen", "127.0.0.1:0", "-data", dataDir, "-frontend", frontend)
	cmd.Env = []string{runMainEnv + "=1", "PATH=" + t.TempDir(), "ACADEMIA_USERNAME=alice", "ACADEMIA_PASSWORD=made-up-password-for-this-test"}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("server started without jj")
	}
	if !strings.Contains(string(out), "jj is not on PATH") {
		t.Fatalf("unclear error: %s", out)
	}
	if strings.Contains(string(out), "made-up-password-for-this-test") {
		t.Fatal("output contains the password")
	}
	if _, err := os.Stat(dataDir); err == nil {
		t.Fatal("data directory created")
	}
}

// New credentials end every session. Another process of the same user
// cannot read the password from /proc.
func TestNewCredentialsEndSessions(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server")
	}
	h := startServer(t)
	if runtime.GOOS == "linux" && os.Getuid() != 0 {
		_, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", h.cmd.Process.Pid))
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("read the server's environment: %v", err)
		}
	}
	h.signIn()
	h.expect(request{method: "GET", path: "/api/auth/me", session: true}, 200)
	h.stop()

	h2 := startServer(t, "-data", h.dataDir)
	h2.session, h2.csrf = h.session, h.csrf
	h2.expect(request{method: "GET", path: "/api/auth/me", session: true}, 401)
}

// A server with an empty data directory gets the vault an earlier one
// pushed, history included, and goes on pushing on top of it.
func TestRestoresAnEmptyVault(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	remote := filepath.Join(t.TempDir(), "vault.git")
	if out, err := exec.Command(git, "init", "--bare", "-q", remote).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	// Stands in for ssh, and runs the git command it is given here.
	bin := t.TempDir()
	script := "#!/bin/sh\nfor last; do :; done\neval \"'" + git + "' ${last#git-}\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "ACADEMIA_REPO_URL=ssh://git@127.0.0.1" + remote}
	pushed := func(h *harness, file string) {
		t.Helper()
		for range 100 {
			if exec.Command(git, "--git-dir="+remote, "cat-file", "-e", "main:"+file).Run() == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("%s was not pushed:\n%s", file, h.logs.bytes())
	}

	h := startServerWith(t, env)
	h.signIn()
	h.put("Fall 2026/first.md", "from the first server\n", "", "", 201)
	pushed(h, "Fall 2026/first.md")
	h.stop()

	h2 := startServerWith(t, env)
	h2.signIn()
	if _, body := h2.expect(request{method: "GET", path: "/api/files/Fall%202026/first.md", session: true}, 200); !strings.Contains(string(body), "from the first server") {
		t.Fatalf("restored %q", body)
	}
	if _, body := h2.expect(request{method: "GET", path: "/api/history/Fall%202026/first.md", session: true}, 200); !strings.Contains(string(body), "created") {
		t.Fatalf("versions %s", body)
	}
	h2.put("Fall 2026/second.md", "from the second server\n", "", "", 201)
	pushed(h2, "Fall 2026/second.md")
	h2.stop()
	if n := bytes.Count(h2.logs.bytes(), []byte("vault restored")); n != 1 {
		t.Fatalf("restored %d times:\n%s", n, h2.logs.bytes())
	}
}

// With an empty vault and a repository it cannot reach, the server stops
// and says why, rather than start a blank vault that could never push.
func TestRefusesToStartWhenTheVaultCannotBeRestored(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server")
	}
	const pw, secret = "made-up-password-for-this-test", "canary-deploy-key-for-restore"
	dir := t.TempDir()
	key, hosts, dataDir := filepath.Join(dir, "key"), filepath.Join(dir, "hosts"), filepath.Join(dir, "data")
	if os.WriteFile(key, []byte(secret), 0o600) != nil || os.WriteFile(hosts, []byte("[127.0.0.1]:1 ssh-ed25519 AAAA\n"), 0o600) != nil {
		t.Fatal("write the key")
	}
	frontend, _ := filepath.Abs(filepath.Join("..", "..", "testdata", "frontend"))
	cmd := exec.Command(os.Args[0], "-listen", "127.0.0.1:0", "-data", dataDir, "-frontend", frontend)
	cmd.Env = []string{runMainEnv + "=1", "PATH=" + os.Getenv("PATH"), "HOME=" + dir,
		"ACADEMIA_USERNAME=alice", "ACADEMIA_PASSWORD=" + pw, "ACADEMIA_REPO_URL=ssh://git@127.0.0.1:1/alice/vault.git",
		"ACADEMIA_REPO_KEY=" + key, "ACADEMIA_REPO_KNOWN_HOSTS=" + hosts}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("server started")
	}
	if s := string(out); !strings.Contains(s, "ACADEMIA_REPO_URL") || !strings.Contains(s, "refused") {
		t.Fatalf("unclear error: %s", s)
	}
	if strings.Contains(string(out), pw) || strings.Contains(string(out), secret) {
		t.Fatalf("output holds a secret: %s", out)
	}
	for _, d := range []string{"vault", "state/tmp"} {
		if left, err := os.ReadDir(filepath.Join(dataDir, d)); err != nil || len(left) > 0 {
			t.Fatalf("%s holds %v, %v", d, left, err)
		}
	}
}
