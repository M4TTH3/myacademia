// Package syntax reads the note syntax: CommonMark with GitHub's tables,
// strikethrough and task lists, and plugin calls for everything else.
//
//	{name}`body`                    inline, the body taken literally
//	{name:command key=value}`body`  the same with a command and attributes
//	```{name ...} argument          a block with a literal body
//	:::{name ...} argument          a block around markdown, closed by :::
//
// Parse reads a note with goldmark, a CommonMark parser, and parsers added
// for the calls and for the Obsidian syntax notes no longer use. It checks
// each call against its plugin and reports what is wrong, and says what to
// write instead of Obsidian syntax. The web app reads notes with markdown-it
// and the same rules, and testdata/cases.json holds cases both pass.
package syntax

import (
	"bytes"
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Form is how a plugin is called.
type Form string

const (
	Inline    Form = "inline"    // {name}`body`
	Fence     Form = "fence"     // ```{name}, a literal body
	Container Form = "container" // :::{name}, a markdown body
)

// maxDepth is how deep containers nest.
const maxDepth = 20

// Attr is one key=value in a call's braces.
type Attr struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Node is one plugin call.
type Node struct {
	Form    Form   `json:"form"`
	Name    string `json:"name"`
	Command string `json:"command,omitempty"`
	Attrs   []Attr `json:"attrs,omitempty"`
	Arg     string `json:"arg,omitempty"`  // a block's text after the braces
	Body    string `json:"body,omitempty"` // inline and fence bodies
	Line    int    `json:"line"`           // from 1
	Err     string `json:"err,omitempty"`  // why the call is refused
	End     int    `json:"-"`              // the line closing a block, 0 if none does
}

// Attr returns the value of key, "" if it is not set.
func (n Node) Attr(key string) string {
	for _, a := range n.Attrs {
		if a.Key == key {
			return a.Value
		}
	}
	return ""
}

// Problem is something wrong in a note.
type Problem struct {
	Line int    `json:"line"`    // from 1
	Text string `json:"text"`    // the source it is about
	Msg  string `json:"message"` // what is wrong and what to write
}

// Doc is what Parse found in a note.
type Doc struct {
	Nodes    []Node
	Problems []Problem
	Tasks    []Task
	Title    string // the first level 1 heading, as written
	Headings []Heading
	// Shown is the note as a reader sees it, line for line: a link is its
	// text, other calls are their bodies, embeds and block marks are gone.
	Shown string
}

// Task is a task list item, from its first line to its last that is not
// blank, both from 1.
type Task struct{ Line, End int }

var (
	never = regexp.MustCompile(`^[^\x00-\x{10FFFF}]`)
	// urlRE is goldmark's, with a host that needs no dot, as in the web app.
	urlRE = regexp.MustCompile(`^(?:http|https|ftp)://[-a-zA-Z0-9@:%._\+~#=]{1,256}(?:\.[a-z]+)?(?::\d+)?(?:[/#?][-a-zA-Z0-9@:%_\+.~#$!?&/=\(\);,'">\^{}\[\]` + "`" + `]*)?`)
)

// md is goldmark with the note syntax. Raw HTML is text, as in the web app,
// and bare links are found by their scheme only.
var md = parser.NewParser(
	parser.WithBlockParsers(
		util.Prioritized(indentSpy{}, 0),
		util.Prioritized(frontMatterParser{}, 10),
		util.Prioritized(parser.NewSetextHeadingParser(), 100),
		util.Prioritized(parser.NewThematicBreakParser(), 200),
		util.Prioritized(listParser{parser.NewListParser()}, 300),
		util.Prioritized(listParser{parser.NewListItemParser()}, 400),
		util.Prioritized(parser.NewCodeBlockParser(), 500),
		util.Prioritized(parser.NewATXHeadingParser(), 600),
		util.Prioritized(containerParser{}, 650),
		util.Prioritized(strayParser{}, 660),
		util.Prioritized(mathBlockParser{}, 670),
		util.Prioritized(fenceParser{parser.NewFencedCodeBlockParser()}, 700),
		util.Prioritized(quoteParser{parser.NewBlockquoteParser()}, 800),
		util.Prioritized(parser.NewParagraphParser(), 1000),
	),
	parser.WithInlineParsers(
		util.Prioritized(mathParser{}, 50),
		util.Prioritized(callParser{}, 90),
		util.Prioritized(parser.NewCodeSpanParser(), 100),
		util.Prioritized(wikiParser{}, 150),
		util.Prioritized(parser.NewLinkParser(), 200),
		util.Prioritized(parser.NewAutoLinkParser(), 300),
		util.Prioritized(parser.NewEmphasisParser(), 500),
		util.Prioritized(extension.NewStrikethroughParser(), 500),
		util.Prioritized(extension.NewLinkifyParser(
			extension.WithLinkifyURLRegexp(urlRE),
			extension.WithLinkifyWWWRegexp(never),
			extension.WithLinkifyEmailRegexp(never),
		), 999),
	),
	// Reference links are not read: links are [text](url).
	parser.WithParagraphTransformers(util.Prioritized(tableTransformer{extension.NewTableParagraphTransformer()}, 200)),
	parser.WithASTTransformers(util.Prioritized(extension.NewTableASTTransformer(), 0)),
)

// tree is a parsed note.
type tree struct {
	src    []byte
	root   ast.Node
	starts []int // where each line starts
}

// read parses a note, its line endings and NULs made what markdown-it makes them.
func read(src string) *tree {
	s := normalize(src)
	t := &tree{src: []byte(s), starts: []int{0}}
	last := -1
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			t.starts = append(t.starts, i+1)
		}
	}
	for n := len(t.starts) - 1; n >= 0; n-- {
		if strings.HasSuffix(strings.TrimRight(t.line(n), " \t"), "$$") {
			last = t.starts[n]
			break
		}
	}
	pc := parser.NewContext()
	pc.Set(lastDollarKey, last)
	t.root = md.Parse(text.NewReader(t.src), parser.WithContext(pc))
	return t
}

