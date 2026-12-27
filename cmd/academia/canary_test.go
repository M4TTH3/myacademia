package main

// The canary test is the standing secrets test. It runs the
// real server in a child process with a canary username and password,
// drives every endpoint, then searches everything the server wrote or sent
// for the password, the raw API keys and the raw session tokens. None may
// appear.
//
// To extend it:
//
//   - New feature: add an entry to `exercises` that drives it through h.do.
//     Every route in server.Routes() must be hit, or the test fails.
//   - New secret (a token the feature hands out): pass it to h.addSecret.
//   - New place the server writes or sends data: add an entry to `sources`
//     that returns its contents as artifacts. Decompress archives first, as
//     a raw scan of a zip misses deflated text.
//
// The canary is never saved as file content, since saved content is meant
// to be kept. It goes where it must not be recorded: a stale base hash, a
// version id, a search query, headers and query strings.

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"myacademia/internal/server"
)

// runMainEnv makes the test binary run main() instead of the tests.
const runMainEnv = "ACADEMIA_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// exercises run in order against one server.
var exercises = []struct {
	name string
	run  func(h *harness)
}{
	{"public endpoints and the frontend", exercisePublic},
	{"sign in", exerciseSignIn},
	{"API keys", exerciseAPIKeys},
	{"credentials sent in the wrong places", exerciseMisplacedCredentials},
	{"sign out and in again", exerciseSignOutAndIn},
	{"vault files", exerciseVaultFiles},
	{"edit leases", exerciseLeases},
	{"uploads", exerciseUploads},
	{"downloads and zips", exerciseDownloads},
	{"search, links and the index", exerciseSearch},
	{"history", exerciseHistory},
	{"read-only key on the vault", exerciseReadOnlyVault},
	{"schedule and calendar feed", exerciseSchedule},
	{"live event stream", exerciseEvents},
	{"MCP endpoint and served skills", exerciseMCP},
	{"learning sessions and the built-in skill", exerciseSessions},
	{"failed sign-ins up to the rate limit", exerciseFailedSignIns},
}

// sources are everything the server wrote or sent, to be searched.
var sources = []struct {
	name    string
	collect func(h *harness) []artifact
}{
	{"server log", func(h *harness) []artifact { return []artifact{{where: "server log", data: h.logs.bytes()}} }},
	{"data directory", collectDataDir},
	{"responses", func(h *harness) []artifact { return h.responses }},
	{"zips, decompressed", func(h *harness) []artifact { return h.unzipped }},
	{"jj history", collectHistory},
}

func TestCanary(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server")
	}
	h := startServer(t)
	for _, ex := range exercises {
		h.step = ex.name
		ex.run(h)
	}
	h.step = ""

	h.scan("while running")
	h.stop()
	h.scan("after shutdown")
	h.checkEveryRouteHit()
}

// ---- exercises ----

func exercisePublic(h *harness) {
	h.expect(request{method: "GET", path: "/api/health"}, 200)
	h.expect(request{method: "GET", path: "/"}, 200)
	h.expect(request{method: "GET", path: "/app.js"}, 200)
	h.expect(request{method: "GET", path: "/style.css"}, 200)
	h.expect(request{method: "GET", path: "/notes/CS101/Lectures.md", header: map[string]string{"Accept": "text/html"}}, 200)
	h.expect(request{method: "GET", path: "/missing.js"}, 404)
	h.expect(request{method: "POST", path: "/"}, 405)
	h.expect(request{method: "GET", path: "/api/no-such-endpoint"}, 404)
	h.expect(request{method: "GET", path: "/api/auth/me"}, 401)
}

func exerciseSignIn(h *harness) {
	h.signIn()
	h.expect(request{method: "GET", path: "/api/auth/me", session: true}, 200)
}

