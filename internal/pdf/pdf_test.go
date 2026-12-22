package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"myacademia/internal/pdf/pdftest"
)

const sample = "../../testdata/sample-vault/Fall 2026/CS451/Slides/05 - Graphs.pdf"

func look(t *testing.T) *Poppler {
	t.Helper()
	p, err := Look()
	if err != nil {
		t.Skip("poppler-utils is not installed")
	}
	return p
}

func open(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// file writes b to a temporary file and opens it.
func file(t *testing.T, b []byte) *os.File {
	t.Helper()
	p := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return open(t, p)
}

func TestPage(t *testing.T) {
	p := look(t)
	f := open(t, sample)
	pg, err := p.Page(context.Background(), f, 2)
	if err != nil {
		t.Fatal(err)
	}
	if pg.Pages != 6 {
		t.Fatalf("pages: %d", pg.Pages)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(pg.Image))
	if err != nil || format != "png" || pg.MIME != "image/png" || cfg.Width != LongEdge || cfg.Height != 883 {
		t.Fatalf("image: %v %s %s %+v", err, format, pg.MIME, cfg)
	}

	// The same descriptor reads another page: each run starts from the top.
	if pg, err = p.Page(context.Background(), f, 6); err != nil || pg.Pages != 6 || pg.Image == nil {
		t.Fatalf("page 6: %v %+v", err, pg.Pages)
	}
}

func TestText(t *testing.T) {
	p := look(t)
	pages, total, err := p.Text(context.Background(), open(t, sample), 1, 99)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 6 || total != 6 || !strings.HasPrefix(pages[2], "Breadth-first search") || strings.Contains(pages[2], "PageRank") {
		t.Fatalf("%d pages: %q", len(pages), pages)
	}

	// Some of the pages, and none past the end.
	pages, total, err = p.Text(context.Background(), open(t, sample), 3, 4)
	if err != nil || len(pages) != 2 || total != 6 || !strings.HasPrefix(pages[0], "Breadth-first search") {
		t.Fatalf("pages 3 and 4 of %d: %q %v", total, pages, err)
	}
	var bp *BadPageError
	if _, _, err := p.Text(context.Background(), open(t, sample), 7, 9); !errors.As(err, &bp) || bp.Pages != 6 {
		t.Fatalf("page 7: %v", err)
	}

	// Over 4 MB of text the pages left are fewer, never cut short.
	long := "BT /F1 1 Tf 10 700 Td " + strings.Repeat("("+strings.Repeat("words ", 200)+") Tj 0 -1 Td ", 100) + "ET"
	pages, total, err = p.Text(context.Background(), file(t, pdftest.Build(slices.Repeat([]string{long}, 120), nil, 0, 0)), 1, 120)
	if err != nil || total != 120 || len(pages) < 60 || len(pages) > 100 || pages[len(pages)-1] != pages[0] {
		t.Fatalf("long: %d of %d pages, %d bytes each, %v", len(pages), total, len(pages[0]), err)
	}

	// A scan or a drawing has pages and no text.
	pages, _, err = p.Text(context.Background(), file(t, pdftest.Build([]string{"0 0 m 700 700 l S"}, nil, 0, 0)), 1, 1)
	if err != nil || len(pages) != 1 || pages[0] != "" {
		t.Fatalf("scan: %q %v", pages, err)
	}
	if _, _, err := p.Text(context.Background(), file(t, []byte("not a PDF")), 1, 1); !errors.Is(err, ErrNotPDF) {
		t.Fatalf("not a PDF: %v", err)
	}
	if _, _, err := (&Poppler{}).Apart().Text(context.Background(), open(t, sample), 1, 1); !errors.Is(err, ErrMissing) {
		t.Fatalf("no poppler: %v", err)
	}
}

func TestBadPages(t *testing.T) {
	p := look(t)
	f := open(t, sample)
	for _, n := range []int{0, -1, 7, 1 << 40} {
		var bp *BadPageError
		if _, err := p.Page(context.Background(), f, n); !errors.As(err, &bp) || bp.Pages != 6 {
			t.Fatalf("page %d: %v", n, err)
		}
	}
}

func TestNotPDF(t *testing.T) {
	p := look(t)
	for name, b := range map[string][]byte{
		"text":      []byte("# Notes\n\nNot a PDF at all.\n"),
		"empty":     nil,
		"header":    []byte("%PDF-1.7\n%%EOF\n"),
		"truncated": readFile(t, sample)[:2000],
	} {
		if _, err := p.Page(context.Background(), file(t, b), 1); !errors.Is(err, ErrNotPDF) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A photo-like page is too large as a PNG and comes back as a JPEG. Pure
// noise is too large either way.
func TestLargeImages(t *testing.T) {
	p := look(t)
	pg, err := p.Page(context.Background(), file(t, pdftest.NoisePage(480, 480)), 1)
	if err != nil {
		t.Fatal(err)
	}
	if pg.MIME != "image/jpeg" || len(pg.Image) == 0 || len(pg.Image) > MaxImage {
		t.Fatalf("smooth: %s, %d bytes", pg.MIME, len(pg.Image))
	}
	pg, err = p.Page(context.Background(), file(t, pdftest.NoisePage(1568, 1568)), 1)
	if !errors.Is(err, ErrTooLarge) || pg.Image != nil || pg.Pages != 1 {
		t.Fatalf("noise: %v, %d bytes, %d pages", err, len(pg.Image), pg.Pages)
	}
}

// A small file whose page unpacks to 200 MB of drawing is stopped at the
// deadline.
func TestBomb(t *testing.T) {
	p := look(t)
	p.timeout = 2 * time.Second
	b := pdftest.Bomb(200)
	start := time.Now()
	_, err := p.Page(context.Background(), file(t, b), 1)
	if !errors.Is(err, ErrTimeout) || time.Since(start) > 5*time.Second {
		t.Fatalf("bomb: %v after %v", err, time.Since(start))
	}
}

func TestTimeoutAndMissing(t *testing.T) {
	p := look(t)
	p.timeout = time.Nanosecond
	if _, err := p.Page(context.Background(), open(t, sample), 1); !errors.Is(err, ErrTimeout) {
		t.Fatalf("timeout: %v", err)
	}
	if _, err := (&Poppler{}).Page(context.Background(), open(t, sample), 1); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing: %v", err)
	}
}

// A tool that was killed says nothing of the PDF, unlike one that gave up.
func TestKilled(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	p := &Poppler{}
	if _, _, err := p.run(context.Background(), open(t, sample), 10, sh, "-c", "exit 1"); !errors.Is(err, ErrNotPDF) {
		t.Errorf("exit 1: %v", err)
	}
	if _, _, err := p.run(context.Background(), open(t, sample), 10, sh, "-c", "kill -9 $$"); err == nil || errors.Is(err, ErrNotPDF) {
		t.Errorf("killed: %v", err)
	}
}

// With every slot taken a call waits, and gives up at the timeout.
func TestSlots(t *testing.T) {
	p := look(t)
	p.timeout = time.Second
	if cap(p.slots) != parallel {
		t.Fatalf("%d slots", cap(p.slots))
	}
	for range parallel {
		p.slots <- struct{}{}
	}
	if _, err := p.Page(context.Background(), open(t, sample), 1); !errors.Is(err, ErrTimeout) {
		t.Fatalf("ran without a slot: %v", err)
	}
	<-p.slots
	p.timeout = Timeout
	if _, err := p.Page(context.Background(), open(t, sample), 1); err != nil {
		t.Fatal(err)
	}
}

// Calls beyond the slots wait their turn, and each gets its own page.
func TestParallel(t *testing.T) {
	p := look(t)
	var want [6][]byte
	for i := range want {
		pg, err := p.Page(context.Background(), open(t, sample), i+1)
		if err != nil {
			t.Fatal(err)
		}
		want[i] = pg.Image
	}
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := range 6 {
		wg.Go(func() {
			f, err := os.Open(sample)
			if err != nil {
				errs <- err
				return
			}
			defer f.Close()
			pg, err := p.Page(context.Background(), f, i+1)
			if err == nil && !bytes.Equal(pg.Image, want[i]) {
				err = fmt.Errorf("page %d: another image", i+1)
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
