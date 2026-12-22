package schedule

import (
	"errors"
	"strings"
	"unicode"

	"myacademia/internal/syntax"
)

// InputError refuses an edit. Its message is fixed and safe to show.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

var (
	ErrNoItem   = errors.New("no such item in the schedule")
	ErrNoCourse = errors.New("no such course in the schedule")

	errTitle    = &InputError{"title must be one line of 1 to 300 characters of plain text, without plugin calls such as {due}`2026-10-26` or Obsidian syntax"}
	errDate     = &InputError{"dates must be real dates written YYYY-MM-DD"}
	errTime     = &InputError{"time must be a time of day such as 19:00 or 7:00 pm"}
	errHidden   = &InputError{"the title has a ` with no partner, which would hide the dates after it: remove it or close it"}
	errDoneDate = &InputError{"doneDate must be a real date written YYYY-MM-DD"}
	errWeight   = &InputError{"weight must name a row of the course's weight lines, written as in its {schedule:info} block"}
)

// Change edits an item's line. Nil fields stay as they are and an empty
// string removes the field. DoneDate is needed to mark an open item done.
// Weight names a row of the item's course.
type Change struct {
	Title    *string
	Due      *string
	Time     *string
	Start    *string
	Weight   *string
	Done     *bool
	DoneDate string
}

// NewItem is a deadline to add to a course. Weight names one of its rows.
type NewItem struct {
	Title, Due, Time, Start, Weight string
}

// courseOf is the course of the item on line, from 1.
func courseOf(doc Doc, line int) (Course, bool) {
	for _, it := range doc.Items {
		if it.Line != line || it.Course == "" {
			continue
		}
		for _, c := range doc.Courses {
			if c.Code == it.Course {
				return c, true
			}
		}
	}
	return Course{}, false
}

// hasRow reports whether row is one of c's weight rows.
func hasRow(c Course, row string) bool {
	for _, w := range c.Weights {
		if w.Item == row {
			return true
		}
	}
	return false
}

// CleanTitle checks a title for a task line. A call or Obsidian syntax in
// it would be read as a field or make the line one the check refuses. Nor
// may it change how a field after it reads, as an open backtick would.
func CleanTitle(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 300 || strings.ContainsFunc(s, unicode.IsControl) {
		return "", errTitle
	}
	if doc := syntax.Parse("- [ ] " + s); len(doc.Nodes) > 0 || len(doc.Problems) > 0 {
		return "", errTitle
	}
	doc := syntax.Parse("- [ ] " + s + " {due}`2000-01-01`")
	if len(doc.Nodes) != 1 || doc.Nodes[0].Name != "due" || doc.Nodes[0].Body != "2000-01-01" || len(doc.Problems) > 0 {
		return "", errTitle
	}
	return s, nil
}

func cleanDate(p *string) error {
	if p != nil && *p != "" && !syntax.ValidDate(*p) {
		return errDate
	}
	return nil
}

func cleanTime(p *string) error {
	if p == nil || *p == "" {
		return nil
	}
	t, ok := ParseTime(*p)
	if !ok {
		return errTime
	}
	*p = t
	return nil
}

