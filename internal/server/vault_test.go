package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"myacademia/internal/history"
	"myacademia/internal/vault"
)

// api builds /api/<route>/<vault path> with each segment escaped.
func api(route, p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return "/api/" + route + "/" + strings.Join(segs, "/")
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	return v
}

type fileResp struct {
	Path, Type, Hash, Kind, ContentType string
	Size                                int64
	Text                                *string
	Created                             bool
	Lease                               *struct{ Holder string }
	Entries                             []vault.Entry
}

// put writes content to p as the session and returns the new hash.
func (ts *testServer) put(s *session, key, p, content, base string, status int) fileResp {
	ts.t.Helper()
	w := ts.do(req{method: "PUT", path: api("files", p), session: s, key: key,
		body: map[string]string{"content": content, "baseHash": base}})
	expect(ts.t, w, status)
	return decode[fileResp](ts.t, w)
}

func TestFileLifecycle(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()

	created := ts.put(s, "", "Fall 2026/CS451/Q&A.md", "# Q&A\nQ. why?", "", http.StatusCreated)
	if !created.Created || created.Hash != vault.HashBytes([]byte("# Q&A\nQ. why?")) {
		t.Fatalf("create: %+v", created)
	}
	got := decode[fileResp](t, ts.do(req{method: "GET", path: api("files", "Fall 2026/CS451/Q&A.md"), session: s}))
	if got.Hash != created.Hash || got.Text == nil || *got.Text != "# Q&A\nQ. why?" || got.Kind != "markdown" {
		t.Fatalf("read: %+v", got)
	}

	// Conflicts carry the current hash and never echo what was sent.
	w := ts.do(req{method: "PUT", path: api("files", "Fall 2026/CS451/Q&A.md"), session: s,
		body: map[string]string{"content": "x", "baseHash": "stale-hash-sent-by-client"}})
	expect(t, w, http.StatusConflict)
	p := decode[problem](t, w)
	if p.Code != "conflict" || p.CurrentHash != created.Hash || strings.Contains(w.Body.String(), "stale-hash-sent-by-client") {
		t.Fatalf("conflict: %s", w.Body)
	}
	w = ts.do(req{method: "PUT", path: api("files", "Fall 2026/CS451/Q&A.md"), session: s, body: map[string]string{"content": "x"}})
	expect(t, w, http.StatusConflict)
	if p := decode[problem](t, w); p.Code != "exists" || p.CurrentHash != created.Hash {
		t.Fatalf("exists: %s", w.Body)
	}
	updated := ts.put(s, "", "Fall 2026/CS451/Q&A.md", "# Q&A\nQ. why?\nA. because", created.Hash, http.StatusOK)

	// Folders.
	expect(t, ts.do(req{method: "POST", path: api("folders", "Fall 2026/CS451/Slides"), session: s}), http.StatusCreated)
	expect(t, ts.do(req{method: "POST", path: api("folders", "Fall 2026/CS451/Slides"), session: s}), http.StatusConflict)
	root := decode[fileResp](t, ts.do(req{method: "GET", path: "/api/files/", session: s}))
	if root.Type != "folder" || len(root.Entries) != 1 || root.Entries[0].Name != "Fall 2026" {
		t.Fatalf("root: %+v", root)
	}

	// Move needs the hash, and the old path is gone after.
	mv := map[string]string{"from": "Fall 2026/CS451/Q&A.md", "to": "Fall 2026/CS451/Questions.md"}
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: mv}), http.StatusConflict)
	mv["baseHash"] = updated.Hash
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: mv}), http.StatusOK)
	expect(t, ts.do(req{method: "GET", path: api("files", "Fall 2026/CS451/Q&A.md"), session: s}), http.StatusNotFound)

	// Delete goes to the trash, which the tree leaves out and the trash lists.
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Fall 2026/CS451/Questions.md"), session: s}), http.StatusConflict)
	w = ts.do(req{method: "DELETE", path: api("files", "Fall 2026/CS451/Questions.md") + "?baseHash=" + updated.Hash, session: s})
	expect(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"trashPath":".trash/Fall 2026/CS451/Questions.md"`) {
		t.Fatalf("delete: %s", w.Body)
	}
	tree := decode[struct{ Entries []vault.Entry }](t, ts.do(req{method: "GET", path: "/api/tree", session: s}))
	for _, e := range tree.Entries {
		if vault.InTrash(e.Path) {
			t.Fatalf("tree shows the trash: %+v", e)
		}
	}
	trash := decode[fileResp](t, ts.do(req{method: "GET", path: api("files", ".trash/Fall 2026/CS451"), session: s}))
	if len(trash.Entries) != 1 || trash.Entries[0].Name != "Questions.md" {
		t.Fatalf("trash: %+v", trash)
	}

	// The root cannot be deleted.
	w = ts.do(req{method: "DELETE", path: "/api/files/", session: s})
	expect(t, w, http.StatusForbidden)
	if p := decode[problem](t, w); p.Code != "forbidden" {
		t.Fatalf("delete root: %s", w.Body)
	}
}

// Paths from the URL cannot leave the vault or reach .jj, however encoded.
func TestPathsCannotEscape(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	os.WriteFile(filepath.Join(filepath.Dir(ts.data.Path), "outside.txt"), []byte("OUTSIDE"), 0o644)
	ts.put(s, "", "ok.md", "fine", "", http.StatusCreated)

	bad := []string{
		"..%2F..%2Foutside.txt", "%2E%2E/%2E%2E/outside.txt", "a%2F..%2F..%2F..%2Foutside.txt",
		"%2Fetc%2Fpasswd", "a%00b.md", "a%2F%2Fb.md", "a%5Cb.md", ".jj/repo/store", ".jj",
		"%2Ejj/repo", ".JJ/repo", ".academia-tmp-x", "x%0Ay.md",
	}
	for _, b := range bad {
		for _, route := range []string{"files", "raw", "download", "history", "links"} {
			w := ts.do(req{method: "GET", path: "/api/" + route + "/" + b, session: s})
			if w.Code != http.StatusBadRequest && w.Code != http.StatusMovedPermanently {
				t.Errorf("GET %s/%s: %d %s", route, b, w.Code, w.Body)
			}
			if strings.Contains(w.Body.String(), "OUTSIDE") || strings.Contains(w.Body.String(), "outside.txt") {
				t.Errorf("GET %s/%s leaked: %s", route, b, w.Body)
			}
		}
		w := ts.do(req{method: "PUT", path: "/api/files/" + b, session: s, body: map[string]string{"content": "x"}})
		if w.Code != http.StatusBadRequest && w.Code != http.StatusMovedPermanently && w.Code != http.StatusTemporaryRedirect {
			t.Errorf("PUT %s: %d", b, w.Code)
		}
	}
	for _, body := range []map[string]string{
		{"from": "ok.md", "to": "../ok.md"}, {"from": "ok.md", "to": "/tmp/ok.md"}, {"from": "ok.md", "to": ".jj/ok.md"},
		{"from": "../x", "to": "y.md"},
	} {
		expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: body}), http.StatusBadRequest)
	}
	if _, err := os.Stat(filepath.Join(ts.data.Vault, ".jj", "x")); err == nil {
		t.Fatal("wrote into .jj")
	}
}

func TestRawContentTypesAndSandbox(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	files := map[string]string{
		"sheet.html": "<script>fetch('/api/keys')</script><p>hi</p>",
		"pic.svg":    `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"note.md":    "# hi",
		"blob.exe":   "MZ",
		"page.xhtml": "<html/>",
		"data.bin":   "<script>alert(1)</script>",
	}
	for p, c := range files {
		ts.put(s, "", p, c, "", http.StatusCreated)
	}
	cases := []struct {
		path, ctype, disposition string
		sandbox                  bool
	}{
		{"sheet.html", "text/html; charset=utf-8", "inline", true},
		{"pic.svg", "image/svg+xml", "inline", true},
		{"note.md", "text/markdown; charset=utf-8", "inline", false},
		{"blob.exe", "application/octet-stream", "attachment", false},
		{"page.xhtml", "application/octet-stream", "attachment", false},
		{"data.bin", "application/octet-stream", "attachment", false},
	}
	for _, c := range cases {
		w := ts.do(req{method: "GET", path: api("raw", c.path), session: s})
		expect(t, w, http.StatusOK)
		h := w.Result().Header
		if h.Get("Content-Type") != c.ctype || !strings.HasPrefix(h.Get("Content-Disposition"), c.disposition) {
			t.Errorf("%s: %s / %s", c.path, h.Get("Content-Type"), h.Get("Content-Disposition"))
		}
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", c.path)
		}
		csp := h.Get("Content-Security-Policy")
		if c.sandbox && (csp != SandboxCSP || h.Get("X-Frame-Options") != "SAMEORIGIN") {
			t.Errorf("%s: CSP %q XFO %q", c.path, csp, h.Get("X-Frame-Options"))
		}
		if !c.sandbox && csp != appCSP {
			t.Errorf("%s: CSP %q", c.path, csp)
		}
		if h.Get("ETag") != `"`+vault.HashBytes([]byte(files[c.path]))+`"` {
			t.Errorf("%s: ETag %q", c.path, h.Get("ETag"))
		}
	}
	// Download is always an attachment.
	w := ts.do(req{method: "GET", path: api("download", "sheet.html"), session: s})
	if !strings.HasPrefix(w.Result().Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download: %v", w.Result().Header)
	}
}

