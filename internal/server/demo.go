package server

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"

	"myacademia/internal/vault"
)

// A demo is an HTML file from the vault that runs its own scripts, sealed
// off in a frame of the note that shows it. These headers are the seal:
//
//   - sandbox without allow-same-origin gives it an origin of its own, so it
//     has no cookies, no storage and no way into the app or its API, and it
//     cannot open windows, send forms or move the page around it.
//   - default-src 'none' lets it load nothing, and frame-src in appCSP keeps
//     its frame from going to another site.
//   - Connection-Allowlist closes what CSP leaves open: WebRTC, DNS prefetch
//     and preconnect. Chrome enforces it and Firefox does not yet, so there a
//     hostile demo could still tell a server the reader's address and what
//     they did in the demo. It holds nothing else.
//
// Never add allow-same-origin.
const (
	DemoCSP = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
		"img-src data:; font-src data:; webrtc 'block'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"
	demoAllowlist = "()"
)

const maxDemo = 1 << 20

// demoBase is what every demo starts with: the app's colours, font and form
// controls, and a script that tells the note how tall it is.
//
//go:embed demo.html
var demoBase string

var utf8BOM = []byte("\uFEFF")

// demo serves an HTML file to run in a frame of a note.
func (s *Server) demo(w http.ResponseWriter, r *http.Request) {
	// On a page of its own no frame-src would hold it.
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "iframe" {
		writeError(w, http.StatusForbidden, "a demo runs only inside a note")
		return
	}
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	if vault.KindOf(p) != vault.KindHTML {
		writeError(w, http.StatusBadRequest, "a demo is an HTML file")
		return
	}
	body, _, err := s.readAll(p, maxDemo)
	if errors.Is(err, errTooBigForTool) {
		writeError(w, http.StatusRequestEntityTooLarge, "a demo is at most 1 MiB")
		return
	}
	if err != nil {
		s.vaultError(w, r, "read demo", err)
		return
	}
	theme := "light"
	if r.URL.Query().Get("theme") == "dark" {
		theme = "dark"
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", DemoCSP)
	h.Set("Connection-Allowlist", demoAllowlist)
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	io.WriteString(w, strings.NewReplacer("{{theme}}", theme, "{{font}}", s.demoFont()).Replace(demoBase))
	w.Write(bytes.TrimPrefix(body, utf8BOM))
}

// demoFont is the app's font written into the page, which may load nothing.
func (s *Server) demoFont() string {
	f, err := s.frontend.Open("fonts/geist-latin-wght-normal.woff2")
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	return `@font-face{font-family:"Geist";font-weight:100 900;src:url(data:font/woff2;base64,` + base64.StdEncoding.EncodeToString(b) + `) format("woff2")}`
}
