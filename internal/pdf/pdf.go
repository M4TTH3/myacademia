// Package pdf renders one page of a PDF as an image and reads the text of
// its pages, with poppler's command-line tools (pdfinfo, pdftoppm and
// pdftotext).
//
// The PDF is handed to each tool as an open file descriptor, never a path,
// so a tool cannot reach anything the caller did not open. There is no
// shell, the environment is empty, every run has a deadline and a cap on
// what it may print, and only a few run at once. Poppler's messages can
// quote the file, so they are discarded.
package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"myacademia/internal/limit"
)

const (
	// Timeout bounds the runs of one Page or Text.
	Timeout = 30 * time.Second
	// LongEdge is the image's longest side in pixels. It is the most a
	// standard-resolution Claude model keeps, so a slide costs about 1,600
	// to 2,400 image tokens.
	LongEdge = 1568
	// MaxImage is the largest image returned. A PNG over it is tried again
	// as a JPEG.
	MaxImage = 1 << 20

	maxInfo  = 64 << 10
	maxText  = 4 << 20
	parallel = 2
)

var (
	// ErrNotPDF means poppler could not open the file: it is not a PDF, it
	// is damaged, or it needs a password.
	ErrNotPDF = errors.New("not a readable PDF")
	// ErrTimeout means poppler did not finish in time.
	ErrTimeout = errors.New("the PDF took too long to read")
	// ErrMissing means poppler's tools are not installed.
	ErrMissing = errors.New("poppler-utils is not installed on the server")
	// ErrTooLarge means the page is over MaxImage even as a JPEG.
	ErrTooLarge = errors.New("the page is too detailed for an image")
)

// BadPageError is a page outside the PDF.
type BadPageError struct{ Pages int }

func (e *BadPageError) Error() string { return fmt.Sprintf("the PDF has %d pages", e.Pages) }

// Page is one page of a PDF.
type Page struct {
	Pages int    // pages in the PDF
	Image []byte // the page as PNG or JPEG
	MIME  string // image/png or image/jpeg
}

// Poppler runs poppler's tools.
type Poppler struct {
	info, ppm, text string
	slots           chan struct{}
	timeout         time.Duration
}

// Look finds poppler's tools on PATH. With them missing it returns a
// Poppler whose Page and Text fail with ErrMissing, and the error.
func Look() (*Poppler, error) {
	p := &Poppler{slots: make(chan struct{}, parallel), timeout: Timeout}
	for name, dst := range map[string]*string{"pdfinfo": &p.info, "pdftoppm": &p.ppm, "pdftotext": &p.text} {
		bin, err := exec.LookPath(name)
		if err == nil {
			bin, err = filepath.Abs(bin)
		}
		if err != nil {
			return &Poppler{}, ErrMissing
		}
		*dst = bin
	}
	return p, nil
}