func TestRawRangeAndETag(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	content := strings.Repeat("0123456789", 100)
	f := ts.put(s, "", "Slides/deck.pdf", content, "", http.StatusCreated)

	w := ts.do(req{method: "GET", path: api("raw", "Slides/deck.pdf"), session: s, header: map[string]string{"Range": "bytes=10-19"}})
	expect(t, w, http.StatusPartialContent)
	if w.Body.String() != "0123456789" || w.Result().Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("range: %q %v", w.Body, w.Result().Header)
	}
	w = ts.do(req{method: "GET", path: api("raw", "Slides/deck.pdf"), session: s, header: map[string]string{"If-None-Match": `"` + f.Hash + `"`}})
	expect(t, w, http.StatusNotModified)
	w = ts.do(req{method: "HEAD", path: api("raw", "Slides/deck.pdf"), session: s})
	expect(t, w, http.StatusOK)
	if w.Result().Header.Get("ETag") != `"`+f.Hash+`"` || w.Body.Len() != 0 {
		t.Fatalf("head: %v", w.Result().Header)
	}
}

func TestReadOnlyKeyOnVault(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ro, _ := ts.createKey(s, "reader", true)
	f := ts.put(s, "", "a.md", "alpha", "", http.StatusCreated)
	if _, err := ts.hist.Commit(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}
	reads := []string{
		api("files", "a.md"), "/api/files/", "/api/tree", api("raw", "a.md"), api("download", "a.md"),
		"/api/backup", "/api/search?q=alpha", "/api/search?q=a&kind=name", api("links", "a.md"), api("history", "a.md"),
	}
	for _, p := range reads {
		expect(t, ts.do(req{method: "GET", path: p, key: ro}), http.StatusOK)
	}
	writes := []req{
		{method: "PUT", path: api("files", "a.md"), body: map[string]string{"content": "x", "baseHash": f.Hash}},
		{method: "DELETE", path: api("files", "a.md") + "?baseHash=" + f.Hash},
		{method: "POST", path: api("folders", "f")},
		{method: "POST", path: "/api/move", body: map[string]string{"from": "a.md", "to": "b.md", "baseHash": f.Hash}},
		{method: "POST", path: api("upload", "")},
		{method: "PUT", path: api("leases", "a.md")},
		{method: "DELETE", path: api("leases", "a.md")},
		{method: "POST", path: "/api/index/rebuild"},
		{method: "POST", path: api("restore", "a.md"), body: map[string]string{"version": strings.Repeat("a", 40)}},
		{method: "POST", path: "/api/checkpoint", body: map[string]string{"message": "x"}},
	}
	for _, r := range writes {
		r.key = ro
		expect(t, ts.do(r), http.StatusForbidden)
	}
	if got := ts.do(req{method: "GET", path: api("files", "a.md"), key: ro}); !strings.Contains(got.Body.String(), "alpha") {
		t.Fatal("file changed")
	}
}

