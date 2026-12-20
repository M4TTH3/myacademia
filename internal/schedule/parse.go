// Package schedule reads a term's Schedule.md: a section per course with its
// details, deadlines as task lines in the Obsidian Tasks format, and a grade
// weight table. It also edits single task lines in place, and keeps the
// parsed schedule and its change feed in SQLite.
package schedule

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Doc is a parsed Schedule.md.
type Doc struct {
	Title   string   `json:"title"`
	Courses []Course `json:"courses"`
	Items   []Item   `json:"-"`
}

// Course is a "## CODE - Name" section.
type Course struct {
	Code    string   `json:"code"`
	Name    string   `json:"name"`
	Line    int      `json:"line"`
	Links   []Link   `json:"links"`
	Details []Detail `json:"details"`
	Weights []Weight `json:"weights"`

	end   int // the section's last line
	table int // its first table line, 0 if none
}

// Link is a link on a detail line that holds only links.
type Link struct {
	Text   string `json:"text"`
	Target string `json:"target"`
	Wiki   bool   `json:"wiki,omitempty"`
}

// Detail is a bullet such as "Office hours: Wed 14:00". Text is markdown.
type Detail struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

// Weight is a row of the course's grade weight table.
type Weight struct {
	Item   string `json:"item"`
	Weight string `json:"weight"`
}

// Item is one task line.
type Item struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Term      string `json:"term"`
	Line      int    `json:"line"`
	Course    string `json:"course"`
	Title     string `json:"title"`
	Due       string `json:"due"`
	Time      string `json:"time"`
	Start     string `json:"start"`
	Done      bool   `json:"done"`
	DoneDate  string `json:"doneDate"`
	Weight    string `json:"weight"`
	WeightRow string `json:"weightRow"`
}

// IsSchedule reports whether a vault path is a schedule file.
func IsSchedule(p string) bool {
	return strings.EqualFold(path.Base(p), "Schedule.md")
}

// TermOf is the folder a schedule sits in.
func TermOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

var (
	headingRE = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)
	fenceRE   = regexp.MustCompile("^[ \\t>]*(`{3,}|~{3,})")
	taskRE    = regexp.MustCompile(`^([ \t]*(?:>[ \t]?)*[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]+\[)(.)\]([ \t]+|$)`)
	bulletRE  = regexp.MustCompile(`^ {0,3}[-*+][ \t]+(.*)$`)
	labelRE   = regexp.MustCompile(`^([^:\[\]()]{1,40}):[ \t]+(.+)$`)
	delimRE   = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)
	mdLinkRE  = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	wikiRE    = regexp.MustCompile(`\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|([^\]]*))?\]\]`)
	courseSep = regexp.MustCompile(`\s+[-–—]\s+|:\s+`)
	linkJunk  = regexp.MustCompile(`[\s·•|,/–—-]+`)
)

// Parse reads the Schedule.md at vault path p.
func Parse(p, text string) Doc {
	doc := Doc{Courses: []Course{}}
	term := TermOf(p)
	var cur *Course
	var curItems []int // indexes into doc.Items of the current course
	finish := func(end int) {
		if cur == nil {
			return
		}
		cur.end = end
		for _, i := range curItems {
			doc.Items[i].Weight, doc.Items[i].WeightRow = matchWeight(cur.Weights, doc.Items[i].Title)
		}
		doc.Courses = append(doc.Courses, *cur)
		cur, curItems = nil, nil
	}

	lines := splitLines(text)
	fence := ""
	for n := 0; n < len(lines); n++ {
		l := lines[n]
		s := text[l.start:l.end]
		if n == 0 && s == "---" {
			n = skipFrontMatter(text, lines)
			continue
		}
		if fence != "" {
			if m := fenceRE.FindStringSubmatch(s); m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(s[strings.Index(s, m[1])+len(m[1]):]) == "" {
				fence = ""
			}
			continue
		}
		if m := fenceRE.FindStringSubmatch(s); m != nil {
			fence = m[1]
			continue
		}
		if m := headingRE.FindStringSubmatch(s); m != nil {
			switch level := len(m[1]); {
			case level == 1:
				finish(n)
				if doc.Title == "" {
					doc.Title = m[2]
				}
			case level == 2:
				finish(n)
				code, name := splitCourse(m[2])
				cur = &Course{Code: code, Name: name, Line: n + 1, Links: []Link{}, Details: []Detail{}, Weights: []Weight{}}
			}
			continue
		}
		if it, ok := parseTask(s); ok {
			it.Path, it.Term, it.Line = p, term, n+1
			if cur != nil {
				it.Course = cur.Code
				curItems = append(curItems, len(doc.Items))
			}
			doc.Items = append(doc.Items, it)
			continue
		}
		if cur == nil {
			continue
		}
		if m := bulletRE.FindStringSubmatch(s); m != nil {
			addDetail(cur, strings.TrimSpace(m[1]))
			continue
		}
		if n+1 < len(lines) && strings.Contains(s, "|") && delimRE.MatchString(text[lines[n+1].start:lines[n+1].end]) {
			n = readTable(cur, text, lines, n)
		}
	}
	finish(len(lines))
	assignIDs(doc.Items)
	return doc
}