func exerciseAPIKeys(h *harness) {
	rw := h.createKey("canary read-write", false)
	ro := h.createKey("canary read-only", true)
	h.expect(request{method: "GET", path: "/api/keys", session: true}, 200)

	// Use both keys.
	h.expect(request{method: "GET", path: "/api/auth/me", key: rw.token}, 200)
	h.expect(request{method: "GET", path: "/api/auth/me", key: ro.token}, 200)
	h.expect(request{method: "HEAD", path: "/api/auth/me", key: ro.token}, 200)

	// Keys cannot manage keys or sign out. A read-only key is refused first
	// for being a key on a session-only route.
	for _, k := range []string{rw.token, ro.token} {
		h.expect(request{method: "GET", path: "/api/keys", key: k}, 403)
		h.expect(request{method: "POST", path: "/api/keys", key: k, body: map[string]any{"name": "x"}}, 403)
		h.expect(request{method: "DELETE", path: fmt.Sprintf("/api/keys/%d", rw.id), key: k}, 403)
		h.expect(request{method: "POST", path: "/api/auth/signout", key: k}, 403)
	}

	// CSRF: the cookie alone is not enough.
	h.expect(request{method: "POST", path: "/api/keys", session: true, noCSRF: true, body: map[string]any{"name": "x"}}, 403)
	h.expect(request{method: "POST", path: "/api/keys", session: true, body: map[string]any{"name": "x"},
		header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}}, 403)
	h.expect(request{method: "POST", path: "/api/keys", session: true, body: map[string]any{"name": ""}}, 400)

	// Revoke the read-write key, and it stops working.
	h.expect(request{method: "DELETE", path: fmt.Sprintf("/api/keys/%d", rw.id), session: true}, 204)
	h.expect(request{method: "DELETE", path: fmt.Sprintf("/api/keys/%d", rw.id), session: true}, 404)
	h.expect(request{method: "GET", path: "/api/auth/me", key: rw.token}, 401)
	h.expect(request{method: "GET", path: "/api/keys", session: true}, 200)
}

func exerciseMisplacedCredentials(h *harness) {
	pw := h.password
	basic := base64.StdEncoding.EncodeToString([]byte(h.username + ":" + pw))
	h.addSecret("password as HTTP Basic credentials", basic)

	h.expect(request{method: "GET", path: "/api/auth/me", header: map[string]string{"Authorization": "Bearer " + pw}}, 401)
	h.expect(request{method: "GET", path: "/api/auth/me", header: map[string]string{"Authorization": "Basic " + basic}}, 401)
	h.expect(request{method: "GET", path: "/api/auth/me", header: map[string]string{"Authorization": pw}}, 401)
	h.expect(request{method: "GET", path: "/api/auth/me?password=" + url.QueryEscape(pw) + "&key=" + url.QueryEscape(pw)}, 401)
	h.expect(request{method: "GET", path: "/api/auth/me", header: map[string]string{"Cookie": "__Host-academia_session=" + url.QueryEscape(pw)}}, 401)
	h.expect(request{method: "GET", path: "/api/auth/me", header: map[string]string{"X-Api-Key": pw}}, 401)
	h.expect(request{method: "POST", path: "/api/auth/signout", session: true, header: map[string]string{"X-CSRF-Token": pw}}, 403)

	// Sign-in bodies the server refuses before checking them.
	creds := map[string]any{"username": h.username, "password": pw}
	h.expect(request{method: "POST", path: "/api/auth/signin", body: creds, header: map[string]string{"Content-Type": "text/plain"}}, 415)
	h.expect(request{method: "POST", path: "/api/auth/signin", body: map[string]any{"username": h.username, "password": pw, "remember": pw}}, 400)
	h.expect(request{method: "POST", path: "/api/auth/signin", raw: `{"username":"` + h.username + `","password":"` + pw + `"`}, 400)
	h.expect(request{method: "POST", path: "/api/auth/signin", body: map[string]any{"password": pw + strings.Repeat("x", 5000)}}, 413)
}

func exerciseSignOutAndIn(h *harness) {
	h.expect(request{method: "POST", path: "/api/auth/signout", session: true}, 204)
	h.expect(request{method: "GET", path: "/api/auth/me", session: true}, 401)
	h.expect(request{method: "GET", path: "/api/keys", session: true}, 401)
	// A second session stays live, so its hash is in the database at the scan.
	h.signIn()
	h.expect(request{method: "GET", path: "/api/auth/me", session: true}, 200)
}