// start waits for a slot. done gives it back.
func (p *Poppler) start(ctx context.Context) (_ context.Context, done func(), err error) {
	if p.slots == nil {
		return nil, nil, ErrMissing
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	select {
	case p.slots <- struct{}{}:
		return ctx, func() { <-p.slots; cancel() }, nil
	case <-ctx.Done():
		cancel()
		return nil, nil, ErrTimeout
	}
}

// Apart is p with a slot of its own, for work that should not wait for the
// tools or hold them up.
func (p *Poppler) Apart() *Poppler {
	q := *p
	if q.slots != nil {
		q.slots = make(chan struct{}, 1)
	}
	return &q
}

// Text reads the text of pages from to to of the PDF open in f, "" for a
// page without any, such as a scan, and counts the PDF's pages. After 4 MB
// of text it gives fewer pages than asked. It seeks f.
func (p *Poppler) Text(ctx context.Context, f *os.File, from, to int) (pages []string, total int, err error) {
	ctx, done, err := p.start(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer done()
	if total, err = p.count(ctx, f); err != nil {
		return nil, 0, err
	}
	if from < 1 || from > total {
		return nil, total, &BadPageError{Pages: total}
	}
	to = min(to, total)
	out, over, err := p.run(ctx, f, maxText, p.text, "-f", strconv.Itoa(from), "-l", strconv.Itoa(to), "-enc", "UTF-8", input, "-")
	if err != nil {
		return nil, total, err
	}
	// Each page ends with a form feed.
	pages = strings.Split(strings.TrimSuffix(strings.ToValidUTF8(string(out), ""), "\f"), "\f")
	if over && len(pages) > 1 {
		pages = pages[:len(pages)-1] // the last one is cut
	}
	pages = pages[:min(len(pages), to-from+1)]
	for i, t := range pages {
		pages[i] = strings.TrimSpace(t)
	}
	return pages, total, nil
}

// count reads how many pages the PDF has.
func (p *Poppler) count(ctx context.Context, f *os.File) (int, error) {
	info, _, err := p.run(ctx, f, maxInfo, p.info, input)
	if err != nil {
		return 0, err
	}
	m := pagesLine.FindSubmatch(info)
	if m == nil {
		return 0, ErrNotPDF
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil || n < 1 {
		return 0, ErrNotPDF
	}
	return n, nil
}

// Page reads page n (from 1) of the PDF open in f. It seeks f.
func (p *Poppler) Page(ctx context.Context, f *os.File, n int) (Page, error) {
	ctx, done, err := p.start(ctx)
	if err != nil {
		return Page{}, err
	}
	defer done()

	var pg Page
	if pg.Pages, err = p.count(ctx, f); err != nil {
		return Page{}, err
	}
	if n < 1 || n > pg.Pages {
		return pg, &BadPageError{Pages: pg.Pages}
	}
	num := strconv.Itoa(n)

	// PNG keeps slide text sharp and is small for flat slides. A photo-heavy
	// page gets a JPEG instead.
	page := []string{"-f", num, "-l", num, "-scale-to", strconv.Itoa(LongEdge), "-cropbox"}
	for _, format := range [][]string{{"-png"}, {"-jpeg", "-jpegopt", "quality=85"}} {
		img, over, err := p.run(ctx, f, MaxImage, p.ppm, slices.Concat(page, format, []string{input})...)
		if err != nil {
			return pg, err
		}
		if !over && len(img) > 0 {
			pg.Image, pg.MIME = img, "image/png"
			if format[0] == "-jpeg" {
				pg.MIME = "image/jpeg"
			}
			return pg, nil
		}
	}
	return pg, ErrTooLarge
}

// input names descriptor 3 for poppler. On Linux the tool opens the file
// afresh through /proc, so it can seek. Its fd:// reader would copy the
// whole file into memory first.
var input = func() string {
	if runtime.GOOS == "linux" {
		return "/proc/self/fd/3"
	}
	return "fd://3"
}()

var pagesLine = regexp.MustCompile(`(?m)^Pages:\s+(\d+)\s*$`)

// run runs a tool with f as descriptor 3 and returns what it printed, up
// to most bytes. over says it printed more, and the tool was stopped.
func (p *Poppler) run(ctx context.Context, f *os.File, most int, bin string, args ...string) (out []byte, over bool, err error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	var buf bytes.Buffer
	w := &limit.Writer{W: &buf, Left: int64(most), Err: errOver}
	cmd.Stdout = w
	err = cmd.Run()
	switch {
	case w.Over:
		// Too much output: the pipe was closed and the tool stopped.
		return buf.Bytes(), true, nil
	case ctx.Err() != nil:
		return nil, false, ErrTimeout
	case err != nil:
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.Exited() {
			// Exit 1 is poppler's "could not open the PDF". One that was
			// killed, as when memory runs out, says nothing of the PDF.
			return nil, false, ErrNotPDF
		}
		return nil, false, fmt.Errorf("run %s: %w", filepath.Base(bin), err)
	}
	return buf.Bytes(), false, nil
}

var errOver = errors.New("too much output")
