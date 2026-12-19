// Package pdf renders one page of a PDF as an image, with poppler's
// command-line tools (pdfinfo and pdftoppm).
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
	"time"
)

const (
	// Timeout bounds the runs that read one page.
	Timeout = 30 * time.Second
	// LongEdge is the image's longest side in pixels. It is the most a
	// standard-resolution Claude model keeps, so a slide costs about 1,600
	// to 2,400 image tokens.
	LongEdge = 1568
	// MaxImage is the largest image returned. A PNG over it is tried again
	// as a JPEG.
	MaxImage = 1 << 20

	maxInfo  = 64 << 10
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
	info, ppm string
	slots     chan struct{}
	timeout   time.Duration
}

// Look finds poppler's tools on PATH. With them missing it returns a
// Poppler whose Page fails with ErrMissing, and the error.
func Look() (*Poppler, error) {
	p := &Poppler{slots: make(chan struct{}, parallel), timeout: Timeout}
	for name, dst := range map[string]*string{"pdfinfo": &p.info, "pdftoppm": &p.ppm} {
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

// Page reads page n (from 1) of the PDF open in f. It seeks f.
func (p *Poppler) Page(ctx context.Context, f *os.File, n int) (Page, error) {
	if p.slots == nil {
		return Page{}, ErrMissing
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return Page{}, ErrTimeout
	}

	info, _, err := p.run(ctx, f, maxInfo, p.info, input)
	if err != nil {
		return Page{}, err
	}
	m := pagesLine.FindSubmatch(info)
	if m == nil {
		return Page{}, ErrNotPDF
	}
	var pg Page
	if pg.Pages, err = strconv.Atoi(string(m[1])); err != nil || pg.Pages < 1 {
		return Page{}, ErrNotPDF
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
// to limit bytes. over says it printed more, and the tool was stopped.
func (p *Poppler) run(ctx context.Context, f *os.File, limit int, bin string, args ...string) (out []byte, over bool, err error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	var buf bytes.Buffer
	w := &capWriter{w: &buf, left: limit}
	cmd.Stdout = w
	err = cmd.Run()
	switch {
	case w.over:
		// Too much output: the pipe was closed and the tool stopped.
		return buf.Bytes(), true, nil
	case ctx.Err() != nil:
		return nil, false, ErrTimeout
	case err != nil:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			// Exit 1 is poppler's "could not open the PDF".
			return nil, false, ErrNotPDF
		}
		return nil, false, fmt.Errorf("run %s: %w", filepath.Base(bin), err)
	}
	return buf.Bytes(), false, nil
}

var errOver = errors.New("too much output")

type capWriter struct {
	w    io.Writer
	left int
	over bool
}

func (c *capWriter) Write(b []byte) (int, error) {
	if len(b) > c.left {
		c.over = true
		c.w.Write(b[:c.left])
		c.left = 0
		return 0, errOver
	}
	c.left -= len(b)
	return c.w.Write(b)
}