type span struct{ start, end, next int } // line content is [start, end), the next line starts at next

// splitLines splits at \n, \r\n and a lone \r, as markdown does.
func splitLines(text string) []span {
	var out []span
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\n':
			out = append(out, span{start, i, i + 1})
			start = i + 1
		case '\r':
			end := i
			if i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			out = append(out, span{start, end, i + 1})
			start = i + 1
		}
	}
	if start < len(text) {
		out = append(out, span{start, len(text), len(text)})
	}
	return out
}

// skipFrontMatter returns the index of the line closing the front matter.
func skipFrontMatter(text string, lines []span) int {
	for n := 1; n < len(lines); n++ {
		if s := text[lines[n].start:lines[n].end]; s == "---" || s == "..." {
			return n
		}
	}
	return 0
}

// splitCourse splits "CS451 - Data-Intensive Distributed Computing".
func splitCourse(h string) (code, name string) {
	if loc := courseSep.FindStringIndex(h); loc != nil {
		return strings.TrimSpace(h[:loc[0]]), strings.TrimSpace(h[loc[1]:])
	}
	return strings.TrimSpace(h), ""
}

func addDetail(c *Course, s string) {
	var links []Link
	for _, m := range wikiRE.FindAllStringSubmatch(s, -1) {
		text := strings.TrimSpace(m[2])
		if text == "" {
			text = path.Base(strings.TrimSpace(m[1]))
		}
		links = append(links, Link{Text: text, Target: strings.TrimSpace(m[1]), Wiki: true})
	}
	rest := wikiRE.ReplaceAllString(s, "")
	for _, m := range mdLinkRE.FindAllStringSubmatch(rest, -1) {
		links = append(links, Link{Text: strings.TrimSpace(m[1]), Target: m[2]})
	}
	rest = mdLinkRE.ReplaceAllString(rest, "")
	label, text := "", s
	if m := labelRE.FindStringSubmatch(s); m != nil {
		label, text = strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		if lm := labelRE.FindStringSubmatch(rest); lm != nil {
			rest = lm[2]
		}
	}
	// A line of links only, such as "Course page: [Learn](…) · [Piazza](…)".
	if len(links) > 0 && linkJunk.ReplaceAllString(rest, "") == "" {
		c.Links = append(c.Links, links...)
		return
	}
	c.Details = append(c.Details, Detail{Label: label, Text: text})
}

// readTable reads a table starting at line n and returns its last line.
func readTable(c *Course, text string, lines []span, n int) int {
	head := cells(text[lines[n].start:lines[n].end])
	wcol := -1
	for i, h := range head {
		if strings.Contains(strings.ToLower(h), "weight") {
			wcol = i
			break
		}
	}
	if c.table == 0 {
		c.table = n + 1
	}
	icol := 0
	if wcol == 0 {
		icol = 1
	}
	last := n + 1
	for m := n + 2; m < len(lines); m++ {
		s := text[lines[m].start:lines[m].end]
		if strings.TrimSpace(s) == "" || !strings.Contains(s, "|") {
			break
		}
		last = m
		row := cells(s)
		if wcol < 0 || wcol >= len(row) || icol >= len(row) || row[icol] == "" {
			continue
		}
		c.Weights = append(c.Weights, Weight{Item: row[icol], Weight: row[wcol]})
	}
	return last
}