func TestLeaseMakesKeyWritesBusy(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	rw, _ := ts.createKey(s, "claude", false)
	f := ts.put(s, "", "a.md", "one", "", http.StatusCreated)

	w := ts.do(req{method: "PUT", path: api("leases", "a.md"), session: s})
	expect(t, w, http.StatusOK)
	if l := decode[leaseResponse](t, w); l.Holder != "web" || l.TTLSeconds <= 0 {
		t.Fatalf("lease: %+v", l)
	}
	if got := decode[fileResp](t, ts.do(req{method: "GET", path: api("files", "a.md"), key: rw})); got.Lease == nil || got.Lease.Holder != "web" {
		t.Fatalf("read does not show the lease: %+v", got)
	}

	w = ts.do(req{method: "PUT", path: api("files", "a.md"), key: rw, body: map[string]string{"content": "two", "baseHash": f.Hash}})
	expect(t, w, http.StatusLocked)
	if p := decode[problem](t, w); p.Code != "busy" || p.Holder != "web" || p.ExpiresAt == nil {
		t.Fatalf("busy: %s", w.Body)
	}
	expect(t, ts.do(req{method: "DELETE", path: api("files", "a.md") + "?baseHash=" + f.Hash, key: rw}), http.StatusLocked)
	expect(t, ts.do(req{method: "PUT", path: api("leases", "a.md"), key: rw}), http.StatusLocked)
	expect(t, ts.do(req{method: "DELETE", path: api("leases", "a.md"), key: rw}), http.StatusLocked)

	// The holder saves, renews and releases. Then the key can write.
	g := ts.put(s, "", "a.md", "two", f.Hash, http.StatusOK)
	expect(t, ts.do(req{method: "PUT", path: api("leases", "a.md"), session: s}), http.StatusOK)
	expect(t, ts.do(req{method: "DELETE", path: api("leases", "a.md"), session: s}), http.StatusNoContent)
	ts.put(nil, rw, "a.md", "three", g.Hash, http.StatusOK)
}

