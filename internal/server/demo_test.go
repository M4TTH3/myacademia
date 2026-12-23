package server

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDemo(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "d.html", "\uFEFF<p id=x>{{theme}} hi</p><script>1</script>", "", http.StatusCreated)
	ts.put(s, "", "n.md", "# N\n", "", http.StatusCreated)
	ts.put(s, "", "p.svg", "<svg/>", "", http.StatusCreated)
	ts.put(s, "", "big.html", strings.Repeat("x", maxDemo+1), "", http.StatusCreated)
	get := func(p string, header map[string]string) *http.Response {
		return ts.do(req{method: "GET", path: api("demo", p), session: s, header: header}).Result()
	}

	w := ts.do(req{method: "GET", path: api("demo", "d.html") + "?theme=dark", session: s, header: map[string]string{"Sec-Fetch-Dest": "iframe"}})
	expect(t, w, http.StatusOK)
	h := w.Result().Header
	for k, want := range map[string]string{
		"Content-Security-Policy": DemoCSP, "Connection-Allowlist": "()", "X-Frame-Options": "SAMEORIGIN",
		"Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff",
		"X-DNS-Prefetch-Control": "off",
	} {
		if h.Get(k) != want {
			t.Errorf("%s: %q", k, h.Get(k))
		}
	}
	if body := w.Body.String(); !strings.HasPrefix(body, "<!doctype html>\n<html data-theme=\"dark\">") ||
		!strings.HasSuffix(body, "</script>\n<p id=x>{{theme}} hi</p><script>1</script>") {
		t.Errorf("body: %s", body)
	}
	// Only the two themes reach the page.
	w = ts.do(req{method: "GET", path: api("demo", "d.html") + "?theme=%22%3E%3Cb%3E", session: s})
	if body := w.Body.String(); !strings.Contains(body, `<html data-theme="light">`) || strings.Contains(body, "><b>") {
		t.Errorf("theme: %.80s", body)
	}

	// It runs in a frame only, and nothing but a page is one.
	for _, dest := range []string{"document", "frame", "object", "embed", "empty", "script"} {
		if r := get("d.html", map[string]string{"Sec-Fetch-Dest": dest}); r.StatusCode != http.StatusForbidden || r.Header.Get("Content-Security-Policy") != appCSP {
			t.Errorf("%s: %d", dest, r.StatusCode)
		}
	}
	for p, want := range map[string]int{"n.md": 400, "p.svg": 400, "none.html": 404, "big.html": 413} {
		if r := get(p, nil); r.StatusCode != want {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	// A file served as a plain page still runs nothing.
	if r := ts.do(req{method: "GET", path: api("raw", "d.html"), session: s}).Result(); r.Header.Get("Content-Security-Policy") != SandboxCSP {
		t.Errorf("raw: %q", r.Header.Get("Content-Security-Policy"))
	}
}

// What the seal must and must not say, so an edit to it is noticed.
func TestDemoSeal(t *testing.T) {
	sandbox, rest, _ := strings.Cut(DemoCSP, ";")
	if sandbox != "sandbox allow-scripts" {
		t.Errorf("sandbox: %q", sandbox)
	}
	for _, d := range []string{"default-src 'none'", "webrtc 'block'", "form-action 'none'", "base-uri 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(rest, " "+d+";") && !strings.HasSuffix(rest, d) {
			t.Errorf("lacks %s", d)
		}
	}
	if regexp.MustCompile(`https?:|\*|blob:|unsafe-eval|-src[^;]*'self'|(script|connect|frame|worker|child)-src[^;]*data:`).MatchString(rest) {
		t.Errorf("lets something in: %s", rest)
	}
	if !strings.Contains(appCSP, "frame-src 'self';") {
		t.Error("the app lets a frame go to other sites")
	}
}

// A demo has the app's colours, which are written twice.
func TestDemoColours(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "styles", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	tokens := func(s, selector string) map[string]string {
		_, s, _ = strings.Cut(s, selector+"{")
		s, _, _ = strings.Cut(s, "}")
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`--([a-z0-9-]+):([^;]+);`).FindAllStringSubmatch(s, -1) {
			out[m[1]] = m[2]
		}
		return out
	}
	for selector, own := range map[string][]string{":root": {"blue", "teal", "amber", "red", "purple", "sans", "mono"}, `[data-theme="dark"]`: nil} {
		app, demo := tokens(string(css), selector), tokens(demoBase, selector)
		for _, k := range own {
			delete(demo, k)
		}
		if len(demo) < 10 {
			t.Fatalf("%s: %v", selector, demo)
		}
		for k, v := range demo {
			if app[k] != v {
				t.Errorf("%s --%s: %s, the app has %s", selector, k, v, app[k])
			}
		}
	}
}