// space reports whether r is whitespace to JavaScript's trim and \s, as
// the web app's parser sees it: Unicode spaces and U+FEFF, but not U+0085.
func space(r rune) bool { return r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r)) }

// Trim cuts whitespace from both ends of s as the web app's parser does.
func Trim(s string) string { return trim(s) }

// trim and fields cut at whitespace as JavaScript's trim and split(/\s+/) do.
func trim(s string) string      { return strings.TrimFunc(s, space) }
func fields(s string) []string  { return strings.FieldsFunc(s, space) }
func trimRight(b []byte) []byte { return bytes.TrimRightFunc(b, space) }

// normalize makes line endings \n and NULs U+FFFD, and drops a last line
// of spaces with no newline, as markdown-it does.
func normalize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	if i := strings.LastIndexByte(s, '\n'); strings.Trim(s[i+1:], " \t") == "" {
		s = s[:i+1]
	}
	return s
}

// line is line n, from 0, without its newline.
func (t *tree) line(n int) string {
	end := len(t.src)
	if n+1 < len(t.starts) {
		end = t.starts[n+1] - 1
	}
	return string(t.src[t.starts[n]:end])
}

// lineOf is the line, from 0, of the byte at off.
func (t *tree) lineOf(off int) int {
	return sort.SearchInts(t.starts, off+1) - 1
}

// lineText is line n without its blockquote markers and leading spaces,
// as block problems quote it.
func (t *tree) lineText(n int) string {
	_, s := unquote(t.line(n))
	return strings.TrimLeft(s, " \t")
}

