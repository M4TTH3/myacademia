package syntax

import (
	"slices"
	"strings"

	"github.com/yuin/goldmark/text"
)

// Heading is a heading in a note, or a question, which counts as one of
// level 2.
type Heading struct {
	Level    int
	Line     int    // from 1
	Text     string // as a reader sees it
	Question int    // the question's number, from 1, 0 for a heading
}

// heading adds h, whose text is lines.
func (w *walker) heading(lines *text.Segments, h Heading) {
	from, to := lines.At(0).Start, lines.At(lines.Len()-1).Stop
	h.Line = w.t.lineOf(from) + 1
	w.d.Headings = append(w.d.Headings, h)
	w.heads = append(w.heads, [2]int{from, to})
}

// cut is a piece of the source a reader sees as text instead.
type cut struct {
	from, to int
	text     string
}

// cutLine cuts from off to the end of its line.
func (w *walker) cutLine(off int, text string) {
	end := off
	for end < len(w.t.src) && w.t.src[end] != '\n' {
		end++
	}
	w.cuts = append(w.cuts, cut{off, end, text})
}

// cutOpening cuts the marks and braces that open a block, and keeps its
// course code and the title after them.
func (w *walker) cutOpening(off int, n Node) {
	line := w.t.src[off:]
	end := slices.Index(line, '}')
	if nl := slices.Index(line, '\n'); end < 0 || (nl >= 0 && nl < end) {
		return // the braces are not closed
	}
	w.cuts = append(w.cuts, cut{off, off + end + 1, n.Attr("code")})
}

// shownCall is what a reader sees of an inline call: a link's text or where
// it goes, an embed's or demo's text, and any other call's body.
func shownCall(n Node) string {
	switch n.Name {
	case "link", "embed", "demo":
		text, _, _ := Target(n.Body)
		if text == "" && n.Name == "link" {
			return trim(n.Body)
		}
		return text
	}
	return n.Body
}

// shown is the source from from to to with its cuts made. Each line stays a line.
func (w *walker) shown(from, to int) string {
	var b strings.Builder
	i, _ := slices.BinarySearchFunc(w.cuts, from, func(c cut, at int) int { return c.from - at })
	for ; i < len(w.cuts) && w.cuts[i].to <= to; i++ {
		c := w.cuts[i]
		if c.from < from {
			continue // inside the cut before
		}
		b.Write(w.t.src[from:c.from])
		b.WriteString(c.text)
		for range strings.Count(string(w.t.src[c.from:c.to]), "\n") - strings.Count(c.text, "\n") {
			b.WriteByte('\n')
		}
		from = c.to
	}
	b.Write(w.t.src[from:to])
	return b.String()
}

// text fills in the headings' text and what a reader sees of the note.
func (w *walker) text() {
	slices.SortStableFunc(w.cuts, func(a, b cut) int { return a.from - b.from })
	for i, at := range w.heads {
		w.d.Headings[i].Text = trim(w.shown(at[0], at[1]))
	}
	w.d.Shown = w.shown(0, len(w.t.src))
}
