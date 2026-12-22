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
		"{embed}`05 - Graphs.pdf#page=3` {embed}`a frontier <frontier.png>`",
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
		" a frontier",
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
	heads := []Heading{{1, 1, "Graphs in O(n)"}, {2, 5, "In a box"}, {2, 18, "Setext"}}
	if !reflect.DeepEqual(d.Headings, heads) {
		t.Errorf("headings: %+v", d.Headings)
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
