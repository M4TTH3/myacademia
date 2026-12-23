package syntax

import (
	"strings"

	"github.com/yuin/goldmark/ast"
)

// The checks on a schedule that need more than one call.
const (
	msgCourseTop    = "a course goes at the top level of the note, not inside a list, quote or other block"
	msgInfoOutside  = "{schedule:info} goes inside a :::{schedule:course} block"
	msgInfoTwice    = "the course already has a {schedule:info} block"
	msgWeightPlace  = "{weight} goes on a deadline: a task line in a :::{schedule:course} block"
	msgWeightTwice  = "a deadline counts toward one weight row"
	msgStepCount    = "{steps} holds 1 to 12 steps, each a :::{step} Title block"
	msgWeightNoRows = "the course has no weight rows. Add weight lines to its {schedule:info} block"
)

// maxSteps is how many steps a {steps} block takes.
const maxSteps = 12

// dateNames are the plugins that date a task.
var dateNames = map[string]bool{"due": true, "start": true, "time": true, "done": true}

func msgDateBelow(name string) string { return "{" + name + "} goes on the first line of its task" }
func msgDateTwice(name string) string { return "a task has one {" + name + "}" }

// isCourse reports whether n is a :::{schedule:course} block.
func isCourse(n Node) bool {
	return n.Form == Container && n.Name == "schedule" && n.Command == "course"
}

// context checks what needs the calls around one: a question, box and the
// like are where they go, a diagram fits the steps that share it, a course
// is at the top level with a code no other course has, each course has at most one info
// block, a task has its dates once, on its first line, and a weight on a
// deadline names a row of its course. It runs after the walk, as a course's
// rows may come after its deadlines.
func (w *walker) context() {
	type course struct {
		info, bad bool
		rows      map[string]bool
	}
	courses := map[int]*course{}
	codes := map[string]bool{}
	fail := func(i int, msg string) {
		w.d.Nodes[i].Err = msg
		w.problem(w.at[i].off, w.at[i].text, msg)
	}
	for i, n := range w.d.Nodes {
		if p := plugins[n.Name]; n.Err == "" && p.In != "" && p.In != w.at[i].in {
			fail(i, p.Place)
		}
	}
	steps := map[int]int{} // how many each block has, by its node
	for i, n := range w.d.Nodes {
		if n.Form == Container && n.Name == "step" && w.at[i].in == "steps" {
			steps[w.at[i].of]++
		}
	}
	for i, n := range w.d.Nodes {
		switch {
		case n.Err != "":
		case n.Name == "steps" && (steps[i] == 0 || steps[i] > maxSteps):
			fail(i, msgStepCount)
		case n.Name == "diagram":
			d, _ := readDiagram(n.Body)
			if msg := d.fit(steps[w.at[i].of]); msg != "" {
				fail(i, msg)
			}
		}
	}
	for i, n := range w.d.Nodes {
		s := w.at[i]
		switch {
		case isCourse(n):
			if s.top {
				courses[i] = &course{}
			}
			if n.Err != "" {
				continue
			}
			code := strings.ToUpper(n.Attr("code"))
			switch {
			case !s.top:
				fail(i, msgCourseTop)
			case codes[code]:
				fail(i, n.Attr("code")+" is already a course in this note")
			default:
				codes[code] = true
			}
		case n.Form == Fence && n.Name == "schedule" && n.Command == "info":
			c := courses[s.course]
			switch {
			case c == nil:
				if n.Err == "" {
					fail(i, msgInfoOutside)
				}
			case c.info:
				if n.Err == "" {
					fail(i, msgInfoTwice)
				}
			case n.Err != "":
				c.info, c.bad = true, true
			default:
				c.info, c.rows = true, map[string]bool{}
				in, _ := ReadInfo(n.Body)
				for _, r := range in.Weights {
					c.rows[r.Row] = true
				}
			}
		}
	}
	type dated struct {
		line int
		name string
	}
	dates := map[dated]bool{}
	for i, n := range w.d.Nodes {
		if n.Form != Inline || !dateNames[n.Name] || n.Err != "" {
			continue
		}
		switch k := (dated{n.Line, n.Name}); {
		case w.at[i].below:
			fail(i, msgDateBelow(n.Name))
		case w.at[i].task && dates[k]:
			fail(i, msgDateTwice(n.Name))
		case w.at[i].task:
			dates[k] = true
		}
	}
	weighed := map[int]bool{} // the task lines with a weight
	for i, n := range w.d.Nodes {
		if n.Form != Inline || n.Name != "weight" || n.Err != "" {
			continue
		}
		s := w.at[i]
		c := courses[s.course]
		switch {
		case c == nil || !s.task:
			fail(i, msgWeightPlace)
		case weighed[n.Line]:
			fail(i, msgWeightTwice)
		default:
			weighed[n.Line] = true
			switch row := trim(n.Body); {
			case c.bad:
			case !c.info:
				fail(i, msgWeightNoRows)
			case !c.rows[row]:
				fail(i, `"`+row+`" is not a weight row of the course. Use a row its weight lines name`)
			}
		}
	}
}

// firstLine is the line, from 1, block n starts on, 0 if it is not known.
func (w *walker) firstLine(n ast.Node) int {
	if p := n.Pos(); p >= 0 {
		return w.t.lineOf(p) + 1
	}
	if n.Type() == ast.TypeBlock && n.Lines().Len() > 0 {
		return w.t.lineOf(n.Lines().At(0).Start) + 1
	}
	if c := n.FirstChild(); c != nil {
		return w.firstLine(c)
	}
	return 0
}

// lastLine is the last line, from 1, of block n that is not blank: the
// line before the block after it, or the last its parent holds.
func (w *walker) lastLine(n ast.Node) int {
	end := len(w.t.starts)
	for m := n; m.Parent() != nil; m = m.Parent() {
		if next := m.NextSibling(); next != nil {
			if l := w.firstLine(next); l > 0 {
				end = l - 1
				break
			}
		}
		if c, ok := m.Parent().(*containerNode); ok && c.closed {
			end = w.t.lineOf(c.end)
			break
		}
	}
	for start := w.firstLine(n); end > start && trim(w.t.line(end-1)) == ""; {
		end--
	}
	return end
}
