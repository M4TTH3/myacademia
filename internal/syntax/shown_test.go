package syntax

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestShown(t *testing.T) {
	src := strings.Join([]string{
		"# Graphs in {math}`O(n)`",
		"See {link}`the slides <Fall 2026/CS451/Slides/05 - Graphs.pdf#page=3>` and {link}`Page ranks#Damping`.",
		"{embed}`05 - Graphs.pdf#page=3` {embed}`a frontier <frontier.png>` {demo}`Drag it <d.html>`",
		":::{callout:tip fold=closed} Remember {math}`x`",
		"## In {link}`a box <B>` ##",
		"```{math}",
		"x^2",
		"```",
		":::",
		"> :::{schedule:course code=CS451} Data",
		"> - [ ] A3 {due}`2026-10-26`",
		"> :::",
		"a {math}`x",
		"y` b",
		"```go",
		"{link}`not a call`",
		"```",
		"Setext",
		"---",
		"",
	}, "\n")
	want := strings.Join([]string{
		"# Graphs in O(n)",
		"See the slides and Page ranks#Damping.",
		" a frontier Drag it",
		" Remember x",
		"## In a box ##",
		"",
		"x^2",
		"",
		"",
		"> CS451 Data",
		"> - [ ] A3 2026-10-26",
		"> ",
		"a x y",
		" b",
		"```go",
		"{link}`not a call`",
		"```",
		"Setext",
		"---",
		"",
	}, "\n")
	d := Parse(src)
	if d.Shown != want {
		t.Errorf("shown:\n%q\nwant\n%q", d.Shown, want)
	}
	heads := []Heading{{1, 1, "Graphs in O(n)", 0}, {2, 5, "In a box", 0}, {2, 18, "Setext", 0}}
	if !reflect.DeepEqual(d.Headings, heads) {
		t.Errorf("headings: %+v", d.Headings)
	}
}

// A diagram is its words, each on its own line, and a refused one its source.
func TestShownDiagram(t *testing.T) {
	src := "> ```{diagram} Four pages\n> <svg viewBox=\"0 0 9 9\">\n>   <text\n> x=\"1\">A &amp; B</text><text>C<tspan>D</tspan></text>\n> </svg>\n> ```\nx\n\n```{diagram} Bad\n<svg/>\n```\n"
	want := ">  Four pages\n> \n\n A & B  CD \n\n> \nx\n\n Bad\n<svg/>\n\n"
	if d := Parse(src); d.Shown != want {
		t.Errorf("shown:\n%q\nwant\n%q", d.Shown, want)
	}
}

func TestQuestions(t *testing.T) {
	src := strings.Join([]string{
		"# Notes",                               // 1
		"## A heading",                          // 2
		":::{question} Why {math}`d` *less* 1?", // 3
		"Source: {link}`slide 2 <a.pdf#page=2>`",
		":::{box}", // 5
		"One.",
		":::",
		"### Inside", // 8
		":::{box}",   // 9
		"Two.",
		":::",
		":::",           // 12
		":::{question}", // 13, no title
		":::{box}",
		"In none.",
		":::",
		":::",
		"> :::{question} Quoted", // 18
		"> :::",
		"",
		":::{question} Why {math}`d` *less* 1?", // 21, not closed
		":::{box} Titled",
		"Refused.",
		":::",
		":::{box}",
		"Three.",
		":::",
	}, "\n")
	d := Parse(src)
	heads := []Heading{{1, 1, "Notes", 0}, {2, 2, "A heading", 0}, {2, 3, "Why d *less* 1?", 1}, {3, 8, "Inside", 0}, {2, 21, "Why d *less* 1?", 2}}
	if !reflect.DeepEqual(d.Headings, heads) {
		t.Errorf("headings: %+v", d.Headings)
	}
	type at struct{ n, line, end int }
	var got []at
	var boxes []int
	for _, q := range d.Questions() {
		got = append(got, at{q.Number, q.Line, q.End})
		for _, b := range q.Boxes {
			boxes = append(boxes, b.Line)
		}
	}
	if !reflect.DeepEqual(got, []at{{1, 3, 12}, {2, 21, 0}}) || !reflect.DeepEqual(boxes, []int{5, 9, 25}) {
		t.Errorf("questions %v, boxes %v", got, boxes)
	}
	if !strings.Contains(d.Shown, "\n Why d *less* 1?\nSource: slide 2\n") {
		t.Errorf("shown: %q", d.Shown)
	}
}

// Whatever is in a note, its lines still count the same.
func TestShownKeepsLines(t *testing.T) {
	for _, file := range []string{"cases.json", "fuzz.json"} {
		b, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		var cases []testCase
		if err := json.Unmarshal(b, &cases); err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			if got, want := strings.Count(Parse(c.Src).Shown, "\n"), strings.Count(normalize(c.Src), "\n"); got != want {
				t.Errorf("%s: %d line breaks, want %d: %q", c.Name, got, want, c.Src)
			}
		}
	}
}
