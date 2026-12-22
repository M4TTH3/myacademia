// Package schedule reads a term's Schedule.md: a :::{schedule:course} block
// per course, with a {schedule:info} block of links and grade weights, and
// deadlines as task lines with {due}, {start}, {time}, {done} and {weight}
// calls. It also edits single task lines in place, and keeps the parsed
// schedule and its change feed in SQLite.
package schedule

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"regexp"
	"strconv"
	"strings"

	"myacademia/internal/syntax"
)

// Doc is a parsed Schedule.md.
type Doc struct {
	Title   string   `json:"title"`
	Courses []Course `json:"courses"`
	Items   []Item   `json:"-"`

	ends map[int]int // the last line of each item's list item, by its line
}

// Course is a :::{schedule:course} block.
type Course struct {
	Code    string   `json:"code"`
	Name    string   `json:"name"`
	Line    int      `json:"line"`
	Links   []Link   `json:"links"`
	Weights []Weight `json:"weights"`
	Notes   string   `json:"notes"` // the block's markdown less its info and deadlines

	end int // the line closing the block
}

// Link is a link line of the course's info. Vault is set when the target
// is a note or file in the vault, not a web address.
type Link struct {
	Text   string `json:"text"`
	Target string `json:"target"`
	Vault  bool   `json:"vault,omitempty"`
}

// Weight is a weight line of the course's info: a row of its grade weights.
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

// taskRE finds the checkbox of a task line. A list item may start inside
// another, as in "- - [ ] A1".
var taskRE = regexp.MustCompile(`^([ \t]*(?:>[ \t]?)*[ \t]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+(?:>[ \t]?)*[ \t]*)*?(?:[-*+]|\d{1,9}[.)])[ \t]+\[)(.)\]([ \t]+|$)`)

// Parse reads the Schedule.md at vault path p. A course block the note
// syntax refuses, or one not closed, is not read. Deadlines outside a course
// are read with no course.
func Parse(p, text string) Doc {
	sd := syntax.Parse(text)
	doc := Doc{Title: sd.Title, Courses: []Course{}, ends: map[int]int{}}
	for _, n := range sd.Nodes {
		if n.Form == syntax.Container && n.Name == "schedule" && n.Command == "course" && n.Err == "" && n.End > 0 {
			doc.Courses = append(doc.Courses, Course{Code: n.Attr("code"), Name: n.Arg, Line: n.Line, end: n.End, Links: []Link{}, Weights: []Weight{}})
		}
	}
	lines := splitLines(text)
	// The course each line is inside, -1 if none. Courses are top level, so
	// they never overlap.
	courseAt := make([]int, len(lines)+2)
	for i := range courseAt {
		courseAt[i] = -1
	}
	for i, c := range doc.Courses {
		for n := c.Line + 1; n < c.end; n++ {
			courseAt[n] = i
		}
	}
	in := func(line int) int { return courseAt[line] }
	// Lines the notes leave out, as +1 where a range starts and -1 after it ends.
	cut := make([]int, len(lines)+2)
	skip := func(from, to int) {
		cut[from]++
		cut[to+1]--
	}
	for _, n := range sd.Nodes {
		if n.Form != syntax.Fence || n.Name != "schedule" || n.Command != "info" {
			continue
		}
		i := in(n.Line)
		if i < 0 {
			continue
		}
		c := &doc.Courses[i]
		end := n.End
		if end == 0 {
			end = c.end - 1
		}
		skip(n.Line, end)
		if n.Err != "" {
			continue
		}
		info, _ := syntax.ReadInfo(n.Body)
		for _, l := range info.Links {
			c.Links = append(c.Links, Link{Text: l.Text, Target: l.Target, Vault: !l.Web})
		}
		for _, w := range info.Weights {
			c.Weights = append(c.Weights, Weight{Item: w.Row, Weight: w.Share})
		}
	}

	term := TermOf(p)
	for _, t := range sd.Tasks {
		i := in(t.Line)
		if i >= 0 {
			skip(t.Line, t.End)
		}
		l := lines[t.Line-1]
		it, ok := parseTask(text[l.start:l.end])
		if !ok {
			continue
		}
		it.Path, it.Term, it.Line = p, term, t.Line
		doc.ends[t.Line] = t.End
		row := it.WeightRow
		it.WeightRow = ""
		if i >= 0 {
			c := doc.Courses[i]
			it.Course = c.Code
			for _, w := range c.Weights {
				if w.Item == row {
					it.Weight, it.WeightRow = w.Weight, w.Item
				}
			}
		}
		doc.Items = append(doc.Items, it)
	}
	for n := 1; n < len(cut); n++ {
		cut[n] += cut[n-1]
	}
	for i := range doc.Courses {
		doc.Courses[i].Notes = notes(text, lines, doc.Courses[i], cut)
	}
	assignIDs(doc.Items)
	return doc
}

// notes is the markdown inside a course block, less the lines cut, those
// with cut[n] > 0.
func notes(text string, lines []span, c Course, cut []int) string {
	var kept []string
	for n := c.Line + 1; n < c.end; n++ {
		if cut[n] > 0 {
			continue
		}
		l := lines[n-1]
		kept = append(kept, text[l.start:l.end])
	}
	return strings.Trim(strings.Join(kept, "\n"), "\n \t")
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
		at := map[fieldKind]*string{fieldDue: &it.Due, fieldTime: &it.Time, fieldStart: &it.Start, fieldDone: &it.DoneDate, fieldWeight: &it.WeightRow}[f.kind]
		if *at == "" { // the first counts, and is the one an edit changes
			*at = f.value
		}
	}
	return it, true
}

// assignIDs gives each item an id that survives edits to its dates and
// moves within the file, from its course and title. The store follows an
// item to its new id when its title changes.
func assignIDs(items []Item) {
	seen := map[string]int{}
	for i := range items {
		it := &items[i]
		key := "title\x00" + strings.ToLower(it.Course) + "\x00" + strings.ToLower(it.Title)
		n := seen[key]
		seen[key] = n + 1
		sum := sha256.Sum256([]byte(it.Path + "\x00" + key + "\x00" + strconv.Itoa(n)))
		it.ID = hex.EncodeToString(sum[:8])
	}
}

var idRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidID reports whether s has the form of an item id.
func ValidID(s string) bool { return idRE.MatchString(s) }