// Parse reads a note. Its problems are in line order.
func Parse(src string) Doc {
	w := walker{t: read(src), course: -1}
	w.walk(w.t.root, false, false)
	w.context()
	w.text()
	slices.SortStableFunc(w.d.Problems, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
	return w.d
}

var (
	calloutRE = regexp.MustCompile(`^\[!([^\] \t]+)\]([+-]?)[ \t]*([^\n]*)$`)
	listItem  = regexp.MustCompile(`^(?:[-*+]|\d{1,9}[.)])(?:[ \t]|$)`)
)

// walker collects a tree's calls and problems.
type walker struct {
	t      *tree
	d      Doc
	at     []site // where each node is
	course int    // the node of the course being walked, -1 outside one
	task   int    // the first line of the task whose text is walked
	within bool   // inside a task's list item
	cuts   []cut
	heads  [][2]int // where each heading's text is

	questions int // how many so far
}

// site is where a node is, for the checks made after the walk.
type site struct {
	off    int
	text   string // the source problems quote
	course int    // the node of the course it is in, -1 if none
	top    bool   // a block at the top level of the note
	in     string // the plugin whose block it is directly in, "note" at the top level
	of     int    // the node of that block, -1 if none
	task   bool   // an inline call on a task's first line, not in an image
	below  bool   // an inline call further down in a task's list item, not in an image
}

// inNote is where a block at the top level of a note is.
const inNote = "note"

// inOf is the plugin whose block n is directly in, inNote at the top level,
// "" elsewhere, and that block's node, -1 if there is none.
func inOf(n ast.Node) (string, int) {
	switch p := n.Parent().(type) {
	case *ast.Document:
		return inNote, -1
	case *containerNode:
		return p.call.Name, p.node
	}
	return "", -1
}

func (w *walker) problem(off int, text, msg string) {
	w.d.Problems = append(w.d.Problems, Problem{Line: w.t.lineOf(off) + 1, Text: clip(text), Msg: msg})
}

// add records a node and where it is, and reports its error.
func (w *walker) add(n Node, s site) {
	s.course = w.course
	w.d.Nodes = append(w.d.Nodes, n)
	w.at = append(w.at, s)
	if n.Err != "" {
		w.problem(s.off, s.text, n.Err)
	}
}

// walk visits n and what is in it. task is whether n is in the text of a
// task, where dates are looked for, and image whether it is in an image's
// alt text, where they are not.
func (w *walker) walk(n ast.Node, task, image bool) {
	switch n := n.(type) {
	case *containerNode:
		n.call.Line = w.t.lineOf(n.Pos()) + 1
		if n.closed {
			n.call.End = w.t.lineOf(n.end) + 1
		}
		w.cutOpening(n.Pos(), n.call)
		if n.closed {
			w.cutLine(n.end, "")
		}
		in, of := inOf(n)
		top := in == inNote
		if title, ok := n.FirstChild().(*titleNode); ok && top && isQuestion(n.call) {
			w.questions++
			w.heading(title.Lines(), Heading{Level: 2, Question: w.questions})
		}
		n.node = len(w.d.Nodes)
		w.add(n.call, site{off: n.Pos(), text: n.text, top: top, in: in, of: of})
		if !n.closed {
			w.problem(n.Pos(), n.text, "{"+callName(n.call)+"} is not closed. End it with a line of "+strings.Repeat(":", n.colons))
		}
		if top && isCourse(n.call) {
			w.course = len(w.d.Nodes) - 1
			w.children(n, task, image)
			w.course = -1
			return
		}
	case *strayNode:
		w.problem(n.Pos(), n.text, n.msg)
	case *mathBlockNode:
		w.problem(n.Pos(), n.text, msgMathBlock)
	case *ast.FencedCodeBlock:
		w.fence(n)
		return
	case *ast.CodeSpan, *ast.CodeBlock, *ast.AutoLink:
		return
	case *ast.Blockquote:
		if p, ok := n.FirstChild().(*ast.Paragraph); ok && p.Lines().Len() > 0 {
			first := p.Lines().At(0)
			if m := calloutRE.FindStringSubmatch(trim(string(first.Value(w.t.src)))); m != nil {
				w.problem(first.Start, w.t.lineText(w.t.lineOf(first.Start)), calloutMsg(m))
			}
		}
	case *ast.ListItem:
		outer := w.within
		w.within = outer || (n.FirstChild() != nil && isTask(n.FirstChild(), w.t.src))
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			t := c == n.FirstChild() && isTask(c, w.t.src)
			if t {
				w.task = w.t.lineOf(c.Lines().At(0).Start) + 1
				w.d.Tasks = append(w.d.Tasks, Task{Line: w.t.lineOf(n.Pos()) + 1, End: w.lastLine(n)})
			}
			w.walk(c, t, image)
		}
		w.within = outer
		return
	case *ast.Heading:
		if n.Level == 1 && w.d.Title == "" && n.Lines().Len() > 0 {
			w.d.Title = trim(string(n.Lines().Value(w.t.src)))
		}
		if l := n.Lines(); l.Len() > 0 {
			w.heading(l, Heading{Level: n.Level})
		}
	case *callNode:
		n.call.Line = w.t.lineOf(n.start) + 1
		w.cuts = append(w.cuts, cut{n.start, n.end, shownCall(n.call)})
		first := task && n.call.Line == w.task
		w.add(n.call, site{off: n.start, text: n.text, task: first && !image, below: w.within && !first && !image})
	case *oldNode:
		w.problem(n.start, n.text, n.message())
	case *ast.Image:
		image = true
	}
	w.children(n, task, image)
}