func exerciseFailedSignIns(h *harness) {
	pw := h.password
	wrong := []map[string]any{
		{"username": h.username, "password": pw + "x"},
		{"username": pw, "password": h.username}, // password typed in the username field
		{"username": pw, "password": pw},
		{"username": "", "password": pw},
		{"username": h.username, "password": ""},
		{"username": strings.ToUpper(h.username), "password": pw},
	}
	for _, body := range wrong {
		h.expect(request{method: "POST", path: "/api/auth/signin", body: body}, 401)
	}
	// Locked out now: even the right password is refused, unchecked.
	h.expect(request{method: "POST", path: "/api/auth/signin", body: map[string]any{"username": h.username, "password": pw}}, 429)
}

// ---- harness ----

type harness struct {
	t        *testing.T
	step     string
	base     string
	dataDir  string
	cmd      *exec.Cmd
	exited   chan error
	stopped  bool
	logs     *lockedBuffer
	username string
	password string

	session *http.Cookie
	csrf    string
	signIns int

	secrets   []secret
	responses []artifact
	unzipped  []artifact // every entry of every zip downloaded
	client    *http.Client
	agent     string // a read-write API key, used as "an agent"
	reader    string // a read-only API key
}

type secret struct{ name, value string }

type artifact struct {
	where string
	data  []byte
	allow string // a secret this artifact is meant to carry, such as a new key in its creation response
}

type key struct {
	id    int64
	token string
}

type request struct {
	method, path string
	body         any               // sent as JSON
	raw          string            // sent as is, as JSON
	header       map[string]string // extra headers, may override Content-Type
	session      bool              // send the session cookie and CSRF token
	noCSRF       bool              // with session: leave out the CSRF token
	key          string            // send as a bearer token
}

// startServer starts the server with canary credentials. extra flags are
// appended, so they override the defaults below.
func startServer(t *testing.T, extra ...string) *harness {
	t.Helper()
	return startServerWith(t, nil, extra...)
}

