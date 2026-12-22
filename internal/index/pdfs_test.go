package index

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"myacademia/internal/pdf"
	"myacademia/internal/store"
	"myacademia/internal/vault"
)

// stubPDF gives err, or each PDF's own bytes as its one page. It waits for
// a value from hold before it does, if that is set.
type stubPDF struct {
	hold  chan struct{}
	err   error
	calls int
}

func (s *stubPDF) Text(_ context.Context, f *os.File, _, _ int) ([]string, int, error) {
	s.calls++
	if s.hold != nil {
		<-s.hold
	}
	b, err := io.ReadAll(f)
	if s.err != nil {
		err = s.err
	}
	return []string{string(b)}, 1, err
}

func stubIndex(t *testing.T, s *stubPDF) (*Index, *vault.Vault) {
	t.Helper()
	data, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { data.Close() })
	v, err := vault.Open(vault.Options{Dir: data.Vault, MaxFileSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	x := New(data.DB, v, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	v.Observe(x.Apply)
	return x, v
}

func write(t *testing.T, v *vault.Vault, p, text, base string) string {
	t.Helper()
	w, err := v.Write(ctx, "web", p, strings.NewReader(text), base)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return w.Hash
}

// A PDF that could not be read is found by name, and its text once a later
// pass reads it. One that is no PDF is not tried again.
func TestReadPDFsAgain(t *testing.T) {
	s := &stubPDF{err: errors.New("no memory")}
	x, v := stubIndex(t, s)
	write(t, v, "deck.pdf", "kernel trick", "")
	x.ReadPDFs(ctx)
	if len(search(t, x, "deck")) != 1 || len(search(t, x, "kernel")) != 0 {
		t.Fatal("an unread PDF is not found by its name alone")
	}
	if st, err := x.Reconcile(ctx); err != nil || st.Updated != 0 {
		t.Fatalf("reconcile: %+v %v", st, err)
	}
	s.err = pdf.ErrMissing
	x.ReadPDFs(ctx)
	s.err = nil
	if n := x.ReadPDFs(ctx); n != 1 {
		t.Fatalf("read %d", n)
	}
	if hs := search(t, x, "kernel"); len(hs) != 1 || hs[0].Page != 1 {
		t.Fatalf("after the retry: %+v", hs)
	}

	for _, err := range []error{pdf.ErrNotPDF, pdf.ErrTimeout} {
		s.err, s.calls = err, 0
		write(t, v, err.Error()+".pdf", err.Error(), "")
		x.ReadPDFs(ctx)
		x.Reconcile(ctx)
		x.ReadPDFs(ctx)
		if s.calls != 1 {
			t.Errorf("%v: read %d times", err, s.calls)
		}
	}
}

// Nothing waits for poppler, and what changed meanwhile wins.
func TestReadPDFsApart(t *testing.T) {
	s := &stubPDF{hold: make(chan struct{})}
	x, v := stubIndex(t, s)
	h := write(t, v, "Term/a.pdf", "first words", "")
	write(t, v, "Term/b.pdf", "other words", "")
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { x.Run(runCtx); close(done) }()
	t.Cleanup(func() { stop(); <-done })

	s.hold <- struct{}{} // one is read, and the next is being read or waits
	write(t, v, "note.md", "hi", "")
	write(t, v, "Term/a.pdf", "second words", h)
	if _, err := v.Move(ctx, "web", "Term", "Old", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	close(s.hold)
	for i := 0; ; i++ {
		got := paths(search(t, x, "second"))
		if len(got) == 1 && got[0] == "Old/a.pdf" && len(search(t, x, "other")) == 1 {
			break
		}
		if i == 500 {
			t.Fatalf("second words: %v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := search(t, x, "first"); len(got) != 0 {
		t.Fatalf("the old text is still found: %+v", got)
	}
}

// A note cannot make the index much larger than itself.
func TestPartsAreBounded(t *testing.T) {
	x, v := stubIndex(t, &stubPDF{})
	long := strings.Repeat("h", 100_000)
	write(t, v, "n.md", "# "+long+"\n\n## "+long+"\n"+strings.Repeat("### a\nb\n", 20_000), "")
	var n, size int
	if err := x.db.QueryRow(`SELECT count(*), sum(length(title) + length(head)) FROM parts_fts`).Scan(&n, &size); err != nil {
		t.Fatal(err)
	}
	if n > maxFileParts+100 || size > n*(3*maxHead) {
		t.Fatalf("%d parts repeat %d bytes of headings", n, size)
	}
	if p := pageParts(strings.Split(strings.Repeat("a\f", 2*maxFileParts), "\f")); len(p) != maxFileParts {
		t.Fatalf("%d pages", len(p))
	}
}

// A file found by its name alone has no place.
func TestNamedOnly(t *testing.T) {
	x := notes(t, map[string]string{"Zebra.md": "# Zebra\n\nStripes.\n\n## Food\n\nGrass.\n", "b.md": "# B\n\n## Zebra crossing\n\nLook both ways.\n"})
	fs, _ := find(t, x, "zebra", "")
	got := map[string]string{}
	for _, f := range fs {
		got[f.Path] = fmt.Sprint(said([]Found{f}))
	}
	if len(got) != 2 || got["b.md"] != "[b.md:1-5]" || got["Zebra.md"] != "[Zebra.md:1-3]" {
		t.Fatalf("places: %v", got)
	}
	x = notes(t, map[string]string{"Zebra.md": "Stripes.\n\n## Food\n\nGrass.\n"})
	fs, _ = find(t, x, "zebra", "")
	if len(fs) != 1 || len(fs[0].Places) != 0 {
		t.Fatalf("by name: %+v", fs)
	}
	if hs := search(t, x, "zebra"); len(hs) != 1 || hs[0].Line != 0 || hs[0].Snippet != "" {
		t.Fatalf("web search by name: %+v", hs)
	}
}
