package syntax

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// The inline nodes the note syntax adds to goldmark's.
var (
	kindCall = ast.NewNodeKind("Call")
	kindOld  = ast.NewNodeKind("Old")
)

// callNode is an inline call.
type callNode struct {
	ast.BaseInline
	call       Node
	text       string // as it reads in its paragraph, for problems
	start, end int    // in the source
}

func (n *callNode) Kind() ast.NodeKind         { return kindCall }
func (n *callNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

// oldNode is Obsidian syntax inside a paragraph.
type oldNode struct {
	ast.BaseInline
	old
}

func (n *oldNode) Kind() ast.NodeKind         { return kindOld }
func (n *oldNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

// oldKind is a piece of Obsidian syntax.
type oldKind int

const (
	oldLink        oldKind = iota + 1 // [[target#fragment|alias]]
	oldEmbed                          // ![[target#fragment|alias]]
	oldMath                           // $x$
	oldMathDisplay                    // $$x$$ inside a line
	oldDate                           // 📅 2026-10-26 and the like, on a task line
)

// old is Obsidian syntax found inline.
type old struct {
	kind  oldKind
	start int    // in the source
	inner string // inside the brackets, the TeX, or a date or time
	field string // due, done, start or time, for a date
	text  string // as it reads in its paragraph, for problems
}

// Call is an inline plugin call and the bytes it takes in the text it was
// found in.
type Call struct {
	Node
	Start, End int
}

// Calls returns the inline plugin calls in s, one line read as the text of
// a paragraph, checked against their plugins.
func Calls(s string) []Call {
	const lead = "x "
	t := read(lead + s)
	var out []Call
	_ = ast.Walk(t.root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if c, ok := n.(*callNode); ok && entering {
			out = append(out, Call{Node: c.call, Start: c.start - len(lead), End: c.end - len(lead)})
		}
		return ast.WalkContinue, nil
	})
	return out
}

// inCell reports whether an inline parser is reading a table cell, where
// GitHub reads \| as a pipe before anything else.
func inCell(parent ast.Node) bool { return parent.Kind() == extast.KindTableCell }

func unpipe(s string, cell bool) string {
	if cell {
		return strings.ReplaceAll(s, `\|`, "|")
	}
	return s
}

// run is the length of the run of b[i] starting at i.
func run(b []byte, i int) int {
	n := 1
	for i+n < len(b) && b[i+n] == b[i] {
		n++
	}
	return n
}

// codeTail reads on from just after a run of n backticks to the run of
// exactly n that closes it, perhaps lines later, and returns what is
// between them as the paragraph has it.
func codeTail(block text.Reader, n int) (string, bool) {
	var b strings.Builder
	for {
		line, _ := block.PeekLine()
		if line == nil {
			return "", false
		}
		for i := 0; i < len(line); {
			if line[i] != '`' {
				i++
				continue
			}
			m := run(line, i)
			if m == n {
				b.Write(line[:i])
				block.Advance(i + n)
				return b.String(), true
			}
			i += m
		}
		b.Write(line)
		block.AdvanceLine()
	}
}

// codeText is a code span's content, as CommonMark reads it.
func codeText(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "" {
		s = s[1 : len(s)-1]
	}
	return s
}

// callParser reads {header}`body`.
type callParser struct{}

func (callParser) Trigger() []byte { return []byte{'{'} }

func (callParser) Parse(parent ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, seg := block.PeekLine()
	j := 1
	for j < len(line) && !strings.ContainsRune("{}`\n", rune(line[j])) {
		j++
	}
	if j+1 >= len(line) || line[j] != '}' || line[j+1] != '`' {
		return nil
	}
	n := run(line, j+1)
	header := string(line[1:j])
	block.Advance(j + 1 + n)
	body, ok := codeTail(block, n)
	if !ok {
		return nil
	}
	_, end := block.Position()
	cell := inCell(parent)
	ticks := strings.Repeat("`", n)
	c := &callNode{start: seg.Start, end: end.Start}
	c.text = unpipe("{"+header+"}"+ticks+body+ticks, cell)
	c.call = Node{Form: Inline, Body: codeText(unpipe(body, cell))}
	c.call.Name, c.call.Command, c.call.Attrs, c.call.Err = parseHeader(header)
	check(&c.call)
	return c
}

var word = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// parseHeader reads the inside of a call's braces.
func parseHeader(h string) (name, command string, attrs []Attr, err string) {
	bad := func(why string) (string, string, []Attr, string) {
		return "", "", nil, "bad plugin call {" + h + "}: " + why
	}
	f := fields(h)
	if len(f) == 0 {
		return bad("it names no plugin")
	}
	name, command, colon := strings.Cut(f[0], ":")
	if !word.MatchString(name) || (colon && !word.MatchString(command)) {
		return bad("names are lower-case letters, digits and -, as in {name} or {name:command}")
	}
	for _, kv := range f[1:] {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !word.MatchString(k) || v == "" || strings.ContainsAny(v, "\"'=") {
			return bad("attributes are key=value, as in width=400")
		}
		for _, a := range attrs {
			if a.Key == k {
				return bad(k + " is set twice")
			}
		}
		attrs = append(attrs, Attr{k, v})
	}
	return name, command, attrs, ""
}

// wikiParser reads [[...]] and ![[...]] as Obsidian does.
type wikiParser struct{}

func (wikiParser) Trigger() []byte { return []byte{'[', '!'} }

func (wikiParser) Parse(parent ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, seg := block.PeekLine()
	i, kind := 0, oldLink
	if line[0] == '!' {
		i, kind = 1, oldEmbed
	}
	if !bytes.HasPrefix(line[i:], []byte("[[")) {
		return nil
	}
	// The inside has no brackets, so the scan stops at the first one.
	end := bytes.IndexAny(line[i+2:], "[]\n")
	if end < 0 || !bytes.HasPrefix(line[i+2+end:], []byte("]]")) {
		return nil
	}
	end += i + 2
	raw := string(line[i+2 : end])
	inner := unpipe(raw, inCell(parent))
	if trim(inner) == "" || strings.ContainsAny(inner, "[]\n") {
		return nil
	}
	target, fragment, _ := splitWiki(inner)
	if target == "" && fragment == "" {
		return nil
	}
	if target == "" && kind == oldEmbed {
		// No embed, but a link after a !, which this parser must read
		// before goldmark's takes ![ for an image.
		ast.MergeOrAppendTextSegment(parent, text.NewSegment(seg.Start, seg.Start+1))
		line, seg, kind = line[1:], text.NewSegment(seg.Start+1, seg.Stop), oldLink
		end--
		block.Advance(1)
	}
	block.Advance(end + 2)
	return &oldNode{old: old{kind: kind, start: seg.Start, inner: inner, text: unpipe(string(line[:end+2]), inCell(parent))}}
}

// splitWiki splits the inside of [[...]]: "target#fragment|alias".
func splitWiki(inner string) (target, fragment, alias string) {
	target, alias, _ = strings.Cut(inner, "|")
	alias = trim(alias)
	target = strings.TrimSuffix(target, `\`) // [[a\|b]] outside a table
	target, fragment, _ = strings.Cut(target, "#")
	return trim(target), trim(fragment), alias
}

// noMathKey holds, for the paragraph being read, where a $ was found that
// no $ after it closes. A later $ cannot be closed either.
var noMathKey = parser.NewContextKey()

type noMath struct {
	parent      ast.Node
	single, dbl int // from where no closing $ or $$ follows, -1 if unknown
}

// mathParser reads $x$ and $$x$$ by Pandoc's rule, as Obsidian does: no
// space after the opening $, none before the closing $ and no digit after
// it, so "$5 and $10" is not math.
type mathParser struct{}

func (mathParser) Trigger() []byte { return []byte{'$'} }

func (mathParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, seg := block.PeekLine()
	nm, _ := pc.Get(noMathKey).(*noMath)
	if nm == nil || nm.parent != parent {
		nm = &noMath{parent: parent, single: -1, dbl: -1}
		pc.Set(noMathKey, nm)
	}
	cell := inCell(parent)
	if len(line) > 1 && line[1] == '$' {
		if nm.dbl >= 0 && seg.Start >= nm.dbl {
			return nil
		}
		block.Advance(2)
		inner, ok := scanTo(block, func(prev, c, next byte) bool { return c == '$' && next == '$' }, false)
		if !ok {
			nm.dbl = seg.Start
			return nil
		}
		block.Advance(2)
		inner = unpipe(inner, cell)
		if trim(inner) == "" {
			return nil
		}
		return &oldNode{old: old{kind: oldMathDisplay, start: seg.Start, inner: trim(inner), text: "$$" + inner + "$$"}}
	}
	if len(line) < 2 || isSpace(line[1]) || (nm.single >= 0 && seg.Start >= nm.single) {
		return nil
	}
	block.Advance(1)
	inner, ok := scanTo(block, func(prev, c, next byte) bool {
		return c == '$' && !isSpace(prev) && !(next >= '0' && next <= '9')
	}, true)
	if !ok {
		nm.single = seg.Start
		return nil
	}
	block.Advance(1)
	inner = unpipe(inner, cell)
	return &oldNode{old: old{kind: oldMath, start: seg.Start, inner: inner, text: "$" + inner + "$"}}
}

// scanTo reads on, across lines, to the first byte closing reports true
// for, given the bytes before and after it, and leaves the reader on it.
// The byte before the first is the opening $. With escapes, a backslash
// makes the byte after it plain.
func scanTo(block text.Reader, closing func(prev, c, next byte) bool, escapes bool) (string, bool) {
	var b strings.Builder
	prev, esc := byte('$'), false
	for {
		line, _ := block.PeekLine()
		if line == nil {
			return "", false
		}
		for i, c := range line {
			switch {
			case esc:
				esc = false
			case escapes && c == '\\':
				esc = true
			default:
				next := byte(0) // the end of the paragraph
				if i+1 < len(line) {
					next = line[i+1]
				}
				if closing(prev, c, next) {
					b.Write(line[:i])
					block.Advance(i)
					return b.String(), true
				}
			}
			prev = c
		}
		b.Write(line)
		block.AdvanceLine()
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// dateRE finds Obsidian Tasks dates, and times after ⏰.
var dateRE = regexp.MustCompile(`(📅|✅|🛫|⏰)\x{FE0F}?[ \t]*(?:(\d{4}-\d{2}-\d{2})|(\d{1,2}):(\d{2})(?:[ \t]?([aApP][mM]))?\b)`)

// dateMarks are the Obsidian Tasks dates the plugins replace.
var dateMarks = map[string]string{"📅": "due", "✅": "done", "🛫": "start", "⏰": "time"}

// dates finds the Obsidian task dates in s, text from the source at start.
func dates(s string, start int) []old {
	var out []old
	for _, m := range dateRE.FindAllStringSubmatchIndex(s, -1) {
		sub := func(k int) string {
			if m[2*k] < 0 {
				return ""
			}
			return s[m[2*k]:m[2*k+1]]
		}
		field, value := dateMarks[sub(1)], sub(2)
		if field == "time" {
			if value != "" {
				continue
			}
			t, ok := Clock(sub(3), sub(4), sub(5))
			if !ok {
				continue
			}
			value = t
		} else if value == "" {
			continue
		}
		out = append(out, old{kind: oldDate, start: start + m[0], inner: value, field: field, text: s[m[0]:m[1]]})
	}
	return out
}

// Clock turns "19", "00" and an optional am or pm into "19:00".
func Clock(h, m, ampm string) (string, bool) {
	var hour, min int
	if _, err := fmt.Sscan(h, &hour); err != nil {
		return "", false
	}
	if _, err := fmt.Sscan(m, &min); err != nil || min > 59 {
		return "", false
	}
	switch {
	case ampm != "":
		if hour < 1 || hour > 12 {
			return "", false
		}
		hour %= 12
		if strings.EqualFold(ampm, "pm") {
			hour += 12
		}
	case hour > 23:
		return "", false
	}
	return fmt.Sprintf("%02d:%02d", hour, min), true
}

// message says what to write instead of the Obsidian syntax.
func (o old) message() string {
	switch o.kind {
	case oldLink:
		return "Obsidian link. Write " + linkCall(o.inner)
	case oldEmbed:
		return "Obsidian embed. Write " + embedCall(o.inner)
	case oldMath, oldMathDisplay:
		return msgMath
	default:
		return "Obsidian task date. Write " + Write(o.field, o.inner)
	}
}

const (
	msgMath       = "Obsidian math. Write {math}`x^2` inline, {math:display}`x^2` for a display, or a ```{math} block"
	msgMathBlock  = "Obsidian display math. Write a ```{math} block"
	msgTasks      = "Obsidian Tasks query. Write a ```{schedule:list} block"
	msgStrayClose = "this ::: closes nothing"
	msgTooDeep    = "containers nest at most 20 deep"
)

func calloutMsg(m []string) string {
	return "Obsidian callout. Write " + calloutOpen(m, 3) + " and end it with :::"
}
