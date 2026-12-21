package schedule

import (
	"regexp"
	"strings"

	"myacademia/internal/syntax"
)

// The calls on a task line, in the order they are written.
type fieldKind int

const (
	fieldStart fieldKind = iota + 1
	fieldDue
	fieldTime
	fieldWeight
	fieldDone
)

var kindOf = map[string]fieldKind{"start": fieldStart, "due": fieldDue, "time": fieldTime, "weight": fieldWeight, "done": fieldDone}

// nameOf is the plugin a kind is written with.
var nameOf = map[fieldKind]string{fieldStart: "start", fieldDue: "due", fieldTime: "time", fieldWeight: "weight", fieldDone: "done"}

// field is one call in a task's description.
type field struct {
	kind       fieldKind
	start, end int // the call as written
	value      string
}

type fields []field

// scanFields finds the date, time and weight calls in a description. A call its
// plugin refuses, such as {due}`2026-13-45`, stays part of the title.
func scanFields(d string) fields {
	var out fields
	for _, c := range syntax.Calls(d) {
		if k := kindOf[c.Name]; k != 0 && c.Err == "" {
			out = append(out, field{kind: k, start: c.Start, end: c.End, value: syntax.Trim(c.Body)})
		}
	}
	return out
}

// write is the call for a field.
func write(kind fieldKind, value string) string { return syntax.Write(nameOf[kind], value) }

var timeAt = regexp.MustCompile(`^(\d{1,2}):(\d{2})(?:[ \t]?([aApP][mM]))?$`)

// title is the description without its fields, spaces collapsed.
func (fs fields) title(d string) string {
	var b strings.Builder
	at := 0
	for _, f := range fs {
		b.WriteString(d[at:f.start])
		b.WriteByte(' ')
		at = f.end
	}
	b.WriteString(d[at:])
	return strings.Join(strings.Fields(b.String()), " ")
}

func (fs fields) find(kinds ...fieldKind) (field, bool) {
	for _, f := range fs {
		for _, k := range kinds {
			if f.kind == k {
				return f, true
			}
		}
	}
	return field{}, false
}

// ParseTime normalizes a time of day such as "19:00" or "7:00 pm" to "19:00".
func ParseTime(s string) (string, bool) {
	m := timeAt.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	return syntax.Clock(m[1], m[2], m[3])
}
