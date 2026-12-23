package syntax

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A ```{diagram} block is a drawing in a small part of SVG. It is read here
// and in web/src/markdown/diagram.ts by the same rules, with the elements,
// attributes and classes in diagram.json. Nothing outside that table is let
// through, and the web app draws what was read, never the source.

//go:embed diagram.json
var diagramJSON []byte

type diagramElement struct {
	Holds string            `json:"holds"` // "parts", "text" or "" for nothing
	Attrs map[string]string `json:"attrs"` // the kind of value each takes
}

var drawing = func() (d struct {
	Every    map[string]string         `json:"every"` // attributes of everything in the svg
	Elements map[string]diagramElement `json:"elements"`
	Values   map[string]struct {
		Pattern pattern `json:"pattern"`
		Like    string  `json:"like"`
	} `json:"values"`
	Classes []string `json:"classes"`
}) {
	if err := json.Unmarshal(diagramJSON, &d); err != nil {
		panic(err)
	}
	return d
}()

// stepUse is a part of a diagram that says something about steps: a range,
// or one value for each.
type stepUse struct {
	line        int    // of the diagram, from 1
	attr, value string // as written
	values      int    // how many values, 0 for a range
	from, to    int    // the range, to is 0 when it has no end
}

// diagram is what a drawing says that Go needs: the web app draws it.
type diagram struct {
	words string // what a reader sees, on the lines it is written
	uses  []stepUse
}

const (
	maxDiagram      = 64 << 10 // characters
	maxDiagramDepth = 20
	msgDiagramRoot  = `a diagram is one <svg viewBox="0 0 640 260"> element with nothing around it`
	msgDiagramTag   = `tags are written <name attr="value">, with no comments`
	msgDiagramText  = "write & as &amp;, < as &lt; and other characters as they are"
	msgDiagramSteps = "data-step, data-hot and values split by | go only in a diagram its steps share: directly inside :::{steps}"
)

var (
	diagramTag  = regexp.MustCompile(`^<(/?)([A-Za-z][A-Za-z0-9-]*)((?:[ \n\t]+[A-Za-z][A-Za-z0-9:-]*="[^"<]*")*)[ \n\t]*(/?)>`)
	diagramAttr = regexp.MustCompile(`([A-Za-z][A-Za-z0-9:-]*)="([^"<]*)"`)
)

// readDiagram reads a drawing. Its error is "" when it is fine.
func readDiagram(src string) (diagram, string) {
	var d diagram
	var words strings.Builder
	var open []string
	line, done := 1, false
	if utf8.RuneCountInString(src) > maxDiagram {
		return d, fmt.Sprintf("a diagram takes at most %d characters", maxDiagram)
	}
	bad := func(msg string) (diagram, string) {
		return d, fmt.Sprintf("line %d of the diagram: %s", line, msg)
	}
	for i := 0; i < len(src); {
		if src[i] != '<' {
			end := strings.IndexByte(src[i:], '<')
			if end < 0 {
				end = len(src) - i
			}
			text := src[i : i+end]
			i += end
			blank := strings.Trim(text, " \n\t") == ""
			if len(open) > 0 && drawing.Elements[open[len(open)-1]].Holds == "text" {
				shown, ok := unescape(text)
				if !ok {
					return bad(msgDiagramText)
				}
				words.WriteString(shown)
			} else if !blank {
				line += strings.Count(text[:strings.IndexFunc(text, func(r rune) bool { return !strings.ContainsRune(" \n\t", r) })], "\n")
				if len(open) == 0 {
					return bad(msgDiagramRoot)
				}
				return bad("words go in a <text>")
			} else {
				words.WriteString(strings.Repeat("\n", strings.Count(text, "\n")))
			}
			line += strings.Count(text, "\n")
			continue
		}
		m := diagramTag.FindStringSubmatch(src[i:])
		if m == nil {
			return bad(msgDiagramTag)
		}
		name := m[2]
		el, ok := drawing.Elements[name]
		if !ok {
			return bad(fmt.Sprintf("<%s> is not allowed. A diagram takes %s", name, strings.Join(diagramNames(), ", ")))
		}
		if m[1] != "" {
			if len(open) == 0 || open[len(open)-1] != name || m[3] != "" || m[4] != "" {
				return bad(fmt.Sprintf("</%s> closes nothing", name))
			}
			open = open[:len(open)-1]
			done = len(open) == 0
		} else {
			if (name == "svg") != (len(open) == 0) || done {
				return bad(msgDiagramRoot)
			}
			if len(open) > 0 {
				in := open[len(open)-1]
				if holds := drawing.Elements[in].Holds; holds == "" || (holds == "text") != (name == "tspan") {
					return bad(fmt.Sprintf("<%s> does not go in <%s>", name, in))
				}
			}
			if msg := d.attrs(name, el, m[3], line); msg != "" {
				return bad(msg)
			}
			if m[4] == "" {
				if open = append(open, name); len(open) > maxDiagramDepth {
					return bad(fmt.Sprintf("elements nest at most %d deep", maxDiagramDepth))
				}
			} else {
				done = len(open) == 0
			}
		}
		words.WriteString(strings.Repeat("\n", strings.Count(m[0], "\n")))
		if name == "text" {
			words.WriteByte(' ')
		}
		line += strings.Count(m[0], "\n")
		i += len(m[0])
	}
	if len(open) > 0 {
		return bad(fmt.Sprintf("<%s> is not closed", open[len(open)-1]))
	}
	if !done {
		return bad(msgDiagramRoot)
	}
	d.words = words.String()
	return d, ""
}

