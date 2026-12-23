package syntax

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the expected results in testdata")

// testCase is one entry of testdata/cases.json, which the web app's
// parser is tested against too.
type testCase struct {
	Name     string    `json:"name"`
	Src      string    `json:"src"`
	Nodes    []Node    `json:"nodes"`
	Problems []Problem `json:"problems"`
}

// parsed is Parse as the fixtures have it: lists not nil, and no block ends,
// which only Go reads.
func parsed(src string) Doc {
	d := Parse(src)
	if d.Nodes == nil {
		d.Nodes = []Node{}
	}
	if d.Problems == nil {
		d.Problems = []Problem{}
	}
	for i := range d.Nodes {
		d.Nodes[i].End = 0
	}
	return d
}

func TestCases(t *testing.T) {
	b, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []testCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		d := parsed(c.Src)
		if *update {
			cases[i].Nodes, cases[i].Problems = d.Nodes, d.Problems
			continue
		}
		if !reflect.DeepEqual(d.Nodes, c.Nodes) {
			t.Errorf("%s: nodes\n got %+v\nwant %+v", c.Name, d.Nodes, c.Nodes)
		}
		if !reflect.DeepEqual(d.Problems, c.Problems) {
			t.Errorf("%s: problems\n got %+v\nwant %+v", c.Name, d.Problems, c.Problems)
		}
	}
	if *update {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(cases); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("testdata/cases.json", b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCalls(t *testing.T) {
	s := "- [ ] A3 {due}`2026-10-26` {time}`23:59` and `{due}`x``"
	got := Calls(s)
	if len(got) != 2 {
		t.Fatalf("got %d calls, want 2: %+v", len(got), got)
	}
	if s[got[0].Start:got[0].End] != "{due}`2026-10-26`" || got[0].Body != "2026-10-26" || got[0].Err != "" {
		t.Errorf("first call: %+v", got[0])
	}
	if s[got[1].Start:got[1].End] != "{time}`23:59`" {
		t.Errorf("second call: %+v", got[1])
	}
}

func TestTarget(t *testing.T) {
	for _, c := range []struct{ in, text, path, frag string }{
		{"Graphs", "", "Graphs", ""},
		{"Lectures#PageRank", "", "Lectures", "PageRank"},
		{"the lectures <Lectures#PageRank>", "the lectures", "Lectures", "PageRank"},
		{"#Heading", "", "", "Heading"},
		{" a <b> c <deck.pdf#page=3> ", "a <b> c", "deck.pdf", "page=3"},
		{"<Note>", "", "Note", ""},
		{"x > y", "", "x > y", ""},
	} {
		text, p, f := Target(c.in)
		if text != c.text || p != c.path || f != c.frag {
			t.Errorf("Target(%q) = %q, %q, %q", c.in, text, p, f)
		}
	}
}

func TestCodeSpan(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"x^2", "`x^2`"},
		{"a`b", "``a`b``"},
		{"`a", "`` `a ``"},
		{" a ", "`  a  `"},
		{" ", "` `"},
		{"a``b`", "``` a``b` ```"},
	} {
		got := codeSpan(c.in)
		if got != c.want {
			t.Errorf("codeSpan(%q) = %q, want %q", c.in, got, c.want)
		}
		// What CommonMark reads back is what went in.
		calls := Calls("{math}" + got)
		if len(calls) != 1 || calls[0].Body != c.in {
			t.Errorf("codeSpan(%q) reads back as %+v", c.in, calls)
		}
	}
}

func TestCheckList(t *testing.T) {
	for _, good := range []string{"term: Fall 2026\nstatus: all\n\nlimit: 5\nfrom: 2026-09-01", ""} {
		if err := checkList(good); err != "" {
			t.Errorf("checkList(%q): %s", good, err)
		}
	}
	for _, bad := range []string{"status: soon", "limit: 0", "limit: x", "to: 2026-02-30", "colour: red", "term", "term: a\nterm: b"} {
		if checkList(bad) == "" {
			t.Errorf("checkList(%q) took it", bad)
		}
	}
}

func TestTasksAndEnds(t *testing.T) {
	src := "# Fall *2026*\n\n" + // 1
		":::{schedule:course code=CS451} Name\n" + // 3
		"```{schedule:info}\n" + // 4
		"weight: A | 50%\n" + // 5
		"```\n" + // 6
		"- [ ] A1\n" + // 7
		"  more about A1\n" + // 8
		"\n" + // 9
		"  - [x] part\n" + // 10
		"\n" + // 11
		"- Not a task\n" + // 12
		"- [ ] A2\n" + // 13
		"\n" + // 14
		":::\n" + // 15
		"- [ ] after\n" + // 16
		"\n" + // 17
		"> - [ ] quoted\n" + // 18
		"```{math}\nx\n" // 19, not closed
	d := Parse(src)
	if d.Title != "Fall *2026*" {
		t.Errorf("title %q", d.Title)
	}
	want := []Task{{7, 10}, {10, 10}, {13, 13}, {16, 16}, {18, 18}}
	if !reflect.DeepEqual(d.Tasks, want) {
		t.Errorf("tasks %v, want %v", d.Tasks, want)
	}
	var ends []int
	for _, n := range d.Nodes {
		ends = append(ends, n.End)
	}
	if !reflect.DeepEqual(ends, []int{15, 6, 0}) {
		t.Errorf("ends %v", ends)
	}
}

func TestReadInfo(t *testing.T) {
	in, err := ReadInfo("link: Learn | https://learn.example.edu\n\nlink: Notes | CS451/Lectures#Week 3\nweight: Assignments | 3 * 10%\n")
	want := Info{
		Links:   []InfoLink{{"Learn", "https://learn.example.edu", true}, {"Notes", "CS451/Lectures#Week 3", false}},
		Weights: []InfoWeight{{"Assignments", "3 * 10%"}},
	}
	if err != "" || !reflect.DeepEqual(in, want) {
		t.Errorf("%+v %q", in, err)
	}
}

// The table is all that keeps a drawing harmless: no attribute loads, links, styles or runs
// something, and no pattern takes its value with more around it.
func TestDiagramTable(t *testing.T) {
	risky := regexp.MustCompile(`(?i)^on|href|src|style|fill|stroke|filter|mask|clip|marker|cursor|^id$`)
	for name, el := range drawing.Elements {
		for _, key := range attrNames(name, el) {
			if risky.MatchString(key) {
				t.Errorf("<%s> takes %s", name, key)
			}
		}
	}
	for kind, v := range drawing.Values {
		like := v.Like
		if kind == "steps" {
			like = "2-3"
		}
		if !v.Pattern.MatchString(like) {
			t.Errorf("%s refuses %q", kind, like)
		}
		for _, bad := range []string{like + " url(#x)", "url(#x) " + like, "", "x"} {
			if v.Pattern.MatchString(bad) {
				t.Errorf("%s takes %q", kind, bad)
			}
		}
	}
}

// The web app has the same test. The cases are too small for it.
func TestDiagramSize(t *testing.T) {
	drawn := func(n int) string {
		const around = `<svg viewBox="0 0 9 9"><text></text></svg>`
		_, msg := readDiagram(strings.Replace(around, "</text>", strings.Repeat("😀", n-len(around))+"</text>", 1))
		return msg
	}
	if msg := drawn(maxDiagram); msg != "" {
		t.Error(msg)
	}
	if msg := drawn(maxDiagram + 1); msg != "a diagram takes at most 65536 characters" {
		t.Error(msg)
	}
}
