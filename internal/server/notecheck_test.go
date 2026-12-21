package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"myacademia/internal/vault"
)

func refused(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	expect(t, w, status)
	if p := decode[problem](t, w); p.Code != code {
		t.Fatalf("code %q, want %q: %s", p.Code, code, w.Body)
	}
}

// Every way a key writes a note over HTTP is checked as over MCP. The web
// app's own writes are not.
func TestKeyWritesChecked(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, _ := ts.createKey(s, "claude", false)
	const bad = "See [[Lectures]].\n"

	// A key cannot make a note with problems. The web app can.
	refused(t, ts.do(req{method: "PUT", path: api("files", "N/put.md"), key: key, body: map[string]string{"content": bad}}), http.StatusBadRequest, "bad_syntax")
	expect(t, ts.do(req{method: "GET", path: api("raw", "N/put.md"), key: key}), http.StatusNotFound)
	h := ts.put(s, "", "N/put.md", bad, "", http.StatusCreated).Hash

	// Over it, a key keeps the problems it had but adds none.
	h = ts.put(nil, key, "N/put.md", bad+"More.\n", h, http.StatusOK).Hash
	refused(t, ts.do(req{method: "PUT", path: api("files", "N/put.md"), key: key, body: map[string]string{"content": bad + "[[x]]\n", "baseHash": h}}), http.StatusBadRequest, "bad_syntax")
	refused(t, ts.do(req{method: "PUT", path: api("files", "N/put.md"), key: key, body: map[string]string{"content": "fine\n", "baseHash": vault.HashBytes([]byte(bad))}}), http.StatusConflict, "conflict")

	// A move that makes a file a note is checked. A folder cannot take a note's name.
	ts.put(s, "", "N/a.txt", bad, "", http.StatusCreated)
	refused(t, ts.do(req{method: "POST", path: "/api/move", key: key, body: moveRequest{From: "N/a.txt", To: "N/a.md"}}), http.StatusBadRequest, "bad_syntax")
	expect(t, ts.do(req{method: "POST", path: api("folders", "N/dir"), session: s}), http.StatusCreated)
	refused(t, ts.do(req{method: "POST", path: "/api/move", key: key, body: moveRequest{From: "N/dir", To: "N/dir.md"}}), http.StatusBadRequest, "bad_request")
	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: moveRequest{From: "N/a.txt", To: "N/a.md", BaseHash: vault.HashBytes([]byte(bad))}}), http.StatusOK)

	// An upload with a full key is checked against the version its base
	// hashes name, even when they come after the file.
	upload := func(content, base string) *httptest.ResponseRecorder {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fw, _ := mw.CreateFormFile("file", "put.md")
		fw.Write([]byte(content))
		mw.WriteField("baseHashes", `{"put.md":"`+base+`"}`)
		mw.Close()
		r := httptest.NewRequest("POST", api("upload", "N"), &b)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		ts.s.ServeHTTP(w, r)
		return w
	}
	w := upload(bad+"More.\n[[y]]\n", h)
	refused(t, w, http.StatusBadRequest, "bad_syntax")
	if p := decode[problem](t, w); !strings.HasPrefix(p.Error, "put.md: nothing was written") {
		t.Fatalf("message: %s", p.Error)
	}
	expect(t, upload(bad+"Even more.\n", h), http.StatusOK)

	// A stale base is refused like any upload's, file by file.
	refused(t, upload("fine\n", h), http.StatusConflict, "upload_refused")
	refused(t, upload(bad, h), http.StatusBadRequest, "bad_syntax")
}

// A key's note is refused past maxKeyNote before it is parsed.
func TestKeyNoteSizeCap(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	big := strings.Repeat("a\n", maxKeyNote/2+1)

	fails(t, cs, "write_file", map[string]any{"path": "N/big.md", "content": big}, "too_large:")
	refused(t, ts.do(req{method: "PUT", path: api("files", "N/big.md"), key: key, body: map[string]string{"content": big}}), http.StatusRequestEntityTooLarge, "too_large")
	w := ts.uploadAs(key, "N", nil, map[string]string{"big.md": big})
	refused(t, w, http.StatusRequestEntityTooLarge, "too_large")
	if p := decode[problem](t, w); !strings.HasPrefix(p.Error, "big.md: ") {
		t.Fatalf("message: %s", p.Error)
	}
	// Other files and the web app's notes are not capped.
	ok(t, cs, "write_file", map[string]any{"path": "N/big.txt", "content": big}, nil)
	ts.put(s, "", "N/big.md", big, "", http.StatusCreated)

	// An edit that would grow a note past it is refused before it is made.
	var meta struct{ Hash string }
	ok(t, cs, "write_file", map[string]any{"path": "N/small.md", "content": "a\na\n"}, &meta)
	fails(t, cs, "edit_file", map[string]any{"path": "N/small.md", "oldText": "a", "newText": strings.Repeat("b", maxKeyNote), "replaceAll": true, "baseHash": meta.Hash}, "too_large:")
}