// attrs checks an element's attributes, and notes what they say of steps.
func (d *diagram) attrs(name string, el diagramElement, src string, line int) string {
	seen := map[string]bool{}
	for _, m := range diagramAttr.FindAllStringSubmatch(src, -1) {
		key, value := m[1], m[2]
		kind, ok := el.Attrs[key]
		if !ok && name != "svg" {
			kind, ok = drawing.Every[key]
		}
		switch {
		case !ok:
			return fmt.Sprintf("<%s> takes no %s. It takes %s. Colours, arrows and kinds of text are classes: %s",
				name, key, strings.Join(attrNames(name, el), ", "), strings.Join(drawing.Classes, ", "))
		case seen[key]:
			return fmt.Sprintf("<%s> has two %s", name, key)
		}
		seen[key] = true
		if kind == "class" {
			for _, c := range strings.FieldsFunc(value, func(r rune) bool { return r == ' ' }) {
				if !slices.Contains(drawing.Classes, c) {
					return fmt.Sprintf("there is no class %s. The classes are %s", c, strings.Join(drawing.Classes, ", "))
				}
			}
			continue
		}
		values := []string{value}
		if kind == "number" {
			values = strings.Split(value, "|")
		}
		for _, v := range values {
			if !drawing.Values[kind].Pattern.MatchString(v) {
				return fmt.Sprintf(`%s="%s" is not allowed. Write it like %s`, key, value, drawing.Values[kind].Like)
			}
		}
		if kind == "steps" {
			from, to, span := strings.Cut(value, "-")
			u := stepUse{line: line, attr: key, value: value}
			u.from, _ = strconv.Atoi(from)
			if u.to, _ = strconv.Atoi(to); !span {
				u.to = u.from
			}
			d.uses = append(d.uses, u)
		} else if len(values) > 1 {
			d.uses = append(d.uses, stepUse{line: line, attr: key, value: value, values: len(values)})
		}
	}
	if name == "svg" && !seen["viewBox"] {
		return msgDiagramRoot
	}
	return ""
}

// fit gives why what d says of steps does not fit n of them, "" if it does.
// n is 0 for a diagram no steps share.
func (d diagram) fit(n int) string {
	for _, u := range d.uses {
		msg := ""
		switch {
		case n == 0:
			msg = msgDiagramSteps
		case u.values > 0 && u.values != n:
			msg = fmt.Sprintf(`%s="%s" has %d values for %d steps. Give one for each`, u.attr, u.value, u.values, n)
		case u.values == 0 && (max(u.from, u.to) > n || (u.to > 0 && u.to < u.from)):
			msg = fmt.Sprintf(`%s="%s" does not fit the %d steps`, u.attr, u.value, n)
		}
		if msg != "" {
			return fmt.Sprintf("line %d of the diagram: %s", u.line, msg)
		}
	}
	return ""
}

func diagramNames() []string {
	out := []string{"svg", "g"}
	for _, n := range sortedKeys(drawing.Elements) {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func attrNames(name string, el diagramElement) []string {
	out := sortedKeys(el.Attrs)
	if name != "svg" {
		out = append(out, sortedKeys(drawing.Every)...)
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

var entities = map[string]string{"&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": `"`, "&apos;": "'"}

// unescape reads the characters a drawing's words write as entities.
func unescape(s string) (string, bool) {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '&')
		if i < 0 {
			b.WriteString(s)
			return b.String(), true
		}
		c, ok := entities[s[i:i+1+strings.IndexByte(s[i:], ';')]]
		if !ok {
			return "", false
		}
		b.WriteString(s[:i] + c)
		s = s[i+strings.IndexByte(s[i:], ';')+1:]
	}
}
