package index

import (
	"fmt"
	"strings"
	"testing"

	"myacademia/internal/syntax"
)

func partsOf(src string) []part {
	doc := syntax.Parse(src)
	return textParts(doc.Shown, doc.Headings)
}

func TestParts(t *testing.T) {
	src := "---\ntags: a\n---\n\n# Graphs\n\nIntro.\n\n## Algorithm\n\n### Damping {math}`d`\n\nText.\n\n```\n## not a heading\n```\n\n## Ends\n\nMore.\n\n## Empty\n"
	var got []string
	for _, p := range partsOf(src) {
		got = append(got, fmt.Sprintf("%d-%d %s", p.line, p.last, p.head))
	}
	want := "1-3 , 5-7 , 9-17 Algorithm > Damping d, 19-21 Ends, 23-23 Empty"
	if g := strings.Join(got, ", "); g != want {
		t.Errorf("parts:\n got %s\nwant %s", g, want)
	}
	if ps := partsOf("\n \n"); len(ps) != 0 {
		t.Errorf("blank note: %+v", ps)
	}
	if ps := partsOf(""); len(ps) != 0 {
		t.Errorf("empty note: %+v", ps)
	}
}

// A question of a session's notes is found by itself, under its title.
func TestPartsOfQuestions(t *testing.T) {
	src := "# Notes\n\n:::{question} How does rank move?\n:::{box}\nAlong links.\n:::\n:::\n\n:::{question} Why {math}`d`?\n:::{box}\nDead ends.\n:::\n:::\n"
	var got []string
	for _, p := range partsOf(src) {
		got = append(got, fmt.Sprintf("%d-%d %s", p.line, p.last, p.head))
	}
	if g := strings.Join(got, ", "); g != "1-5 How does rank move?, 9-11 Why d?" {
		t.Errorf("parts: %s", g)
	}
}

// Parts hold every line that is not blank once, in order, whatever the size of the sections.
func TestPartsCoverTheFile(t *testing.T) {
	para := strings.Repeat("word ", 60)
	long := "# T\n" + strings.Repeat(para+"\n\n", 40) + "## B\n" + strings.Repeat(para+"\n", 100) + "## C\nshort\n"
	next, sizes := 1, 0
	lines := strings.Split(long, "\n")
	for _, p := range partsOf(long) {
		for ; next < p.line; next++ {
			if strings.TrimSpace(lines[next-1]) != "" {
				t.Fatalf("line %d is in no part", next)
			}
		}
		if p.text != strings.Join(lines[p.line-1:p.last], "\n") {
			t.Fatalf("lines %d-%d hold %q", p.line, p.last, p.text)
		}
		if len(p.text) > 4*maxPart+len(para)+1 {
			t.Errorf("lines %d-%d are %d bytes", p.line, p.last, len(p.text))
		}
		next = p.last + 1
		sizes++
	}
	if next != len(lines) || sizes < 12 {
		t.Errorf("%d parts, up to line %d of %d", sizes, next, len(lines))
	}
}
