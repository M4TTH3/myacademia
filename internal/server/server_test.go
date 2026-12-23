package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"myacademia/internal/auth"
	"myacademia/internal/history"
	"myacademia/internal/index"
	"myacademia/internal/lease"
	"myacademia/internal/pdf"
	"myacademia/internal/schedule"
	"myacademia/internal/sessions"
	"myacademia/internal/skills"
	"myacademia/internal/store"
	"myacademia/internal/vault"
	"myacademia/internal/workspace"
)

const (
	testUser     = "alice"
	testPassword = "made-up-test-password-41"
)

// logBuffer can be read while an open stream still logs.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

type testServer struct {
	t    *testing.T
	s    *Server
	logs *logBuffer
	data *store.DataDir
	hist *history.History
}

const testMaxUpload = 2 << 20 // above maxKeyNote

func newTestServer(t *testing.T, mutate ...func(*Options)) *testServer {
	t.Helper()
	data, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { data.Close() })

	web := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(web, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", "<!doctype html><title>index</title>")
	write("app.js", "console.log('app')")
	write("assets/style.css", "body{}")
	write(".env", "SECRET=nope")
	os.WriteFile(filepath.Join(filepath.Dir(web), "outside.txt"), []byte("OUTSIDE-CONTENT"), 0o644)

	logs := &logBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	leases := lease.New(data.DB, lease.DefaultTTL)
	v, err := vault.Open(vault.Options{Dir: data.Vault, MaxFileSize: testMaxUpload, Leases: leases, Protected: skills.Protected()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	jj, err := history.LookJJ()
	if err != nil {
		t.Fatal(err)
	}
	repo, err := history.Open(context.Background(), jj, data.Vault, testMaxUpload)
	if err != nil {
		t.Fatal(err)
	}
	poppler, _ := pdf.Look()
	idx := index.New(data.DB, v, poppler, log)
	hist := history.New(repo, data.DB, v, log)
	sched := schedule.NewStore(data.DB, v, idx, log)
	v.Observe(idx.Apply)
	v.Observe(hist.Record)
	v.Observe(sched.Apply)
	ws := workspace.NewStore(data.DB, log)
	v.Observe(ws.Apply)
	o := Options{
		Logger:      log,
		Username:    testUser,
		Credentials: auth.NewCredentials(testUser, testPassword),
		Sessions:    auth.NewSessions(data.DB, auth.DefaultSessionTTL, []byte("test")),
		Keys:        auth.NewKeys(data.DB),
		Limiter:     auth.NewSignInLimiter(),
		FrontendDir: web,
		Vault:       v,
		Index:       idx,
		History:     hist,
		Leases:      leases,
		Schedule:    sched,
		Learning:    sessions.NewStore(data.DB, v, log),
		Workspaces:  ws,
		TempDir:     data.Temp,
	}
	for _, m := range mutate {
		m(&o)
	}
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return &testServer{t: t, s: s, logs: logs, data: data, hist: hist}
}

// req describes a test request.
type req struct {
	method, path string
	body         any               // marshalled to JSON unless a string
	header       map[string]string // extra headers
	session      *session          // send this session's cookie (and CSRF token)
	noCSRF       bool              // with session: omit the CSRF header
	key          string            // send as a bearer token
	remote       string            // RemoteAddr
}

type session struct {
	cookie *http.Cookie
	csrf   string
}

func (ts *testServer) do(r req) *httptest.ResponseRecorder {
	ts.t.Helper()
	var body io.Reader
	switch b := r.body.(type) {
	case nil:
	case string:
		body = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		body = bytes.NewReader(j)
	}
	hr := httptest.NewRequest(r.method, r.path, body)
	if r.body != nil {
		hr.Header.Set("Content-Type", "application/json")
	}
	if r.remote != "" {
		hr.RemoteAddr = r.remote
	}
	if r.session != nil {
		hr.AddCookie(r.session.cookie)
		if !r.noCSRF {
			hr.Header.Set(csrfHeader, r.session.csrf)
		}
	}
	if r.key != "" {
		hr.Header.Set("Authorization", "Bearer "+r.key)
	}
	for k, v := range r.header {
		hr.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	ts.s.ServeHTTP(w, hr)
	return w
}

func (ts *testServer) signIn() *session {
	ts.t.Helper()
	w := ts.do(req{method: "POST", path: "/api/auth/signin", body: signInRequest{testUser, testPassword}})
	if w.Code != http.StatusOK {
		ts.t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	var resp signInResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || resp.CSRFToken == "" {
		ts.t.Fatalf("sign-in gave cookies %v and %+v", cookies, resp)
	}
	return &session{cookie: cookies[0], csrf: resp.CSRFToken}
}

func (ts *testServer) createKey(s *session, name string, readOnly bool) (string, keyJSON) {
	ts.t.Helper()
	w := ts.do(req{method: "POST", path: "/api/keys", session: s, body: createKeyRequest{name, readOnly}})
	if w.Code != http.StatusCreated {
		ts.t.Fatalf("create key: %d %s", w.Code, w.Body)
	}
	var resp createKeyResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Token, resp.Key
}

func expect(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body)
	}
}

func TestSignInCookie(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	c := s.cookie
	if c.Name != "__Host-academia_session" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode ||
		c.Path != "/" || c.Domain != "" || c.MaxAge <= 0 {
		t.Fatalf("cookie = %+v", c)
	}
	if strings.Contains(c.Value, s.csrf) || len(c.Value) < 43 {
		t.Fatal("weak or related session token")
	}

	dev := newTestServer(t, func(o *Options) { o.PlainHTTP = true })
	c = dev.signIn().cookie
	if c.Name != "academia_session" || c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("plain-HTTP cookie = %+v", c)
	}
}

func TestSignInFailures(t *testing.T) {
	ts := newTestServer(t)
	bad := []any{
		signInRequest{testUser, "wrong"},
		signInRequest{"bob", testPassword},
		signInRequest{testPassword, testUser},
		signInRequest{"", ""},
	}
	for _, b := range bad {
		w := ts.do(req{method: "POST", path: "/api/auth/signin", body: b})
		expect(t, w, http.StatusUnauthorized)
		if len(w.Result().Cookies()) != 0 {
			t.Fatal("cookie set on failed sign-in")
		}
		if strings.Contains(w.Body.String(), testPassword) {
			t.Fatal("response echoes the password")
		}
	}
	// Malformed bodies are refused without counting as attempts.
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signin", body: "{"}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signin", body: `{"username":"a","password":"b","x":1}`}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signin", body: strings.Repeat(" ", 5000) + "{}"}), http.StatusRequestEntityTooLarge)
	w := ts.do(req{method: "POST", path: "/api/auth/signin", body: "{}", header: map[string]string{"Content-Type": "text/plain"}})
	expect(t, w, http.StatusUnsupportedMediaType)

	if strings.Contains(ts.logs.String(), testPassword) || strings.Contains(ts.logs.String(), "bob") {
		t.Fatalf("log mentions an attempted credential:\n%s", ts.logs)
	}
}

func TestSignInRateLimit(t *testing.T) {
	ts := newTestServer(t)
	attacker := "203.0.113.9:5555"
	for range 5 {
		expect(t, ts.do(req{method: "POST", path: "/api/auth/signin", remote: attacker, body: signInRequest{testUser, "guess"}}), http.StatusUnauthorized)
	}
	// The sixth failure starts the backoff. Now even the right password is refused.
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signin", remote: attacker, body: signInRequest{testUser, "guess"}}), http.StatusUnauthorized)
	w := ts.do(req{method: "POST", path: "/api/auth/signin", remote: attacker, body: signInRequest{testUser, testPassword}})
	expect(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("429 without Retry-After or with a cookie: %v", w.Header())
	}
	// Another address is unaffected.
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signin", remote: "198.51.100.1:1", body: signInRequest{testUser, testPassword}}), http.StatusOK)
}

func TestRateLimitBehindProxy(t *testing.T) {
	proxy := netip.MustParsePrefix("172.18.0.0/16")
	ts := newTestServer(t, func(o *Options) { o.TrustedProxies = []netip.Prefix{proxy} })
	from := func(client string) req {
		return req{method: "POST", path: "/api/auth/signin", remote: "172.18.0.5:40000",
			header: map[string]string{"X-Forwarded-For": client}, body: signInRequest{testUser, "guess"}}
	}
	for range 6 {
		ts.do(from("203.0.113.9"))
	}
	expect(t, ts.do(from("203.0.113.9")), http.StatusTooManyRequests)
	// A client spoofing its own X-Forwarded-For entry is still identified by
	// the address the proxy appended.
	expect(t, ts.do(from("198.51.100.1, 203.0.113.9")), http.StatusTooManyRequests)
	// Another client behind the same proxy can still sign in.
	r := from("198.51.100.2")
	r.body = signInRequest{testUser, testPassword}
	expect(t, ts.do(r), http.StatusOK)
}

func TestClientIP(t *testing.T) {
	s := &Server{trustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	cases := []struct{ remote, xff, want string }{
		{"192.0.2.1:80", "", "192.0.2.1"},
		{"192.0.2.1:80", "198.51.100.7", "192.0.2.1"}, // untrusted peer: header ignored
		{"10.0.0.2:80", "", "10.0.0.2"},
		{"10.0.0.2:80", "198.51.100.7", "198.51.100.7"},
		{"10.0.0.2:80", "1.2.3.4, 198.51.100.7, 10.0.0.9", "198.51.100.7"},
		{"10.0.0.2:80", "garbage", "10.0.0.2"},
		{"[::ffff:10.0.0.2]:80", "198.51.100.7", "198.51.100.7"},
		{"[2001:db8::1]:80", "", "2001:db8::1"},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := s.clientIP(r); got != tc.want {
			t.Errorf("clientIP(%s, %q) = %s, want %s", tc.remote, tc.xff, got, tc.want)
		}
	}
}

func TestMe(t *testing.T) {
	ts := newTestServer(t)
	expect(t, ts.do(req{method: "GET", path: "/api/auth/me"}), http.StatusUnauthorized)

	s := ts.signIn()
	w := ts.do(req{method: "GET", path: "/api/auth/me", session: s, noCSRF: true})
	expect(t, w, http.StatusOK)
	var me meResponse
	json.Unmarshal(w.Body.Bytes(), &me)
	if me.Username != testUser || me.Via != auth.ViaSession || me.CSRFToken != s.csrf {
		t.Fatalf("me = %+v", me)
	}

	token, _ := ts.createKey(s, "laptop", true)
	w = ts.do(req{method: "GET", path: "/api/auth/me", key: token})
	expect(t, w, http.StatusOK)
	me = meResponse{}
	json.Unmarshal(w.Body.Bytes(), &me)
	if me.Via != auth.ViaKey || me.KeyName != "laptop" || !me.ReadOnly || me.CSRFToken != "" {
		t.Fatalf("me with key = %+v", me)
	}
}

// Every route but these four refuses a caller who is not signed in.
func TestRoutesNeedSignIn(t *testing.T) {
	ts := newTestServer(t)
	open := []string{"GET /api/health", "POST /api/auth/signin", "/api/", "/"}
	fill := strings.NewReplacer("{path...}", "a.md", "{id}", "1", "{name}", "x")
	var public []string
	for _, pattern := range Routes() {
		if slices.Contains(open, pattern) {
			public = append(public, pattern)
			continue
		}
		method, path, ok := strings.Cut(pattern, " ")
		if !ok {
			method, path = "POST", pattern
		}
		if w := ts.do(req{method: method, path: fill.Replace(path)}); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a sign-in: %d %s", pattern, w.Code, w.Body)
		}
	}
	if len(public) != len(open) {
		t.Errorf("open routes: %v", public)
	}
}

func TestCSRF(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	body := createKeyRequest{Name: "k"}

	expect(t, ts.do(req{method: "POST", path: "/api/keys", session: s, noCSRF: true, body: body}), http.StatusForbidden)
	bad := &session{cookie: s.cookie, csrf: s.csrf + "x"}
	expect(t, ts.do(req{method: "POST", path: "/api/keys", session: bad, body: body}), http.StatusForbidden)
	other := ts.signIn()
	mixed := &session{cookie: s.cookie, csrf: other.csrf}
	expect(t, ts.do(req{method: "POST", path: "/api/keys", session: mixed, body: body}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signout", session: s, noCSRF: true}), http.StatusForbidden)

	// A browser's cross-site request is refused even with the token.
	cross := req{method: "POST", path: "/api/keys", session: s, body: body,
		header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}}
	expect(t, ts.do(cross), http.StatusForbidden)

	// Same-origin with the token works.
	same := req{method: "POST", path: "/api/keys", session: s, body: body,
		header: map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://example.com"}}
	expect(t, ts.do(same), http.StatusCreated)
}

func TestAPIKeysFlow(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()

	w := ts.do(req{method: "GET", path: "/api/keys", session: s})
	expect(t, w, http.StatusOK)
	if strings.TrimSpace(w.Body.String()) != `{"keys":[]}` {
		t.Fatalf("empty list = %s", w.Body)
	}

	expect(t, ts.do(req{method: "POST", path: "/api/keys", session: s, body: createKeyRequest{Name: " "}}), http.StatusBadRequest)

	token, key := ts.createKey(s, "claude-desktop", false)
	if !strings.HasPrefix(token, auth.KeyPrefix) || key.Name != "claude-desktop" || key.LastUsedAt != nil {
		t.Fatalf("created %q %+v", token, key)
	}

	expect(t, ts.do(req{method: "GET", path: "/api/auth/me", key: token}), http.StatusOK)

	w = ts.do(req{method: "GET", path: "/api/keys", session: s})
	if strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), token[len(auth.KeyPrefix):]) {
		t.Fatal("list shows the token")
	}
	var list struct{ Keys []keyJSON }
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Keys) != 1 || list.Keys[0].LastUsedAt == nil || list.Keys[0].ReadOnly {
		t.Fatalf("list = %s", w.Body)
	}

	// A key cannot manage keys or sign out, even a read-write one.
	expect(t, ts.do(req{method: "GET", path: "/api/keys", key: token}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/keys", key: token, body: createKeyRequest{Name: "x"}}), http.StatusForbidden)
	expect(t, ts.do(req{method: "DELETE", path: "/api/keys/1", key: token}), http.StatusForbidden)
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signout", key: token}), http.StatusForbidden)

	// A bad Authorization header is refused even with a good cookie.
	for _, h := range []string{"Bearer nope", "Bearer", "Basic " + token, token} {
		r := req{method: "GET", path: "/api/auth/me", session: s, header: map[string]string{"Authorization": h}}
		w := ts.do(r)
		expect(t, w, http.StatusUnauthorized)
		if strings.Contains(w.Body.String(), token) {
			t.Fatal("response echoes the key")
		}
	}

	// Revoke.
	expect(t, ts.do(req{method: "DELETE", path: "/api/keys/999", session: s}), http.StatusNotFound)
	expect(t, ts.do(req{method: "DELETE", path: "/api/keys/abc", session: s}), http.StatusNotFound)
	expect(t, ts.do(req{method: "DELETE", path: "/api/keys/1", session: s, noCSRF: true}), http.StatusForbidden)
	expect(t, ts.do(req{method: "DELETE", path: "/api/keys/1", session: s}), http.StatusNoContent)
	expect(t, ts.do(req{method: "GET", path: "/api/auth/me", key: token}), http.StatusUnauthorized)

	if strings.Contains(ts.logs.String(), token) {
		t.Fatal("log contains the key")
	}
}

func TestReadOnlyKey(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	roToken, _ := ts.createKey(s, "reader", true)
	rwToken, _ := ts.createKey(s, "writer", false)

	// The guard itself, on a stand-in route, for every method.
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := ts.s.requireAuth(signedIn, ok)
	call := func(method, key string) int {
		r := httptest.NewRequest(method, "/api/thing", nil)
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, m := range []string{"GET", "HEAD", "OPTIONS"} {
		if c := call(m, roToken); c != http.StatusTeapot {
			t.Errorf("read-only %s: %d", m, c)
		}
	}
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if c := call(m, roToken); c != http.StatusForbidden {
			t.Errorf("read-only %s: %d, want 403", m, c)
		}
		if c := call(m, rwToken); c != http.StatusTeapot {
			t.Errorf("read-write %s: %d", m, c)
		}
	}
}

func TestSignOut(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	w := ts.do(req{method: "POST", path: "/api/auth/signout", session: s})
	expect(t, w, http.StatusNoContent)
	cleared := w.Result().Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
		t.Fatalf("sign-out cookie = %+v", cleared)
	}
	expect(t, ts.do(req{method: "GET", path: "/api/auth/me", session: s}), http.StatusUnauthorized)
	expect(t, ts.do(req{method: "POST", path: "/api/auth/signout", session: s}), http.StatusUnauthorized)
}

func TestStatic(t *testing.T) {
	ts := newTestServer(t)
	html := map[string]string{"Accept": "text/html,application/xhtml+xml"}
	cases := []struct {
		path   string
		header map[string]string
		code   int
		body   string
	}{
		{"/", nil, 200, "<title>index</title>"},
		{"/app.js", nil, 200, "console.log"},
		{"/assets/style.css", nil, 200, "body{}"},
		{"/notes/CS101/Lectures.md", html, 200, "<title>index</title>"}, // SPA route
		{"/sessions/42", html, 200, "<title>index</title>"},
		{"/missing.js", nil, 404, ""},
		{"/.env", nil, 404, ""},
		{"/.env", html, 200, "<title>index</title>"}, // a navigation gets the app, not the file
		{"/../outside.txt", nil, 307, ""},            // the mux redirects to the cleaned path, which is not found
		{"/assets/../../outside.txt", nil, 307, ""},
		{"/outside.txt", nil, 404, ""},
		{"/assets", nil, 404, ""}, // directories are not listed
	}
	for _, tc := range cases {
		w := ts.do(req{method: "GET", path: tc.path, header: tc.header})
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("GET %s: %d %q", tc.path, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "SECRET") || strings.Contains(w.Body.String(), "OUTSIDE-CONTENT") {
			t.Errorf("GET %s leaked a file", tc.path)
		}
	}
	for p, want := range map[string]string{
		"/":                 "no-cache",
		"/app.js":           "no-cache",
		"/assets/style.css": "public, max-age=31536000, immutable",
	} {
		if got := ts.do(req{method: "GET", path: p}).Header().Get("Cache-Control"); got != want {
			t.Errorf("GET %s: Cache-Control %q, want %q", p, got, want)
		}
	}
}

func TestSymlinkOutOfFrontend(t *testing.T) {
	ts := newTestServer(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(outside, []byte("OUTSIDE-CONTENT"), 0o644)
	if err := os.Symlink(outside, filepath.Join(ts.s.frontend.Name(), "link.txt")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	w := ts.do(req{method: "GET", path: "/link.txt"})
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "OUTSIDE-CONTENT") {
		t.Fatalf("symlink escaped the frontend directory: %d %s", w.Code, w.Body)
	}
}

func TestSecurityHeaders(t *testing.T) {
	ts := newTestServer(t)
	for _, path := range []string{"/", "/api/health", "/api/auth/me", "/api/nope"} {
		h := ts.do(req{method: "GET", path: path}).Header()
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "script-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("%s: CSP allows unsafe scripts or styles", path)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" ||
			h.Get("Referrer-Policy") == "" || h.Get("Strict-Transport-Security") == "" {
			t.Errorf("%s: headers = %v", path, h)
		}
		if strings.HasPrefix(path, "/api/") && h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: API response is cacheable", path)
		}
	}
	dev := newTestServer(t, func(o *Options) { o.PlainHTTP = true })
	if dev.do(req{method: "GET", path: "/"}).Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS sent in plain-HTTP mode")
	}
	if !strings.HasPrefix(SandboxCSP, "sandbox;") || strings.Contains(SandboxCSP, "allow-same-origin") {
		t.Error("SandboxCSP must sandbox without allow-same-origin")
	}
}