// children walks n's children. In a task, each run of text, which goldmark
// may split, is searched for dates.
func (w *walker) children(n ast.Node, task, image bool) {
	var run strings.Builder
	start, end := -1, -1
	flush := func() {
		if start >= 0 {
			for _, o := range dates(run.String(), start) {
				w.problem(o.start, o.text, o.message())
			}
		}
		run.Reset()
		start, end = -1, -1
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok && task && !image {
			if t.Segment.Start != end {
				flush()
				start = t.Segment.Start
			}
			run.Write(t.Segment.Value(w.t.src))
			end = t.Segment.Stop
			if t.SoftLineBreak() || t.HardLineBreak() {
				flush()
			}
			continue
		}
		flush()
		w.walk(c, task, image)
	}
	flush()
}

// fence reads a fenced code block: a ```{name} call, an Obsidian Tasks
// query, or code.
func (w *walker) fence(n *ast.FencedCodeBlock) {
	info := ""
	if n.Info != nil {
		info = trim(string(n.Info.Segment.Value(w.t.src)))
	}
	text := w.t.lineText(w.t.lineOf(n.Pos()))
	switch {
	case strings.HasPrefix(info, "{"):
		nd := Node{Form: Fence, Line: w.t.lineOf(n.Pos()) + 1, Body: strings.TrimSuffix(string(n.Lines().Value(w.t.src)), "\n")}
		nd.Arg = headerOf(&nd, info)
		check(&nd)
		w.cutOpening(n.Pos(), nd)
		if end, ok := fenceEnd(n); ok {
			nd.End = w.t.lineOf(end) + 1
			w.cutLine(end, "")
		} else if nd.Err == "" {
			nd.Err = "the ```{" + callName(nd) + "} block is not closed"
		}
		if l := n.Lines(); nd.Name == "diagram" && nd.Err == "" && l.Len() > 0 {
			d, _ := readDiagram(nd.Body)
			w.cuts = append(w.cuts, cut{l.At(0).Start, l.At(l.Len() - 1).Stop, d.words + "\n"})
		}
		in, of := inOf(n)
		w.add(nd, site{off: n.Pos(), text: text, in: in, of: of})
	case firstWord(info) == "tasks":
		w.problem(n.Pos(), text, msgTasks)
	}
}

// isTask reports whether n, the first block in a list item, is a task:
// it starts with one character in brackets.
func isTask(n ast.Node, src []byte) bool {
	if n.Kind() != ast.KindParagraph && n.Kind() != ast.KindTextBlock {
		return false
	}
	s := string(n.Lines().Value(src))
	if len(s) < 3 || s[0] != '[' {
		return false
	}
	r, size := rune(s[1]), 1
	if r >= 0x80 {
		for _, rr := range s[1:] {
			r = rr
			break
		}
		size = len(string(r))
	}
	i := 1 + size
	if r == ']' || r > 0xFFFF || i >= len(s) || s[i] != ']' {
		return false
	}
	i++
	return i == len(s) || s[i] == ' ' || s[i] == '\t'
}

// headerOf reads "{name:command key=value} argument" into nd and returns
// the argument.
func headerOf(nd *Node, s string) string {
	end := strings.IndexByte(s, '}')
	if end < 0 {
		nd.Err = "bad plugin call " + clip(s) + ": the braces are not closed"
		return ""
	}
	nd.Name, nd.Command, nd.Attrs, nd.Err = parseHeader(s[1:end])
	return trim(s[end+1:])
}

// callName is "name" or "name:command".
func callName(nd Node) string {
	if nd.Command != "" {
		return nd.Name + ":" + nd.Command
	}
	return nd.Name
}

// splitLines splits at \n, \r\n and a lone \r, as markdown does.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(normalize(s), "\n"), "\n")
}

// unquote drops a line's blockquote markers and returns how many it had.
func unquote(l string) (int, string) {
	depth, i := 0, 0
	for {
		j := i
		for j < len(l) && (l[j] == ' ' || l[j] == '\t') {
			j++
		}
		if j >= len(l) || l[j] != '>' {
			break
		}
		j++
		if j < len(l) && (l[j] == ' ' || l[j] == '\t') {
			j++
		}
		i = j
		depth++
	}
	return depth, l[i:]
}

func firstWord(s string) string {
	if f := fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

var lineBreaks = regexp.MustCompile(`\n[ \t]*`)

// clip shortens source quoted in a problem, a line break and the
// indentation after it read as one space.
func clip(s string) string {
	s = lineBreaks.ReplaceAllString(strings.Trim(s, " \t\n"), " ")
	if r := []rune(s); len(r) > 80 {
		return string(r[:79]) + "…"
	}
	return s
}