func multipartBody(t *testing.T, fields map[string]string, files map[string]string) (string, *bytes.Buffer) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fw, _ := mw.CreateFormFile("file", n)
		io.WriteString(fw, files[n])
	}
	mw.Close()
	return mw.FormDataContentType(), &b
}

func (ts *testServer) upload(s *session, folder string, fields, files map[string]string) *httptest.ResponseRecorder {
	ts.t.Helper()
	ct, body := multipartBody(ts.t, fields, files)
	r := httptest.NewRequest("POST", api("upload", folder), body)
	r.Header.Set("Content-Type", ct)
	r.AddCookie(s.cookie)
	r.Header.Set(csrfHeader, s.csrf)
	w := httptest.NewRecorder()
	ts.s.ServeHTTP(w, r)
	return w
}

func TestUpload(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	w := ts.upload(s, "Fall 2026/CS451/Slides", nil, map[string]string{"05 - Graphs.pdf": "%PDF one", "frontier.png": "PNG one"})
	expect(t, w, http.StatusOK)
	out := decode[struct{ Files []vault.Written }](t, w)
	if len(out.Files) != 2 || !out.Files[0].Created || out.Files[0].Path != "Fall 2026/CS451/Slides/05 - Graphs.pdf" {
		t.Fatalf("upload: %s", w.Body)
	}

	// Uploading over an existing file without its hash is refused, and
	// nothing in the request is written.
	w = ts.upload(s, "Fall 2026/CS451/Slides", nil, map[string]string{"05 - Graphs.pdf": "%PDF two", "new.png": "new"})
	expect(t, w, http.StatusConflict)
	p := decode[problem](t, w)
	if len(p.Files) != 1 || p.Files[0].Name != "05 - Graphs.pdf" || p.Files[0].Code != "exists" || p.Files[0].CurrentHash != out.Files[0].Hash {
		t.Fatalf("refused: %s", w.Body)
	}
	expect(t, ts.do(req{method: "GET", path: api("files", "Fall 2026/CS451/Slides/new.png"), session: s}), http.StatusNotFound)

	// With baseHashes it replaces.
	bases, _ := json.Marshal(map[string]string{"05 - Graphs.pdf": out.Files[0].Hash})
	w = ts.upload(s, "Fall 2026/CS451/Slides", map[string]string{"baseHashes": string(bases)}, map[string]string{"05 - Graphs.pdf": "%PDF two"})
	expect(t, w, http.StatusOK)

	// Too large: refused, nothing left behind.
	w = ts.upload(s, "big", nil, map[string]string{"huge.pdf": strings.Repeat("x", testMaxUpload+1)})
	expect(t, w, http.StatusRequestEntityTooLarge)
	if p := decode[problem](t, w); p.MaxBytes != testMaxUpload {
		t.Fatalf("too large: %s", w.Body)
	}
	filepath.WalkDir(ts.data.Vault, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".academia-tmp-") {
			t.Errorf("temporary file left: %s", p)
		}
		return nil
	})
	// Bad names.
	for _, name := range []string{"..", ".jj", "a\\b.md"} {
		w = ts.upload(s, "", nil, map[string]string{name: "x"})
		expect(t, w, http.StatusBadRequest)
	}
}