// Update returns text with the task on line (from 1) changed. Every other
// byte of the file stays as it was.
func Update(text string, line int, c Change) (string, error) {
	if c.Title != nil {
		t, err := CleanTitle(*c.Title)
		if err != nil {
			return "", err
		}
		c.Title = &t
	}
	for _, p := range []*string{c.Due, c.Start} {
		if err := cleanDate(p); err != nil {
			return "", err
		}
	}
	if err := cleanTime(c.Time); err != nil {
		return "", err
	}
	if c.DoneDate != "" && !syntax.ValidDate(c.DoneDate) {
		return "", errDoneDate
	}
	if c.Weight != nil && *c.Weight != "" {
		*c.Weight = syntax.Trim(*c.Weight)
		if co, ok := courseOf(Parse("", text), line); !ok || !hasRow(co, *c.Weight) {
			return "", errWeight
		}
	}

	lines := splitLines(text)
	if line < 1 || line > len(lines) {
		return "", ErrNoItem
	}
	l := lines[line-1]
	s := text[l.start:l.end]
	m := taskRE.FindStringSubmatchIndex(s)
	if m == nil {
		return "", ErrNoItem
	}
	status := s[m[4]:m[5]]
	after := s[m[5]:m[1]]
	d := s[m[1]:]
	wasDone := status == "x" || status == "X" || status == "-"

	if c.Title != nil {
		d = setTitle(d, *c.Title)
	}
	if c.Start != nil {
		d = setField(d, fieldStart, *c.Start)
	}
	if c.Due != nil {
		d = setField(d, fieldDue, *c.Due)
	}
	if c.Time != nil {
		d = setField(d, fieldTime, *c.Time)
	}
	if c.Weight != nil {
		d = setField(d, fieldWeight, *c.Weight)
	}
	for kind, v := range map[fieldKind]*string{fieldStart: c.Start, fieldDue: c.Due, fieldTime: c.Time, fieldWeight: c.Weight} {
		if v != nil && !reads(d, kind, *v) {
			return "", errHidden
		}
	}
	if c.Done != nil {
		switch {
		case *c.Done && wasDone && c.DoneDate == "":
			// Already done: keep the day it was done.
		case *c.Done && c.DoneDate == "":
			return "", errDoneDate
		case *c.Done:
			status = "x"
			d = setField(d, fieldDone, "")
			// Without its date when the line would hide it.
			if dated := appendField(d, fieldDone, c.DoneDate); reads(dated, fieldDone, c.DoneDate) {
				d = dated
			}
		default:
			status = " "
			d = setField(d, fieldDone, "")
		}
	}
	if after == "]" && d != "" {
		after = "] "
	}
	return text[:l.start] + s[:m[4]] + status + after + d + text[l.end:], nil
}

// setField sets, replaces or removes (value "") one field, leaving the
// rest of the description as written.
func setField(d string, kind fieldKind, value string) string {
	fs := scanFields(d)
	if f, ok := fs.find(kind); ok {
		if value == "" { // every one of them
			return setField(removeSpan(d, f.start, f.end), kind, "")
		}
		return d[:f.start] + write(kind, value) + d[f.end:]
	}
	if value == "" {
		return d
	}
	var before []fieldKind
	switch kind {
	case fieldTime:
		if due, ok := fs.find(fieldDue); ok {
			return d[:due.end] + " " + write(kind, value) + d[due.end:]
		}
		before = []fieldKind{fieldWeight, fieldDone}
	case fieldDue:
		before = []fieldKind{fieldTime, fieldWeight, fieldDone}
	case fieldStart:
		before = []fieldKind{fieldDue, fieldTime, fieldWeight, fieldDone}
	case fieldWeight:
		before = []fieldKind{fieldDone}
	}
	if f, ok := fs.find(before...); ok {
		return d[:f.start] + write(kind, value) + " " + d[f.start:]
	}
	return appendField(d, kind, value)
}

// reads reports whether d has value for kind, "" for none. An open
// backtick hides the fields after it.
func reads(d string, kind fieldKind, value string) bool {
	f, _ := scanFields(d).find(kind)
	return f.value == value
}

// appendField adds a field at the end, before any trailing spaces.
func appendField(d string, kind fieldKind, value string) string {
	e := len(strings.TrimRight(d, " \t"))
	sep := " "
	if e == 0 {
		sep = ""
	}
	return d[:e] + sep + write(kind, value) + d[e:]
}

// removeSpan cuts [a, b) and the spaces before it, or after it when it
// starts the description.
func removeSpan(d string, a, b int) string {
	s := a
	for s > 0 && (d[s-1] == ' ' || d[s-1] == '\t') {
		s--
	}
	if s == 0 {
		for b < len(d) && (d[b] == ' ' || d[b] == '\t') {
			b++
		}
	}
	return d[:s] + d[b:]
}

// setTitle replaces the text outside the fields with title. Title text
// split around fields is gathered where it first appears.
func setTitle(d, title string) string {
	fs := scanFields(d)
	type gap struct{ a, b int }
	var gaps []gap
	at := 0
	for _, f := range fs {
		gaps = append(gaps, gap{at, f.start})
		at = f.end
	}
	gaps = append(gaps, gap{at, len(d)})
	var text []gap // trimmed text in each gap
	for _, g := range gaps {
		s := d[g.a:g.b]
		lead := len(s) - len(strings.TrimLeft(s, " \t"))
		t := strings.TrimSpace(s)
		if t != "" {
			text = append(text, gap{g.a + lead, g.a + lead + len(t)})
		}
	}
	if len(text) == 0 {
		if d == "" {
			return title
		}
		return title + " " + d
	}
	for i := len(text) - 1; i > 0; i-- {
		d = removeSpan(d, text[i].a, text[i].b)
	}
	return d[:text[0].a] + title + d[text[0].b:]
}