func TestAPINotFound(t *testing.T) {
	ts := newTestServer(t)
	for _, m := range []string{"GET", "POST", "PUT"} {
		w := ts.do(req{method: m, path: "/api/nope", header: map[string]string{"Accept": "text/html"}})
		expect(t, w, http.StatusNotFound)
		if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s /api/nope is not JSON", m)
		}
	}
}

func TestRequestLog(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	token, _ := ts.createKey(s, "laptop", false)
	ts.logs.Reset()

	ts.do(req{method: "GET", path: "/api/auth/me?password=" + testPassword, key: token,
		header: map[string]string{"Cookie": "x=" + testPassword}})
	ts.do(req{method: "GET", path: "/api/auth/me", session: s})

	var lines []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(ts.logs.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %s", line)
		}
		lines = append(lines, m)
	}
	if len(lines) != 2 {
		t.Fatalf("want 2 log lines, got:\n%s", ts.logs)
	}
	if lines[0]["route"] != "GET /api/auth/me" || lines[0]["actor"] != "key:laptop" || lines[0]["path"] != "/api/auth/me" ||
		lines[0]["status"] != float64(200) {
		t.Errorf("log line = %v", lines[0])
	}
	if lines[1]["actor"] != "web" {
		t.Errorf("log line = %v", lines[1])
	}
	for _, secret := range []string{testPassword, token, s.cookie.Value, s.csrf} {
		if strings.Contains(ts.logs.String(), secret) {
			t.Fatalf("log contains a secret:\n%s", ts.logs)
		}
	}
}