// cells splits a table row at unescaped pipes and drops markdown escapes,
// so "6 \* 9%" reads "6 * 9%".
func cells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") && !strings.HasSuffix(row, `\|`) {
		row = row[:len(row)-1]
	}
	var out []string
	var b strings.Builder
	for i := 0; i < len(row); i++ {
		switch {
		case row[i] == '\\' && i+1 < len(row) && strings.IndexByte(punctuation, row[i+1]) >= 0:
			b.WriteByte(row[i+1])
			i++
		case row[i] == '|':
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(row[i])
		}
	}
	return append(out, strings.TrimSpace(b.String()))
}

// punctuation is what a backslash escapes in markdown.
const punctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// parseTask reads a task line. It reports false for other lines and for
// tasks with no title.
func parseTask(s string) (Item, bool) {
	m := taskRE.FindStringSubmatchIndex(s)
	if m == nil {
		return Item{}, false
	}
	status := s[m[4]:m[5]]
	fs := scanFields(s[m[1]:])
	it := Item{Title: fs.title(s[m[1]:])}
	if it.Title == "" {
		return Item{}, false
	}
	it.Done = status == "x" || status == "X" || status == "-"
	for _, f := range fs {
		switch f.kind {
		case fieldDue:
			it.Due = f.value
		case fieldTime:
			it.Time = f.value
		case fieldStart:
			it.Start = f.value
		case fieldDone:
			it.DoneDate = f.value
		case fieldID:
			it.ID = f.value // replaced by assignIDs, which uses it
		}
	}
	return it, true
}

// assignIDs gives each item an id that survives edits to its dates and
// moves within the file: from its Tasks 🆔 if it has one, else from its
// course and title.
func assignIDs(items []Item) {
	seen := map[string]int{}
	for i := range items {
		it := &items[i]
		key := "id\x00" + it.ID
		if it.ID == "" {
			key = "title\x00" + strings.ToLower(it.Course) + "\x00" + strings.ToLower(it.Title)
		}
		n := seen[key]
		seen[key] = n + 1
		sum := sha256.Sum256([]byte(it.Path + "\x00" + key + "\x00" + strconv.Itoa(n)))
		it.ID = hex.EncodeToString(sum[:8])
	}
}

var idRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidID reports whether s has the form of an item id.
func ValidID(s string) bool { return idRE.MatchString(s) }

// matchWeight finds the weight row an item counts toward: a row named like
// the start of its title ("Midterm", "Final exam"), else a group whose
// first word is the item's kind ("Quizzes" for "Quiz 1", "Assignments" for
// "A3 Inverted Index"). A group's name ends in a plural, so "Project
// proposal" is no group for "Project presentation".
func matchWeight(ws []Weight, title string) (weight, row string) {
	t := strings.ToLower(title)
	best := -1
	for i, w := range ws {
		name := strings.ToLower(strings.TrimSpace(w.Item))
		if name != "" && (t == name || strings.HasPrefix(t, name+" ")) && (best < 0 || len(name) > len(ws[best].Item)) {
			best = i
		}
	}
	if best >= 0 {
		return ws[best].Weight, ws[best].Item
	}
	kind := strings.ToLower(firstWord(title))
	if assignmentRE.MatchString(kind) {
		kind = "assignment"
	}
	for _, w := range ws {
		name, _, _ := strings.Cut(strings.ToLower(w.Item), "(")
		words := strings.Fields(name)
		if len(words) == 0 || singular(words[len(words)-1]) == words[len(words)-1] {
			continue
		}
		if g := singular(strings.ToLower(firstWord(w.Item))); g != "" && g == kind {
			return w.Weight, w.Item
		}
	}
	return "", ""
}

var assignmentRE = regexp.MustCompile(`^a\d+$`)

func firstWord(s string) string {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' || r == '(' || r == ':' })
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func singular(w string) string {
	switch {
	case strings.HasSuffix(w, "zzes"):
		return w[:len(w)-3]
	case strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss"):
		return w[:len(w)-1]
	}
	return w
}

// ValidDate reports whether s is a real YYYY-MM-DD date.
func ValidDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil && len(s) == 10
}