func zipEntries(t *testing.T, b []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(data)
	}
	return out
}

func TestZips(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "Fall 2026/CS451/a.md", "A", "", http.StatusCreated)
	ts.put(s, "", "Fall 2026/CS451/deck.pdf", "PDF", "", http.StatusCreated)
	g := ts.put(s, "", "Fall 2026/gone.md", "G", "", http.StatusCreated)
	expect(t, ts.do(req{method: "POST", path: api("folders", "Fall 2026/CS451/empty"), session: s}), http.StatusCreated)
	expect(t, ts.do(req{method: "DELETE", path: api("files", "Fall 2026/gone.md") + "?baseHash=" + g.Hash, session: s}), http.StatusOK)
	os.Symlink("/etc", filepath.Join(ts.data.Vault, "Fall 2026", "etc-link"))

	w := ts.do(req{method: "GET", path: api("download", "Fall 2026/CS451"), session: s})
	expect(t, w, http.StatusOK)
	if w.Result().Header.Get("Content-Type") != "application/zip" {
		t.Fatal(w.Result().Header)
	}
	got := zipEntries(t, w.Body.Bytes())
	want := map[string]string{"CS451/a.md": "A", "CS451/deck.pdf": "PDF", "CS451/empty/": ""}
	if len(got) != len(want) {
		t.Fatalf("folder zip: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("folder zip %s = %q", k, got[k])
		}
	}

	w = ts.do(req{method: "GET", path: "/api/backup", session: s})
	expect(t, w, http.StatusOK)
	got = zipEntries(t, w.Body.Bytes())
	for name := range got {
		if strings.Contains(name, ".jj") || strings.Contains(name, "etc-link") || strings.Contains(name, "academia.db") {
			t.Errorf("backup holds %s", name)
		}
		if !strings.HasPrefix(name, "vault/") {
			t.Errorf("backup entry outside vault/: %s", name)
		}
	}
	if got["vault/Fall 2026/CS451/a.md"] != "A" || got["vault/.trash/Fall 2026/gone.md"] != "G" {
		t.Fatalf("backup: %v", got)
	}
	if _, err := os.Stat(filepath.Join(ts.data.Vault, ".jj")); err != nil {
		t.Fatal("test vault has no .jj to leave out")
	}
}

func TestBackupFailsOnUnreadableFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "a/open.md", "A", "", http.StatusCreated)
	ts.put(s, "", "b/shut.md", "B", "", http.StatusCreated)
	for _, p := range []string{"b/shut.md", "b"} {
		full := filepath.Join(ts.data.Vault, p)
		st, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		os.Chmod(full, 0)
		func() {
			defer func() {
				if recover() != http.ErrAbortHandler {
					t.Errorf("the backup looks complete with %s left out", p)
				}
			}()
			ts.do(req{method: "GET", path: "/api/backup", session: s})
		}()
		os.Chmod(full, st.Mode())
	}
	got := zipEntries(t, ts.do(req{method: "GET", path: "/api/backup", session: s}).Body.Bytes())
	if got["vault/a/open.md"] != "A" || got["vault/b/shut.md"] != "B" {
		t.Errorf("backup: %v", got)
	}
}

func TestSearchAndLinksRoutes(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	ts.put(s, "", "notes/Graphs.md", "# Graphs\nbreadth first {link}`Other`", "", http.StatusCreated)
	ts.put(s, "", "Other.md", "other", "", http.StatusCreated)

	res := decode[struct {
		Results []struct{ Path, Title, Snippet string }
	}](t, ts.do(req{method: "GET", path: "/api/search?q=breadth", session: s}))
	if len(res.Results) != 1 || res.Results[0].Title != "Graphs" || !strings.Contains(res.Results[0].Snippet, "breadth") {
		t.Fatalf("search: %+v", res)
	}
	res = decode[struct {
		Results []struct{ Path, Title, Snippet string }
	}](t, ts.do(req{method: "GET", path: "/api/search?kind=name&q=graph", session: s}))
	if len(res.Results) != 1 || res.Results[0].Path != "notes/Graphs.md" {
		t.Fatalf("name search: %+v", res)
	}
	expect(t, ts.do(req{method: "GET", path: "/api/search?q=x&kind=bogus", session: s}), http.StatusBadRequest)

	links := decode[struct {
		Links     []struct{ Target, Resolved string }
		Backlinks []struct{ Path string }
	}](t, ts.do(req{method: "GET", path: api("links", "Other.md"), session: s}))
	if len(links.Backlinks) != 1 || links.Backlinks[0].Path != "notes/Graphs.md" {
		t.Fatalf("backlinks: %+v", links)
	}
	w := ts.do(req{method: "POST", path: "/api/index/rebuild", session: s})
	expect(t, w, http.StatusOK)
	if st := decode[struct{ Files int }](t, w); st.Files != 2 {
		t.Fatalf("rebuild: %s", w.Body)
	}
	// The search query never reaches the log.
	ts.do(req{method: "GET", path: "/api/search?q=secret-search-words", session: s})
	if strings.Contains(ts.logs.String(), "secret-search-words") {
		t.Fatal("search query logged")
	}
}