// startServerWith adds env to the server's environment, or replaces it there.
func startServerWith(t *testing.T, env []string, extra ...string) *harness {
	t.Helper()
	frontend, err := filepath.Abs(filepath.Join("..", "..", "testdata", "frontend"))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		t:        t,
		dataDir:  filepath.Join(t.TempDir(), "data"),
		logs:     &lockedBuffer{},
		exited:   make(chan error, 1),
		username: "canary-user-" + rand.Text()[:8],
		// Characters that change under URL, JSON and HTML escaping, so the
		// escaped forms are searched for too.
		password: "canary-pw-" + rand.Text() + "-ü&+/=?\"<>",
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	h.addSecret("password", h.password)

	// A repository to push to that refuses the connection, with a canary
	// deploy key that must never be read or repeated.
	repoDir := t.TempDir()
	deployKey := "-----BEGIN OPENSSH PRIVATE KEY-----\ncanary-deploy-key-" + rand.Text() + "\n-----END OPENSSH PRIVATE KEY-----\n"
	h.addSecret("deploy key", strings.TrimSpace(strings.Split(deployKey, "\n")[1]))
	keyFile, hostsFile := filepath.Join(repoDir, "repo-key"), filepath.Join(repoDir, "known_hosts")
	if os.WriteFile(keyFile, []byte(deployKey), 0o600) != nil || os.WriteFile(hostsFile, []byte("[127.0.0.1]:1 ssh-ed25519 AAAA\n"), 0o600) != nil {
		t.Fatal("write the repository key")
	}

	// The server does not start with an empty vault and that repository.
	if env == nil {
		if err := os.MkdirAll(filepath.Join(h.dataDir, "vault", ".trash"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// A short sync interval, so timed commits happen while the test runs.
	args := append([]string{"-listen", "127.0.0.1:0", "-data", h.dataDir, "-frontend", frontend,
		"-sync-interval", "1s", "-max-upload-mb", "2"}, extra...)
	cmd := exec.Command(os.Args[0], args...)
	// A clean environment: a developer's real credentials must not leak in.
	cmd.Env = append([]string{
		runMainEnv + "=1",
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"ACADEMIA_USERNAME=" + h.username,
		"ACADEMIA_PASSWORD=" + h.password,
		"ACADEMIA_REPO_URL=ssh://git@127.0.0.1:1/canary/vault.git",
		"ACADEMIA_REPO_KEY=" + keyFile,
		"ACADEMIA_REPO_KNOWN_HOSTS=" + hostsFile,
	}, env...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h.cmd = cmd

	addr := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line := sc.Bytes()
			h.logs.write(append(slices.Clone(line), '\n'))
			var m struct{ Msg, Addr string }
			if json.Unmarshal(line, &m) == nil && m.Msg == "listening" {
				addr <- m.Addr
			}
		}
		h.exited <- cmd.Wait()
	}()
	t.Cleanup(func() {
		if !h.stopped {
			h.cmd.Process.Kill()
		}
	})

	select {
	case a := <-addr:
		h.base = "http://" + a
	case err := <-h.exited:
		t.Fatalf("server exited at startup: %v\n%s", err, h.logs.bytes())
	case <-time.After(30 * time.Second):
		t.Fatalf("server did not start:\n%s", h.logs.bytes())
	}
	return h
}

func (h *harness) stop() {
	h.t.Helper()
	h.stopped = true
	h.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case err := <-h.exited:
		if err != nil {
			h.t.Fatalf("server exited with %v\n%s", err, h.logs.bytes())
		}
	case <-time.After(15 * time.Second):
		h.t.Fatal("server did not shut down")
	}
}

// addSecret registers a value that must never appear anywhere.
func (h *harness) addSecret(name, value string) {
	h.secrets = append(h.secrets, secret{name, value})
}

// do sends a request and records the response body and headers. Set-Cookie
// is left out of the recorded headers: carrying the session token there is
// its job.
func (h *harness) do(r request) (*http.Response, []byte) {
	h.t.Helper()
	var body io.Reader
	switch {
	case r.raw != "":
		body = strings.NewReader(r.raw)
	case r.body != nil:
		j, err := json.Marshal(r.body)
		if err != nil {
			h.t.Fatal(err)
		}
		body = bytes.NewReader(j)
	}
	req, err := http.NewRequest(r.method, h.base+r.path, body)
	if err != nil {
		h.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.session && h.session != nil {
		req.AddCookie(h.session)
		if !r.noCSRF {
			req.Header.Set("X-CSRF-Token", h.csrf)
		}
	}
	if r.key != "" {
		req.Header.Set("Authorization", "Bearer "+r.key)
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatalf("[%s] %s %s: %v", h.step, r.method, r.path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}

	where := fmt.Sprintf("response to %s %s (%s)", r.method, r.path, h.step)
	headers := resp.Header.Clone()
	headers.Del("Set-Cookie")
	var hb bytes.Buffer
	headers.Write(&hb)
	h.responses = append(h.responses, artifact{where: where + " body", data: data}, artifact{where: where + " headers", data: hb.Bytes()})
	return resp, data
}

// expect sends a request and fails unless it gets status.
func (h *harness) expect(r request, status int) (*http.Response, []byte) {
	h.t.Helper()
	resp, data := h.do(r)
	if resp.StatusCode != status {
		h.t.Fatalf("[%s] %s %s: status %d, want %d: %s", h.step, r.method, r.path, resp.StatusCode, status, data)
	}
	return resp, data
}

func (h *harness) signIn() {
	h.t.Helper()
	resp, data := h.expect(request{method: "POST", path: "/api/auth/signin",
		body: map[string]any{"username": h.username, "password": h.password}}, 200)
	var out struct{ CSRFToken string }
	json.Unmarshal(data, &out)
	cookies := resp.Cookies()
	if len(cookies) != 1 || out.CSRFToken == "" {
		h.t.Fatalf("sign-in gave cookies %v and body %s", cookies, data)
	}
	c := cookies[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || !strings.HasPrefix(c.Name, "__Host-") {
		h.t.Fatalf("session cookie attributes: %+v", c)
	}
	h.session = &http.Cookie{Name: c.Name, Value: c.Value}
	h.csrf = out.CSRFToken
	h.signIns++
	h.addSecret(fmt.Sprintf("session token from sign-in %d", h.signIns), c.Value)
}

func (h *harness) createKey(name string, readOnly bool) key {
	h.t.Helper()
	_, data := h.expect(request{method: "POST", path: "/api/keys", session: true,
		body: map[string]any{"name": name, "readOnly": readOnly}}, 201)
	var out struct {
		Key   struct{ ID int64 }
		Token string
	}
	if err := json.Unmarshal(data, &out); err != nil || out.Token == "" {
		h.t.Fatalf("create key: %s", data)
	}
	h.addSecret("API key "+name, out.Token)
	// The response that hands out the key is the one place it may appear.
	h.responses[len(h.responses)-2].allow = out.Token
	return key{out.Key.ID, out.Token}
}

// scan searches every source for every secret, in several encodings.
func (h *harness) scan(stage string) {
	h.t.Helper()
	var arts []artifact
	for _, src := range sources {
		for _, a := range src.collect(h) {
			a.where = src.name + ": " + a.where
			arts = append(arts, a)
		}
	}
	if len(arts) == 0 {
		h.t.Fatal("nothing to scan")
	}
	found := 0
	for _, s := range h.secrets {
		for form, v := range encodings(s.value) {
			for _, a := range arts {
				if a.allow == s.value {
					continue
				}
				if i := bytes.Index(a.data, []byte(v)); i >= 0 {
					found++
					h.t.Errorf("%s: %s (%s) found in %s at byte %d", stage, s.name, form, a.where, i)
				}
			}
		}
	}
	h.t.Logf("%s: searched %d artifacts (%d bytes) for %d secrets; %d found",
		stage, len(arts), totalBytes(arts), len(h.secrets), found)
}

// encodings are the forms a leaked secret might take, without duplicates.
func encodings(v string) map[string]string {
	b := []byte(v)
	htmlSafeJSON, _ := json.Marshal(v)
	var plainJSON bytes.Buffer
	enc := json.NewEncoder(&plainJSON)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
	forms := []struct{ name, value string }{
		{"raw", v},
		{"JSON-escaped", strings.Trim(string(htmlSafeJSON), `"`)},
		{"JSON-escaped without HTML escaping", strings.Trim(strings.TrimSpace(plainJSON.String()), `"`)},
		{"Go-quoted", strings.Trim(fmt.Sprintf("%q", v), `"`)},
		{"HTML-escaped", html.EscapeString(v)},
		{"query-escaped", url.QueryEscape(v)},
		{"path-escaped", url.PathEscape(v)},
		{"base64", base64.StdEncoding.EncodeToString(b)},
		{"unpadded base64", base64.RawStdEncoding.EncodeToString(b)},
		{"base64url", base64.URLEncoding.EncodeToString(b)},
		{"unpadded base64url", base64.RawURLEncoding.EncodeToString(b)},
		{"hex", hex.EncodeToString(b)},
		{"upper-case hex", strings.ToUpper(hex.EncodeToString(b))},
	}
	out := map[string]string{}
	seen := map[string]bool{}
	for _, f := range forms {
		if !seen[f.value] {
			seen[f.value] = true
			out[f.name] = f.value
		}
	}
	return out
}

func (h *harness) checkEveryRouteHit() {
	h.t.Helper()
	hit := map[string]bool{}
	for line := range bytes.SplitSeq(h.logs.bytes(), []byte("\n")) {
		var m struct{ Msg, Route string }
		if json.Unmarshal(line, &m) == nil && m.Msg == "request" {
			hit[m.Route] = true
		}
	}
	for _, r := range server.Routes() {
		if !hit[r] {
			h.t.Errorf("route %q was not exercised; add it to an exercise", r)
		}
	}
}

func collectDataDir(h *harness) []artifact {
	var arts []artifact
	err := filepath.WalkDir(h.dataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(h.dataDir, p)
		arts = append(arts, artifact{where: rel, data: data})
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if !slices.ContainsFunc(arts, func(a artifact) bool { return strings.HasSuffix(a.where, "academia.db") }) {
		h.t.Fatal("database file not found in the data directory")
	}
	return arts
}

func totalBytes(arts []artifact) int {
	n := 0
	for _, a := range arts {
		n += len(a.data)
	}
	return n
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) write(p []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p)
}

func (b *lockedBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.buf.Bytes())
}