// Add returns text with a new open item under course, among its deadlines
// in date order, and the new item's line (from 1).
func Add(text, course string, it NewItem) (string, int, error) {
	title, err := CleanTitle(it.Title)
	if err != nil {
		return "", 0, err
	}
	if err := cleanDate(&it.Due); err != nil {
		return "", 0, err
	}
	if err := cleanDate(&it.Start); err != nil {
		return "", 0, err
	}
	if err := cleanTime(&it.Time); err != nil {
		return "", 0, err
	}
	doc := Parse("", text)
	ci := -1
	for i, c := range doc.Courses {
		if strings.EqualFold(c.Code, course) {
			ci = i
			break
		}
	}
	if ci < 0 {
		return "", 0, ErrNoCourse
	}
	c := doc.Courses[ci]
	it.Weight = syntax.Trim(it.Weight)
	if it.Weight != "" && !hasRow(c, it.Weight) {
		return "", 0, errWeight
	}

	desc := title
	if it.Start != "" {
		desc += " " + write(fieldStart, it.Start)
	}
	if it.Due != "" {
		desc += " " + write(fieldDue, it.Due)
	}
	if it.Time != "" {
		desc += " " + write(fieldTime, it.Time)
	}
	if it.Weight != "" {
		desc += " " + write(fieldWeight, it.Weight)
	}

	lines := splitLines(text)
	eol := lineEnding(text)
	ending := func(n int) string { // the ending of line n (from 0)
		if e := text[lines[n].end:lines[n].next]; e != "" {
			return e
		}
		return eol
	}
	var tasks []Item
	for _, t := range doc.Items {
		if t.Line > c.Line && t.Line <= c.end {
			tasks = append(tasks, t)
		}
	}

	if len(tasks) > 0 {
		prefix := func(t Item) string {
			s := text[lines[t.Line-1].start:lines[t.Line-1].end]
			return s[:taskRE.FindStringSubmatchIndex(s)[3]]
		}
		// The new one goes at the outermost level a deadline is at.
		first := tasks[0]
		for _, t := range tasks {
			if len(leading(prefix(t))) < len(leading(prefix(first))) {
				first = t
			}
		}
		top := leading(prefix(first))
		newLine := prefix(first) + " ] " + desc
		last := first
		for _, t := range tasks {
			if leading(prefix(t)) != top {
				continue
			}
			if it.Due != "" && t.Due != "" && t.Due > it.Due {
				n := t.Line - 1
				return text[:lines[n].start] + newLine + ending(n) + text[lines[n].start:], t.Line, nil
			}
			last = t
		}
		// After the last deadline and anything nested under it.
		n := doc.ends[last.Line] - 1
		return insertAfter(text, lines, n, newLine, ending(n)), n + 2, nil
	}

	// No deadlines yet: a list of its own at the end of the block, after a
	// blank line if anything is above it.
	newLine := "- [ ] " + desc
	n := c.end - 2 // the last line inside the block, from 0
	for n > c.Line-1 && strings.TrimSpace(text[lines[n].start:lines[n].end]) == "" {
		n--
	}
	ins := newLine
	at := n + 2
	if n > c.Line-1 {
		ins = ending(n) + ins
		at++
	}
	return insertAfter(text, lines, n, ins, ending(n)), at, nil
}

// insertAfter puts s on its own line after line n (from 0).
func insertAfter(text string, lines []span, n int, s, end string) string {
	l := lines[n]
	if l.next == l.end { // the last line has no ending
		return text + end + s
	}
	return text[:l.next] + s + end + text[l.next:]
}

// leading is the indent and quote markers before a list marker.
func leading(s string) string { return s[:len(s)-len(strings.TrimLeft(s, " \t>"))] }

// lineEnding is the file's first line ending, "\n" if it has none.
func lineEnding(text string) string {
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		if text[i] == '\r' && i+1 < len(text) && text[i+1] == '\n' {
			return "\r\n"
		}
		return text[i : i+1]
	}
	return "\n"
}