func TestHistoryRoutes(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	f1 := ts.put(s, "", "a b/(note) \"1\".md", "one\n", "", http.StatusCreated)
	w := ts.do(req{method: "POST", path: "/api/checkpoint", session: s, body: map[string]string{"message": "first"}})
	expect(t, w, http.StatusOK)
	cp := decode[struct {
		Committed bool
		ID        string
	}](t, w)
	if !cp.Committed || cp.ID == "" {
		t.Fatalf("checkpoint: %s", w.Body)
	}
	// Nothing changed: no commit.
	w = ts.do(req{method: "POST", path: "/api/checkpoint", session: s, body: map[string]string{"message": "again"}})
	if c := decode[struct{ Committed bool }](t, w); c.Committed {
		t.Fatal("empty checkpoint committed")
	}
	expect(t, ts.do(req{method: "POST", path: "/api/checkpoint", session: s, body: map[string]string{"message": ""}}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "POST", path: "/api/checkpoint", session: s, body: map[string]string{"message": "a\x00b"}}), http.StatusBadRequest)

	f2 := ts.put(s, "", "a b/(note) \"1\".md", "one\ntwo\n", f1.Hash, http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: "/api/checkpoint", session: s, body: map[string]string{"message": "second"}}), http.StatusOK)

	hist := decode[struct {
		Versions []struct {
			ID, Path, Title string
			Changes         []history.Change
		}
	}](t, ts.do(req{method: "GET", path: api("history", "a b/(note) \"1\".md"), session: s}))
	if len(hist.Versions) != 2 || hist.Versions[1].ID != cp.ID || hist.Versions[1].Title != "first" ||
		!slices.Equal(hist.Versions[0].Changes, []history.Change{{Actor: "web", Did: "edited"}}) {
		t.Fatalf("history: %+v", hist)
	}
	v1 := hist.Versions[1].ID

	w = ts.do(req{method: "GET", path: "/api/versions/" + v1 + "/" + strings.TrimPrefix(api("x", "a b/(note) \"1\".md"), "/api/x/"), session: s})
	expect(t, w, http.StatusOK)
	if w.Body.String() != "one\n" || w.Result().Header.Get("ETag") != `"`+f1.Hash+`"` {
		t.Fatalf("old version: %q %v", w.Body, w.Result().Header)
	}
	expect(t, ts.do(req{method: "GET", path: "/api/versions/not-a-version/x.md", session: s}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "GET", path: "/api/versions/" + strings.Repeat("f", 40) + "/x.md", session: s}), http.StatusNotFound)

	// A bad or unknown version, or a file not in it, writes nothing.
	expect(t, ts.do(req{method: "POST", path: api("restore", "new/x.md"), session: s, body: map[string]string{"version": "abc"}}), http.StatusBadRequest)
	expect(t, ts.do(req{method: "POST", path: api("restore", "new/x.md"), session: s, body: map[string]string{"version": strings.Repeat("f", 40)}}), http.StatusNotFound)
	expect(t, ts.do(req{method: "POST", path: api("restore", "new/x.md"), session: s, body: map[string]string{"version": v1}}), http.StatusNotFound)
	expect(t, ts.do(req{method: "GET", path: api("files", "new"), session: s}), http.StatusNotFound)

	// Restore needs the current hash, then writes the old content as new.
	w = ts.do(req{method: "POST", path: api("restore", "a b/(note) \"1\".md"), session: s, body: map[string]string{"version": v1}})
	expect(t, w, http.StatusConflict)
	w = ts.do(req{method: "POST", path: api("restore", "a b/(note) \"1\".md"), session: s, body: map[string]string{"version": v1, "baseHash": f2.Hash}})
	expect(t, w, http.StatusOK)
	got := decode[fileResp](t, ts.do(req{method: "GET", path: api("files", "a b/(note) \"1\".md"), session: s}))
	if *got.Text != "one\n" {
		t.Fatalf("restored: %q", *got.Text)
	}

	// A version from before a rename still restores.
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "a b/(note) \"1\".md", "to": "c.md", "baseHash": got.Hash}}), http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: "/api/checkpoint", session: s, body: map[string]string{"message": "moved"}}), http.StatusOK)
	f3 := ts.put(s, "", "c.md", "three\n", got.Hash, http.StatusOK)
	expect(t, ts.do(req{method: "POST", path: api("restore", "c.md"), session: s, body: map[string]string{"version": v1, "baseHash": f3.Hash}}), http.StatusOK)
	if got := decode[fileResp](t, ts.do(req{method: "GET", path: api("files", "c.md"), session: s})); *got.Text != "one\n" {
		t.Fatalf("restored from before the rename: %q", *got.Text)
	}
}

