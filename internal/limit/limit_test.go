package limit

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestWriter(t *testing.T) {
	full := errors.New("full")
	for _, c := range []struct {
		in   []string
		err  error
		out  string
		over bool
	}{
		{[]string{"abc", "de"}, full, "abcde", false},
		{[]string{"abc", "def"}, full, "abcde", true},
		{[]string{"abcdefgh"}, nil, "abcde", true},
		{[]string{"abcde", "", "f", "g"}, nil, "abcde", true},
	} {
		var b strings.Builder
		w := &Writer{W: &b, Left: 5, Err: c.err}
		_, err := io.Copy(w, io.MultiReader(readers(c.in)...))
		if b.String() != c.out || w.Over != c.over || (c.over && !errors.Is(err, c.err)) || (!c.over && err != nil) {
			t.Errorf("%q: wrote %q, over %v, %v", c.in, b.String(), w.Over, err)
		}
	}
}

func readers(in []string) []io.Reader {
	var out []io.Reader
	for _, s := range in {
		out = append(out, strings.NewReader(s))
	}
	return out
}
