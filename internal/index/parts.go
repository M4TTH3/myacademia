package index

import (
	"slices"
	"strings"

	"myacademia/internal/syntax"
)

// A part of a text file holds about maxPart bytes. A section's end shorter
// than minPart stays with what is before it. After maxFileParts parts, a
// text file is cut only by size and the pages of a PDF are left out. Every
// part repeats its headings and the title, so each is cut to maxHead bytes.
const (
	maxPart      = 1500
	minPart      = 400
	maxFileParts = 5000
	maxHead      = 200
)

// part is a piece of a file that search finds by itself: lines of a text
// file, or a page of a PDF. A file without text has one empty part, found
// by its name.
type part struct {
	line, last int // from 1, 0 in a PDF
	page       int // from 1, 0 in a text file
	head       string
	text       string
}

// textParts cuts a text file at its headings, and a long section at blank
// lines. A part's head is the path of headings it is under, less the title.
func textParts(text string, headings []syntax.Heading) []part {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	at := map[int]syntax.Heading{}
	titled := false
	for _, h := range headings {
		h.Text = short(h.Text)
		if h.Level == 1 && !titled {
			titled, h.Text = true, "" // the title
		}
		at[h.Line-1] = h
	}
	left := make([]int, len(lines)) // the bytes after each line in its section
	for i := len(lines) - 2; i >= 0; i-- {
		if _, ok := at[i+1]; !ok {
			left[i] = left[i+1] + len(lines[i+1]) + 1
		}
	}

	var out []part
	var above []syntax.Heading
	start, size, body := 0, 0, false // body is whether the part holds more than headings
	flush := func(end int) {
		from, to := start, end
		start, size, body = end, 0, false
		for from < to && strings.TrimSpace(lines[from]) == "" {
			from++
		}
		for to > from && strings.TrimSpace(lines[to-1]) == "" {
			to--
		}
		if from == to {
			return
		}
		var heads []string
		for _, h := range above {
			if h.Text != "" {
				heads = append(heads, h.Text)
			}
		}
		out = append(out, part{line: from + 1, last: to, head: strings.Join(heads, " > "), text: strings.Join(lines[from:to], "\n")})
	}
	for i, l := range lines {
		blank := strings.TrimSpace(l) == ""
		if h, ok := at[i]; ok {
			if body && len(out) < maxFileParts {
				flush(i)
			}
			above = append(slices.DeleteFunc(above, func(a syntax.Heading) bool { return a.Level >= h.Level }), h)
		} else if !blank {
			body = true
		}
		size += len(l) + 1
		if size > maxPart && left[i] > minPart && (blank || size > 4*maxPart) {
			flush(i + 1)
		}
	}
	flush(len(lines))
	return out
}

// pageParts are the pages of a PDF that have text.
func pageParts(pages []string) []part {
	var out []part
	for i, t := range pages {
		if t != "" && len(out) < maxFileParts {
			out = append(out, part{page: i + 1, text: t})
		}
	}
	return out
}

// short cuts a heading or title to maxHead bytes.
func short(s string) string {
	if len(s) <= maxHead {
		return s
	}
	return strings.ToValidUTF8(s[:maxHead], "")
}
