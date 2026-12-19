package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/pdf"
	"myacademia/internal/pdf/pdftest"
	"myacademia/internal/sessions"
)

const (
	deckPath   = "Fall 2026/CS451/Slides/05 - Graphs.pdf"
	sampleDeck = "../../testdata/sample-vault/" + deckPath
)

// withPoppler gives the test server poppler, or skips the test.
func withPoppler(t *testing.T) func(*Options) {
	t.Helper()
	p, err := pdf.Look()
	if err != nil {
		t.Skip("poppler-utils is not installed")
	}
	return func(o *Options) { o.PDF = p }
}

// slide calls read_slide and returns its blocks: the metadata and the
// image, or the error text.
func slide(t *testing.T, cs *mcp.ClientSession, p string, page int) (meta slideMeta, img *mcp.ImageContent, errText string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "read_slide", Arguments: map[string]any{"path": p, "page": page}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		return meta, nil, res.Content[0].(*mcp.TextContent).Text
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &meta); err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 2 {
		t.Fatalf("%d blocks", len(res.Content))
	}
	return meta, res.Content[1].(*mcp.ImageContent), ""
}

func TestMCPReadSlide(t *testing.T) {
	ts := newTestServer(t, withPoppler(t))
	s := ts.signIn()
	deck, err := os.ReadFile(sampleDeck)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, ts.upload(s, "Fall 2026/CS451/Slides", nil, map[string]string{"05 - Graphs.pdf": string(deck)}), http.StatusOK)
	key, _ := ts.createKey(s, "claude", false)
	cs := connectMCP(t, ts, key)
	ok(t, cs, "open_session", map[string]any{"title": "Graphs deck"}, nil)

	meta, img, msg := slide(t, cs, deckPath, 2)
	if msg != "" || meta.Pages != 6 || meta.Page != 2 || meta.Path != deckPath {
		t.Fatalf("page 2: %q %+v", msg, meta)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil || format != "png" || img.MIMEType != "image/png" || cfg.Width != pdf.LongEdge {
		t.Fatalf("image: %v %s %+v", err, img.MIMEType, cfg)
	}
	// The deck is recorded in the session as read.
	d := ts.sessionDetail(s, "Graphs deck")
	if got := touches(d); len(got) != 1 || got[deckPath] != sessions.Read {
		t.Fatalf("touches %v", got)
	}

	for _, c := range []struct {
		path   string
		page   int
		prefix string
	}{
		{deckPath, 0, "bad_page: the PDF has 6 pages"},
		{deckPath, 7, "bad_page: the PDF has 6 pages"},
		{"Fall 2026/CS451/Slides/missing.pdf", 1, "not_found:"},
		{"Fall 2026/CS451/Slides", 1, "not_pdf:"},
		{"Fall 2026/notes.md", 1, "not_pdf:"},
		{"../outside.pdf", 1, "bad_path:"},
		{"", 1, "bad_path:"},
	} {
		if _, _, msg := slide(t, cs, c.path, c.page); !strings.HasPrefix(msg, c.prefix) {
			t.Errorf("%s page %d: %q", c.path, c.page, msg)
		}
	}

	// Files on disk: one that is not a PDF, a folder named like one, a link
	// out of the vault, and a page too detailed for an image.
	vaultDir := ts.data.Vault
	write := func(p string, b []byte) {
		os.MkdirAll(filepath.Dir(filepath.Join(vaultDir, p)), 0o700)
		if err := os.WriteFile(filepath.Join(vaultDir, p), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("Hostile/fake.pdf", []byte("# not a PDF\n"))
	write("Hostile/folder.pdf/x.md", []byte("x"))
	write("Hostile/noise.pdf", pdftest.NoisePage(1568, 1568))
	abs, _ := filepath.Abs(sampleDeck)
	if err := os.Symlink(abs, filepath.Join(vaultDir, "Hostile/link.pdf")); err != nil {
		t.Fatal(err)
	}
	for p, prefix := range map[string]string{
		"Hostile/fake.pdf":   "bad_pdf:",
		"Hostile/folder.pdf": "is_folder:",
		"Hostile/link.pdf":   "not_found:",
		"Hostile/noise.pdf":  "too_large:",
	} {
		if _, _, msg := slide(t, cs, p, 1); !strings.HasPrefix(msg, prefix) {
			t.Errorf("%s: %q", p, msg)
		}
	}

	// Failed reads record nothing.
	if got := touches(ts.sessionDetail(s, "Graphs deck")); len(got) != 1 {
		t.Fatalf("touches: %v", got)
	}

	// A read-only key reads slides too, and records nothing.
	reader, _ := ts.createKey(s, "reader", true)
	ro := connectMCP(t, ts, reader)
	if meta, img, msg := slide(t, ro, "Hostile/../"+deckPath, 1); !strings.HasPrefix(msg, "bad_path:") {
		t.Fatalf("read-only, bad path: %q %+v %v", msg, meta, img)
	}
	if meta, img, msg := slide(t, ro, deckPath, 6); msg != "" || meta.Pages != 6 || img == nil {
		t.Fatalf("read-only: %q %+v", msg, meta)
	}
	if n := len(touches(ts.sessionDetail(s, "Graphs deck"))); n != 1 {
		t.Fatalf("%d touches after the read-only key", n)
	}
}

func TestMCPReadSlideWithoutPoppler(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	expect(t, ts.upload(s, "Slides", nil, map[string]string{"deck.pdf": "%PDF-1.4\n%%EOF\n"}), http.StatusOK)
	key, _ := ts.createKey(s, "claude", false)
	fails(t, connectMCP(t, ts, key), "read_slide", map[string]any{"path": "Slides/deck.pdf", "page": 1}, "unavailable:")
}