// Behind a proxy that is not trusted, the server warns once, without the
// header's value.
func TestUntrustedForwardedForWarnsOnce(t *testing.T) {
	ts := newTestServer(t)
	for range 3 {
		ts.do(req{method: "GET", path: "/api/health", header: map[string]string{"X-Forwarded-For": "203.0.113.77"}})
	}
	logs := ts.logs.String()
	if n := strings.Count(logs, "-trusted-proxies"); n != 1 {
		t.Fatalf("warned %d times:\n%s", n, logs)
	}
	if strings.Contains(logs, "203.0.113.77") {
		t.Fatal("logged the header's value")
	}

	// Trusted proxies do not trigger it.
	ts2 := newTestServer(t, func(o *Options) { o.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")} })
	ts2.do(req{method: "GET", path: "/api/health", remote: "192.0.2.1:1234", header: map[string]string{"X-Forwarded-For": "203.0.113.77"}})
	if strings.Contains(ts2.logs.String(), "-trusted-proxies") {
		t.Fatal("warned about a trusted proxy")
	}
}

// A full disk, or a full quota, is answered 507 with a fixed message, never
// the 500 "internal error", and the path in the error is not echoed.
func TestDiskFullIsReported(t *testing.T) {
	ts := newTestServer(t)
	for _, errno := range []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT} {
		ts.logs.Reset()
		err := fmt.Errorf("stage: %w", &os.PathError{Op: "write", Path: "Course/.upload-secretname", Err: errno})
		w := httptest.NewRecorder()
		ts.s.vaultError(w, httptest.NewRequest("PUT", "/api/files/Course/a.md", nil), "write file", err)
		if w.Code != http.StatusInsufficientStorage {
			t.Fatalf("%v: status %d, want 507", errno, w.Code)
		}
		p := decode[problem](t, w)
		if p.Code != "disk_full" || p.Error != "the server's disk is full" {
			t.Errorf("%v: body %+v", errno, p)
		}
		if strings.Contains(w.Body.String(), "secretname") {
			t.Errorf("%v: the response echoes the path: %s", errno, w.Body)
		}
		if !strings.Contains(ts.logs.String(), `"level":"ERROR"`) || !strings.Contains(ts.logs.String(), "write file") {
			t.Errorf("%v: not logged as a failure: %s", errno, ts.logs)
		}
	}

	// Anything else unexpected is still a plain 500.
	w := httptest.NewRecorder()
	ts.s.vaultError(w, httptest.NewRequest("PUT", "/api/files/a.md", nil), "write file", &os.PathError{Op: "write", Path: "a", Err: syscall.EIO})
	if w.Code != http.StatusInternalServerError {
		t.Errorf("EIO: status %d, want 500", w.Code)
	}
}

func TestRepoState(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	expect(t, ts.do(req{method: "GET", path: "/api/repo"}), http.StatusUnauthorized)
	w := ts.do(req{method: "GET", path: "/api/repo", session: s})
	expect(t, w, http.StatusOK)
	if got := strings.TrimSpace(w.Body.String()); got != `{"url":""}` {
		t.Fatalf("no repo: %s", got)
	}

	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", remote).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	m, err := history.NewMirror(ts.hist.Repo(), history.MirrorOptions{URL: remote, Limit: testMaxUpload})
	if err != nil {
		t.Fatal(err)
	}
	ts.hist.Push(m)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	ts.put(s, "", "a.md", "one", "", http.StatusCreated)
	expect(t, ts.do(req{method: "POST", path: "/api/checkpoint", session: s, body: map[string]string{"message": "first"}}), http.StatusOK)
	deadline := time.Now().Add(20 * time.Second)
	for {
		st := decode[history.MirrorState](t, ts.do(req{method: "GET", path: "/api/repo", session: s}))
		if st.Commit != "" {
			if st.URL != remote || st.Problem != "" || st.PushedAt.IsZero() {
				t.Fatalf("state %+v", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not pushed: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
