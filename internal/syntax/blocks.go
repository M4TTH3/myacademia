package syntax

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// The block nodes the note syntax adds to goldmark's.
var (
	kindContainer   = ast.NewNodeKind("Container")
	kindTitle       = ast.NewNodeKind("Title")
	kindStray       = ast.NewNodeKind("Stray")
	kindMathBlock   = ast.NewNodeKind("MathBlock")
	kindFrontMatter = ast.NewNodeKind("FrontMatter")
)

var (
	colonOpen  = regexp.MustCompile(`^(:{3,})\{`)
	colonClose = regexp.MustCompile(`^:{3,}[ \t]*$`)
	markers    = regexp.MustCompile(`^[ \t]*(?:>[ \t]?[ \t]*)*`)
)

// containerNode is a :::{name} block around markdown.
type containerNode struct {
	ast.BaseBlock
	call   Node
	text   string // the opening line, for problems
	colons int
	closed bool
	end    int // where the closing line starts
	node   int // its place in Doc.Nodes, once walked
}

func (n *containerNode) Kind() ast.NodeKind         { return kindContainer }
func (n *containerNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

// titleNode is the text after a container's braces, read as inline markdown.
type titleNode struct{ ast.BaseBlock }

func (n *titleNode) Kind() ast.NodeKind         { return kindTitle }
func (n *titleNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

// strayNode is a line of colons that closes nothing, or a container that
// would nest too deep.
type strayNode struct {
	ast.BaseBlock
	text, msg string
}

func (n *strayNode) Kind() ast.NodeKind         { return kindStray }
func (n *strayNode) IsRaw() bool                { return true }
func (n *strayNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

// mathBlockNode is Obsidian display math: $$ on a line of its own.
type mathBlockNode struct {
	ast.BaseBlock
	text   string // the opening line
	closed bool
}

func (n *mathBlockNode) Kind() ast.NodeKind         { return kindMathBlock }
func (n *mathBlockNode) IsRaw() bool                { return true }
func (n *mathBlockNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

// frontMatterNode is the YAML front matter at the top of a note.
type frontMatterNode struct{ ast.BaseBlock }

func (n *frontMatterNode) Kind() ast.NodeKind         { return kindFrontMatter }
func (n *frontMatterNode) IsRaw() bool                { return true }
func (n *frontMatterNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

// lineEnd drops a line's newline.
func lineEnd(b []byte) []byte { return bytes.TrimRight(b, "\n") }

// blockBase holds what every block parser here shares: none of them is
// lazy about indentation, and each may end a paragraph.
type blockBase struct{}

func (blockBase) Close(ast.Node, text.Reader, parser.Context) {}
func (blockBase) CanInterruptParagraph() bool                 { return true }
func (blockBase) CanAcceptIndentedLine() bool                 { return false }

// frontMatterParser reads a "---" block on the first line of the note.
type frontMatterParser struct{ blockBase }

func (frontMatterParser) Trigger() []byte { return []byte{'-'} }

func (frontMatterParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := reader.PeekLine()
	if seg.Start != 0 || pc.BlockOffset() != 0 || parent.Kind() != ast.KindDocument || string(trimRight(line)) != "---" {
		return nil, parser.NoChildren
	}
	rest := reader.Source()[seg.Stop:]
	for len(rest) > 0 {
		l, next, _ := bytes.Cut(rest, []byte("\n"))
		if t := string(trimRight(l)); t == "---" || t == "..." {
			reader.AdvanceToEOL()
			return &frontMatterNode{}, parser.NoChildren
		}
		rest = next
	}
	return nil, parser.NoChildren
}

func (frontMatterParser) Continue(_ ast.Node, reader text.Reader, _ parser.Context) parser.State {
	line, _ := reader.PeekLine()
	t := string(trimRight(line))
	reader.AdvanceToEOL()
	if t == "---" || t == "..." {
		return parser.Close
	}
	return parser.Continue | parser.NoChildren
}

// containerParser reads :::{name} containers. One ends at a line of at
// least as many colons, unless a container or fence opened inside it is
// still open, which the line is then for.
type containerParser struct{ blockBase }

func (containerParser) Trigger() []byte { return []byte{':'} }

func (containerParser) Open(_ ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := reader.PeekLine()
	pos := pc.BlockOffset()
	if pos < 0 {
		return nil, parser.NoChildren
	}
	t := lineEnd(line[pos:])
	m := colonOpen.FindSubmatch(t)
	if m == nil {
		return nil, parser.NoChildren
	}
	// Each open container is asked about every line, so deep nesting costs
	// lines times depth.
	depth := 0
	for _, b := range pc.OpenedBlocks() {
		if b.Node.Kind() == kindContainer {
			depth++
		}
	}
	if depth >= maxDepth {
		reader.AdvanceToEOL()
		return &strayNode{text: string(t), msg: msgTooDeep}, parser.NoChildren
	}
	n := &containerNode{colons: len(m[1]), text: string(t)}
	n.call.Form = Container
	rest := string(t[n.colons:])
	n.call.Arg = headerOf(&n.call, rest)
	check(&n.call)
	if n.call.Arg != "" {
		after := rest[strings.IndexByte(rest, '}')+1:]
		i := pos + n.colons + len(rest) - len(strings.TrimLeftFunc(after, space))
		start := seg.Start - seg.Padding + i
		title := &titleNode{}
		title.Lines().Append(text.NewSegment(start, start+len(n.call.Arg)))
		n.AppendChild(n, title)
	}
	reader.AdvanceToEOL()
	return n, parser.HasChildren
}

func (containerParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	n, ok := node.(*containerNode)
	if !ok {
		return parser.Close // one too deep, a line long
	}
	line, _ := reader.PeekLine()
	if !bytes.Contains(line, []byte(":::")) {
		return parser.Continue | parser.HasChildren
	}
	t := lineEnd(line)
	t = t[len(markers.Find(t)):]
	if colonClose.Match(t) && len(bytes.TrimRight(t, " \t")) >= n.colons && !innerOpen(node, pc) {
		_, seg := reader.PeekLine()
		n.closed, n.end = true, seg.Start
		reader.AdvanceToEOL()
		return parser.Close
	}
	return parser.Continue | parser.HasChildren
}

// innerOpen reports whether a container or fence inside node is open.
func innerOpen(node ast.Node, pc parser.Context) bool {
	blocks := pc.OpenedBlocks()
	for i, b := range blocks {
		if b.Node != node {
			continue
		}
		for _, in := range blocks[i+1:] {
			if k := in.Node.Kind(); k == kindContainer || k == ast.KindFencedCodeBlock {
				return true
			}
		}
	}
	return false
}

// strayParser reads a line of colons no container took.
type strayParser struct{ blockBase }

func (strayParser) Trigger() []byte { return []byte{':'} }

func (strayParser) Open(_ ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, _ := reader.PeekLine()
	pos := pc.BlockOffset()
	if pos < 0 {
		return nil, parser.NoChildren
	}
	t := lineEnd(line[pos:])
	if !colonClose.Match(t) {
		return nil, parser.NoChildren
	}
	reader.AdvanceToEOL()
	return &strayNode{text: string(t), msg: msgStrayClose}, parser.NoChildren
}

func (strayParser) Continue(ast.Node, text.Reader, parser.Context) parser.State { return parser.Close }

// lastDollarKey holds where the last line of the note that ends with $$ starts.
var lastDollarKey = parser.NewContextKey()

// mathBlockParser reads Obsidian display math: a line starting $$, up to a
// line ending $$. A $$ line with no such line anywhere after it is text,
// and so is one with more after a $$ on the same line.
type mathBlockParser struct{ blockBase }

func (mathBlockParser) Trigger() []byte { return []byte{'$'} }

func (mathBlockParser) Open(_ ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := reader.PeekLine()
	pos := pc.BlockOffset()
	if pos < 0 {
		return nil, parser.NoChildren
	}
	t := lineEnd(line[pos:])
	if !bytes.HasPrefix(t, []byte("$$")) {
		return nil, parser.NoChildren
	}
	n := &mathBlockNode{text: string(t)}
	first := bytes.TrimFunc(t[2:], space)
	switch {
	case bytes.HasSuffix(first, []byte("$$")):
		if len(first) < 3 {
			return nil, parser.NoChildren // $$$$ or $$ $$
		}
		n.closed = true
	case bytes.Contains(first, []byte("$$")):
		return nil, parser.NoChildren // $$a$$ and more
	default:
		if last, _ := pc.Get(lastDollarKey).(int); last <= seg.Start {
			return nil, parser.NoChildren
		}
	}
	reader.AdvanceToEOL()
	return n, parser.NoChildren
}

func (mathBlockParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	n := node.(*mathBlockNode)
	if n.closed {
		return parser.Close
	}
	line, _ := reader.PeekLine()
	if bytes.HasSuffix(bytes.TrimRight(line, " \t\n"), []byte("$$")) {
		n.closed = true
		reader.AdvanceToEOL()
		return parser.Close
	}
	reader.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

// fenceParser is goldmark's fenced code parser, noting which fences end
// at a closing fence rather than with their container or the note.
type fenceParser struct{ parser.BlockParser }

func (f fenceParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	_, seg := reader.PeekLine()
	st := f.BlockParser.Continue(node, reader, pc)
	if st == parser.Close {
		node.SetAttributeString("closed", seg.Start)
	}
	return st
}

// fenceEnd is where the line closing a fence starts, if one closes it.
func fenceEnd(n ast.Node) (int, bool) {
	v, ok := n.AttributeString("closed")
	end, _ := v.(int)
	return end, ok
}

// quoteParser is goldmark's blockquote parser, noting the lines it does
// not go on to.
type quoteParser struct{ parser.BlockParser }

func (q quoteParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	_, before := reader.Position()
	st := q.BlockParser.Continue(node, reader, pc)
	if st&parser.Continue == 0 {
		markLazy(reader, before, pc)
	}
	return st
}

// tableTransformer is goldmark's table transformer, taking only the tables
// GitHub and markdown-it take: goldmark pads a header row with fewer cells
// than its delimiter row, takes one with no pipe, and takes rows that are
// lazy lines, outside the list or quote the paragraph is in.
type tableTransformer struct{ parser.ParagraphTransformer }

func (t tableTransformer) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	lines, src := node.Lines(), reader.Source()
	line := func(i int) []byte { s := lines.At(i); return s.Value(src) }
	for i := 1; i < lines.Len(); i++ {
		n := delimCells(line(i))
		if n < 0 {
			continue
		}
		h := trim(string(line(i - 1)))
		lazy := (i > 1 && isLazy(src, lines.At(i-1), pc)) || isLazy(src, lines.At(i), pc)
		code := isIndented(src, lines.At(i-1), pc) || isIndented(src, lines.At(i), pc)
		if !strings.Contains(h, "|") || headerCells(h) != n || lazy || code {
			return
		}
		// A lazy row, or one indented as code, ends the table. What follows
		// is code while it is indented, then a paragraph.
		for j := i + 1; j < lines.Len(); j++ {
			if !isLazy(src, lines.At(j), pc) && !isIndented(src, lines.At(j), pc) {
				continue
			}
			var at ast.Node = node
			k := j
			if isIndented(src, lines.At(j), pc) {
				code := ast.NewCodeBlock()
				for ; k < lines.Len() && isIndented(src, lines.At(k), pc); k++ {
					code.Lines().Append(lines.At(k))
				}
				node.Parent().InsertAfter(node.Parent(), at, code)
				at = code
			}
			if k < lines.Len() {
				rest := ast.NewParagraph()
				for ; k < lines.Len(); k++ {
					rest.Lines().Append(lines.At(k))
				}
				node.Parent().InsertAfter(node.Parent(), at, rest)
			}
			lines.SetSliced(0, j)
			last := lines.At(j - 1)
			lines.Set(j-1, last.TrimRightSpace(src))
			break
		}
		t.ParagraphTransformer.Transform(node, reader, pc)
		return
	}
}

var delimCell = regexp.MustCompile(`^:?-+:?$`)

// delimCells is how many cells a table's delimiter row has, -1 if l is not one.
func delimCells(l []byte) int {
	s := trim(string(l))
	if len(s) < 2 || strings.Trim(s, "|-: \t") != "" || strings.Trim(s, "-") == "" || strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "-\t") {
		return -1
	}
	cols := strings.Split(s, "|")
	if trim(cols[0]) == "" {
		cols = cols[1:]
	}
	if len(cols) > 0 && trim(cols[len(cols)-1]) == "" {
		cols = cols[:len(cols)-1]
	}
	for _, c := range cols {
		if !delimCell.MatchString(trim(c)) {
			return -1
		}
	}
	return len(cols)
}

// headerCells is how many cells markdown-it finds in a table's header row:
// a pipe after a backslash does not split, and no cell is made before a
// leading pipe or after a trailing one.
func headerCells(s string) int {
	n, escaped := 1, false
	for i := 0; i < len(s); i++ {
		if s[i] == '|' && !escaped {
			n++
		}
		escaped = s[i] == '\\'
	}
	if strings.HasPrefix(s, "|") {
		n--
	}
	if len(s) > 1 && strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		n--
	}
	return n
}

// lazyKey holds where the lines a list or quote did not go on to start. A
// paragraph line among them, other than its first, is a lazy continuation
// line.
var lazyKey = parser.NewContextKey()

func markLazy(reader text.Reader, at text.Segment, pc parser.Context) {
	m, _ := pc.Get(lazyKey).(map[int]bool)
	if m == nil {
		m = map[int]bool{}
		pc.Set(lazyKey, m)
	}
	m[bytes.LastIndexByte(reader.Source()[:at.Start], '\n')+1] = true
}

func isLazy(src []byte, at text.Segment, pc parser.Context) bool {
	m, _ := pc.Get(lazyKey).(map[int]bool)
	return m[bytes.LastIndexByte(src[:at.Start], '\n')+1]
}

// indentKey holds where the lines indented as code start.
var indentKey = parser.NewContextKey()

func isIndented(src []byte, at text.Segment, pc parser.Context) bool {
	m, _ := pc.Get(indentKey).(map[int]bool)
	return m[bytes.LastIndexByte(src[:at.Start], '\n')+1]
}

// indentSpy notes each line indented as code where blocks may open. It
// opens nothing.
type indentSpy struct{ blockBase }

func (indentSpy) Trigger() []byte             { return nil }
func (indentSpy) CanAcceptIndentedLine() bool { return true }

func (indentSpy) Open(_ ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	if pc.BlockIndent() > 3 {
		m, _ := pc.Get(indentKey).(map[int]bool)
		if m == nil {
			m = map[int]bool{}
			pc.Set(indentKey, m)
		}
		_, seg := reader.Position()
		m[bytes.LastIndexByte(reader.Source()[:seg.Start], '\n')+1] = true
	}
	return nil, parser.NoChildren
}

func (indentSpy) Continue(ast.Node, text.Reader, parser.Context) parser.State { return parser.Close }

// listParser is goldmark's list or list item parser, noting the lines it
// does not go on to.
type listParser struct{ parser.BlockParser }

func (l listParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	_, before := reader.Position()
	st := l.BlockParser.Continue(node, reader, pc)
	if st&parser.Continue == 0 {
		markLazy(reader, before, pc)
	}
	return st
}