func TestPanicIsLoggedWithoutValue(t *testing.T) {
	ts := newTestServer(t)
	h := ts.s.logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom " + testPassword)
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/x", nil))
	expect(t, w, http.StatusInternalServerError)
	if strings.Contains(ts.logs.String(), testPassword) || !strings.Contains(ts.logs.String(), `"panic"`) {
		t.Fatalf("panic log:\n%s", ts.logs)
	}

	// A panic after the response started aborts the connection, and the
	// request is still logged.
	h = ts.s.logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		panic("late")
	}))
	func() {
		defer func() {
			if v := recover(); v != http.ErrAbortHandler {
				t.Errorf("recovered %v, want http.ErrAbortHandler", v)
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/late", nil))
	}()
	if !strings.Contains(ts.logs.String(), `"path":"/late"`) {
		t.Fatalf("aborted request not logged:\n%s", ts.logs)
	}
}

func TestNewRequiresIndex(t *testing.T) {
	_, err := New(Options{
		Logger: slog.New(slog.DiscardHandler), Username: "u",
		Sessions: &auth.Sessions{}, Keys: &auth.Keys{}, Limiter: auth.NewSignInLimiter(),
		FrontendDir: t.TempDir(),
	})
	if err == nil {
		t.Fatal("started without index.html")
	}
}
