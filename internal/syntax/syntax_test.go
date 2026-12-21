package syntax

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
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
		d := Parse(c.Src)
		if d.Nodes == nil {
			d.Nodes = []Node{}
		}
		if d.Problems == nil {
			d.Problems = []Problem{}
		}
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
