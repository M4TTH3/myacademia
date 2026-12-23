package syntax

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The generated corpus. Notes are made from pieces that sit near the edges
// of the syntax, so the Go and web parsers are compared on far more than
// the hand-written cases. -update writes it again from the seed below.
// The web tests read the same file.

const (
	fuzzSeed  = 489
	fuzzNotes = 800
	fuzzFile  = "testdata/fuzz.json"
)

var (
	fuzzInline = []string{"word", "{math}`x^2`", "{math}``a`b``", "{nope}`x`", "{link}`Graphs`", "{link}`a <b#c>`",
		"{embed width=4}`p.png`", "{demo}`a.html`", "{demo}`T <a.HTMW>`", "{demo}`a.png`", "{due}`2026-10-26`", "{due}`2026-02-30`", "{time}`19:00`", "{math", "}`", "`", "``",
		"{x}`a", "b`", "[[Graphs]]", "[[a|b]]", "![[p.png|400]]", "![[#x]]", "$x$", "$5", "$$y$$", "$", "\\$", "\\{",
		"📅 2026-10-26", "⏰ 7:00 pm", "✅ 2026-01-01", "*em*", "**b**", "~~s~~", "[l](u)", "![a](b.png)",
		"![alt {math}`z`](i.png)", "<http://x.com/$a$>", "http://x.com/[[q]]", "a|b", "\\|", "www.x.com/$a$",
		"_http://x.com/[[q]]_", "<br>", "&amp;", "{math:display}`q`", "{callout:note}`x`", " ", "\t",
		"{link}`W#W`", "{embed}`Wx.pdf#page=2W`", "{embedWwidth=4}`p.png`", "{xW}`a`", "[[WGraphsW]]", "$xW$", "📅W2026-10-26",
		"{weight}`A`", "{weight}`WAW`", "{weight}`B`"}
	fuzzStarts = []string{"", "", "", "- ", "* ", "1. ", "> ", "> > ", "- [ ] ", "- [x] ", "  ", "    ", "# ", "| ", "\t", "- > ", "W"}
	fuzzBlocks = []string{":::{callout:note}", ":::{callout:tip fold=closed} Title $t$", "::::{callout:info}", ":::{nope} arg",
		":::", "::::", "::: ", ":::W{callout:note}", ":::{callout:noteW}WTitle", "```", "```{math}", "```{math}W", "```W{math}",
		"```{schedule:list}", "```tasks", "~~~", "````", "$$", "$$ a", "b $$", "$$x$$", "> [!note] T", "> [!tip]- ",
		"> [!tipW] T", "---", "---W", "***", "| a | b |", "| - | - |", "|W-W|W-W|", "| {math}`a|b` | c |", "", "",
		"term: Fall 2026", "termW:WFall 2026", "status: maybe", "limit: 3", "from: 2026-01-01", "<div>", "[ref]: http://x",
		"- [ ] t {due}`2026-01-01` {time}`9:00`", ":::{schedule:course code=CS451} Name", ":::{schedule:course code=cs451}",
		"::::{schedule:course code=X1}", ":::{schedule:course}", "```{schedule:info}", "weight: A | 50%", "weight: A | 5%",
		"weightW:WAW|W5%", "link: L | https://x.com", "link: L | javascript:x", "- [ ] A1 {weight}`A`", "- [ ] t {weight}`B` {weight}`A`",
		"```{schedule:info}\nweight: A | 50%\nlink: L | https://x.com\n```", "```{schedule:info}\nweight: B | 5%\n```",
		":::{question} Why {math}`d`?", ":::{question}", ":::{questionW}W", "::::{question}WQ", ":::{box}", ":::{box}", ":::{box} T", "::::{box}",
		":::{box}\nword\n:::", ":::{steps}", ":::{step} S", ":::{step} S\nword\n:::", ":::{step}", "```{diagram}"}
	// Diagrams are made of these, in an svg or not, and often shared by steps.
	fuzzSVG = []string{"<g>", "</g>", "<g class=\"blue\">", "<circle cx=\"1\" cy=\"2\" r=\"3\"/>", "<circle r=\"1|2\"/>", "<circle r=\"1|2|3\" />",
		"<rect\n x=\"1\"\n/>", "<path d=\"M1 2L3 4\" class=\"arrow dashed\"/>", "<path d=\"url(x)\"/>", "<line x1=\"-1.5\" y2=\".5\"></line>",
		"<text x=\"1\">", "</text>", "word", "a &amp; b &lt;", "&nbsp;", "&", "<text>one</text>", "<text>a<tspan dy=\"4\">b</tspan></text>", "<tspan>",
		"<text data-step=\"2\">x</text>", "<g data-step=\"1-\" data-hot=\"1-2\">", "<g data-step=\"3-2\"/>", "<g data-hot=\"2\"/>", "<g data-step=\"0\"/>",
		"<image/>", "<script>", "<rect fill=\"red\"/>", "<rect style=\"x\"/>", "<rect onclick=\"x\"/>", "<g class=\"nope\"/>", "<g class=\"W\"/>", "<rect x='1'/>",
		"<rect x=\"1\" x=\"2\"/>", "<!-- c -->", "<svg viewBox=\"0 0 1 1\">", "</svg>", "<", ">", "W", "<gW/>", "<rect x=\"1W\"/>", "<rectWx=\"1\"/>", "\n", "  ", "<Circle/>"}
	// A note is put in one of these this often, so calls meet one.
	fuzzAround = []string{":::{schedule:course code=CS451} Name", ":::{schedule:course code=CS480}", ":::{question} Q", "::::{question} Q"}
	// Whitespace the two languages could treat apart: W in a piece becomes one.
	fuzzSpaces = []string{"\u00a0", "\u0085", "\ufeff", "\u2028", "\u3000", "\u2003", "\v", "\f", "\u200b", " ", "\t"}
)

