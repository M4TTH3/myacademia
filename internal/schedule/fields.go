package schedule

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The emoji fields of an Obsidian Tasks line, plus ⏰ for a time of day.
type fieldKind int

const (
	fieldDue fieldKind = iota + 1
	fieldScheduled
	fieldStart
	fieldDone
	fieldCreated
	fieldCancelled
	fieldTime
	fieldRecur
	fieldID
	fieldDepends
	fieldPriority
)

var markers = []struct {
	emoji string
	kind  fieldKind
}{
	{"📅", fieldDue}, {"📆", fieldDue}, {"🗓", fieldDue},
	{"⏳", fieldScheduled}, {"🛫", fieldStart}, {"✅", fieldDone},
	{"➕", fieldCreated}, {"❌", fieldCancelled}, {"⏰", fieldTime},
	{"🔁", fieldRecur}, {"🆔", fieldID}, {"⛔", fieldDepends},
	{"⏫", fieldPriority}, {"🔼", fieldPriority}, {"🔽", fieldPriority}, {"🔺", fieldPriority}, {"⏬", fieldPriority},
}

// emojiOf is the marker written for a kind.
var emojiOf = map[fieldKind]string{fieldDue: "📅", fieldStart: "🛫", fieldDone: "✅", fieldTime: "⏰"}

// field is one emoji field in a task's description.
type field struct {
	kind         fieldKind
	start, end   int // the token, emoji through value
	vstart, vend int // the value as written
	value        string
}

type fields []field

var (
	dateAt = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	timeAt = regexp.MustCompile(`^(\d{1,2}):(\d{2})(?:[ \t]?([aApP][mM]))?\b`)
	idAt   = regexp.MustCompile(`^[A-Za-z0-9_-]+`)
	depsAt = regexp.MustCompile(`^[A-Za-z0-9_,-]+`)
)

// markerAt returns the marker at the start of s and its length with any
// variation selector.
func markerAt(s string) (fieldKind, int) {
	for _, m := range markers {
		if strings.HasPrefix(s, m.emoji) {
			n := len(m.emoji)
			if strings.HasPrefix(s[n:], "\uFE0F") {
				n += len("\uFE0F")
			}
			return m.kind, n
		}
	}
	return 0, 0
}

// scanFields finds the emoji fields in a description. A marker without a
// valid value stays part of the title.
func scanFields(d string) fields {
	var out fields
	for i := 0; i < len(d); {
		kind, n := markerAt(d[i:])
		if kind == 0 {
			i++
			continue
		}
		j := i + n
		for j < len(d) && (d[j] == ' ' || d[j] == '\t') {
			j++
		}
		f := field{kind: kind, start: i, vstart: j, vend: j}
		ok := true
		switch kind {
		case fieldDue, fieldScheduled, fieldStart, fieldDone, fieldCreated, fieldCancelled:
			ok = dateAt.MatchString(d[j:]) && ValidDate(d[j:j+10])
			if ok {
				f.vend, f.value = j+10, d[j:j+10]
			}
		case fieldTime:
			m := timeAt.FindStringSubmatch(d[j:])
			ok = m != nil
			if ok {
				f.vend = j + len(m[0])
				f.value, ok = normTime(m[1], m[2]+" "+m[3], m[3] != "")
			}
		case fieldRecur:
			k := j
			for k < len(d) {
				if kk, _ := markerAt(d[k:]); kk != 0 {
					break
				}
				k++
			}
			f.vend = j + len(strings.TrimRight(d[j:k], " \t"))
			f.value = d[j:f.vend]
			ok = f.value != ""
		case fieldID, fieldDepends:
			re := idAt
			if kind == fieldDepends {
				re = depsAt
			}
			loc := re.FindStringIndex(d[j:])
			ok = loc != nil
			if ok {
				f.vend, f.value = j+loc[1], d[j:j+loc[1]]
			}
		case fieldPriority:
			f.vstart, f.vend = i+n, i+n
		}
		if !ok {
			i += n
			continue
		}
		f.end = f.vend
		out = append(out, f)
		i = f.end
	}
	return out
}

// normTime turns "19:00", "7:00 pm" or "7:00pm" into "19:00".
func normTime(h, rest string, ampm bool) (string, bool) {
	mm, suffix, _ := strings.Cut(rest, " ")
	hour, err1 := strconv.Atoi(h)
	min, err2 := strconv.Atoi(mm)
	if err1 != nil || err2 != nil || min > 59 {
		return "", false
	}
	if ampm {
		if hour < 1 || hour > 12 {
			return "", false
		}
		pm := strings.EqualFold(suffix, "pm")
		hour %= 12
		if pm {
			hour += 12
		}
	} else if hour > 23 {
		return "", false
	}
	return fmt.Sprintf("%02d:%02d", hour, min), true
}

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
	s = strings.TrimSpace(s)
	m := timeAt.FindStringSubmatch(s)
	if m == nil || len(m[0]) != len(s) {
		return "", false
	}
	return normTime(m[1], m[2]+" "+m[3], m[3] != "")
}
