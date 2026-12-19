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