// fuzzSpace makes each W in s one of the odd spaces.
func fuzzSpace(r *rand.Rand, s string) string {
	var b strings.Builder
	for _, c := range s {
		if c == 'W' {
			b.WriteString(fuzzSpaces[r.IntN(len(fuzzSpaces))])
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func fuzzNote(r *rand.Rand) string {
	pick := func(a []string) string { return a[r.IntN(len(a))] }
	var lines []string
	for range 1 + r.IntN(8) {
		if r.Float64() < 0.45 {
			lines = append(lines, pick(fuzzStarts)+pick(fuzzBlocks))
			continue
		}
		words := make([]string, 1+r.IntN(4))
		for i := range words {
			words[i] = pick(fuzzInline)
		}
		lines = append(lines, pick(fuzzStarts)+strings.Join(words, " "))
	}
	if r.Float64() < 0.3 {
		lines = append(append([]string{pick(fuzzAround)}, lines...), "::::")
	}
	src := strings.Join(lines, "\n") + pick([]string{"\n", "", "\n\n", "W\n"})
	if r.Float64() < 0.1 {
		src = "---W\ntitle: x\n---\n" + src
	}
	return fuzzSpace(r, src)
}

// fuzzDiagram is a note with a diagram, half the time in steps.
func fuzzDiagram(r *rand.Rand) string {
	var b strings.Builder
	for range r.IntN(5) {
		b.WriteString(fuzzSVG[r.IntN(len(fuzzSVG))])
	}
	body := b.String()
	if r.Float64() < 0.9 {
		body = "<svg viewBox=\"0 0 9 9\">\n" + body + "</svg>"
	}
	src := "```{diagram} D\n" + body + "\n```\n"
	if r.Float64() < 0.5 {
		src = ":::{steps}\n" + src + strings.Repeat(":::{step} S\n:::\n", r.IntN(4)) + ":::\n"
	}
	return fuzzSpace(r, src)
}

func TestFuzzCorpus(t *testing.T) {
	if *update {
		r := rand.New(rand.NewPCG(fuzzSeed, 0))
		var b bytes.Buffer
		b.WriteString("[\n")
		for i := range fuzzNotes {
			src := fuzzNote(r)
			if i%4 == 3 {
				src = fuzzDiagram(r)
			}
			d := parsed(src)
			c := testCase{Name: fmt.Sprintf("fuzz %d", i), Src: src, Nodes: d.Nodes, Problems: d.Problems}
			var line bytes.Buffer
			enc := json.NewEncoder(&line)
			enc.SetEscapeHTML(false)
			if err := enc.Encode(c); err != nil {
				t.Fatal(err)
			}
			if i > 0 {
				b.WriteString(",\n")
			}
			b.Write(bytes.TrimSuffix(line.Bytes(), []byte("\n")))
		}
		b.WriteString("\n]\n")
		if err := os.WriteFile(fuzzFile, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(fuzzFile)
	if err != nil {
		t.Fatal(err)
	}
	var cases []testCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != fuzzNotes {
		t.Fatalf("%d notes, want %d: run with -update", len(cases), fuzzNotes)
	}
	for _, c := range cases {
		d := parsed(c.Src)
		if !reflect.DeepEqual(d.Nodes, c.Nodes) || !reflect.DeepEqual(d.Problems, c.Problems) {
			t.Errorf("%s: %q\n got %+v %+v\nwant %+v %+v", c.Name, c.Src, d.Nodes, d.Problems, c.Nodes, c.Problems)
		}
	}
}
