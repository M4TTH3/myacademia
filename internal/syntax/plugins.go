package syntax

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// plugin is what a call to one plugin may look like.
type plugin struct {
	forms map[Form][]string // the commands each form takes, "" for none, "*" for any
	attrs map[string]func(string) bool
	arg   bool // whether a block takes text after its braces
	usage string
	body  func(Node) string // why the body is refused, "" if it is fine
}

var plugins = map[string]plugin{
	"math": {
		forms: map[Form][]string{Inline: {"", "display"}, Fence: {""}},
		usage: "{math}`x^2` inline, {math:display}`x^2` for a display, or a ```{math} block",
		body: func(n Node) string {
			if trim(n.Body) == "" {
				return "the math is empty"
			}
			return ""
		},
	},
	"link": {
		forms: map[Form][]string{Inline: {""}},
		usage: "{link}`Note`, {link}`Note#Heading` or {link}`shown text <Note#Heading>`",
		body: func(n Node) string {
			if _, p, f := Target(n.Body); p == "" && f == "" {
				return "the link has no target. Write {link}`Note` or {link}`shown text <Note#Heading>`"
			}
			return ""
		},
	},
	"embed": {
		forms: map[Form][]string{Inline: {""}},
		attrs: map[string]func(string) bool{"width": isSize, "height": isSize},
		usage: "{embed}`deck.pdf#page=3`, {embed width=400}`diagram.png` or {embed}`alt text <diagram.png>`",
		body: func(n Node) string {
			if _, p, _ := Target(n.Body); p == "" {
				return "the embed names no file. Write {embed}`deck.pdf#page=3` or {embed}`diagram.png`"
			}
			return ""
		},
	},
	"due":   datePlugin("due"),
	"start": datePlugin("start"),
	"done":  datePlugin("done"),
	"time": {
		forms: map[Form][]string{Inline: {""}},
		usage: "{time}`16:00`",
		body: func(n Node) string {
			if !validTime(n.Body) {
				return `"` + n.Body + "\" is not a time. Write HH:MM on a 24-hour clock, such as {time}`16:00`"
			}
			return ""
		},
	},
	"callout": {
		forms: map[Form][]string{Container: {"*"}},
		attrs: map[string]func(string) bool{"fold": func(v string) bool { return v == "open" || v == "closed" }},
		arg:   true,
		usage: ":::{callout:note} Title, or :::{callout:note fold=closed} Title to fold it, ended by :::",
	},
	"schedule": {
		forms: map[Form][]string{Fence: {"list", "info"}, Container: {"course"}},
		attrs: map[string]func(string) bool{"code": isCode},
		arg:   true,
		usage: scheduleUsage,
		body:  checkSchedule,
	},
	"weight": {
		forms: map[Form][]string{Inline: {""}},
		usage: "{weight}`Assignments`, naming a row of the course's weight lines",
		body: func(n Node) string {
			if trim(n.Body) == "" {
				return "the weight names no row. Write {weight}`Assignments`"
			}
			return ""
		},
	},
}

const scheduleUsage = "a ```{schedule:list} or ```{schedule:info} block, or :::{schedule:course code=CS451} Name around a course, ended by :::"

// checkSchedule checks a schedule call's code, text after its braces and body.
func checkSchedule(n Node) string {
	if n.Command == "course" {
		if n.Attr("code") == "" {
			return "the course has no code. Write :::{schedule:course code=CS451} Data-Intensive Distributed Computing"
		}
		return ""
	}
	if n.Arg != "" {
		return fmt.Sprintf("{%s} takes nothing after the braces. Use %s", callName(n), scheduleUsage)
	}
	if len(n.Attrs) > 0 {
		return fmt.Sprintf("{%s} takes no %s. Use %s", callName(n), n.Attrs[0].Key, scheduleUsage)
	}
	if n.Command == "info" {
		_, err := ReadInfo(n.Body)
		return err
	}
	return checkList(n.Body)
}

var code = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,19}$`)

func isCode(v string) bool { return code.MatchString(v) }

func datePlugin(name string) plugin {
	return plugin{
		forms: map[Form][]string{Inline: {""}},
		usage: "{" + name + "}`2026-10-26`",
		body: func(n Node) string {
			if !ValidDate(n.Body) {
				return `"` + n.Body + "\" is not a date. Write YYYY-MM-DD, such as {" + name + "}`2026-10-26`"
			}
			return ""
		},
	}
}

// names lists the plugins.
func names() []string {
	var out []string
	for k := range plugins {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// check sets n.Err if the call is not one its plugin takes.
func check(n *Node) {
	if n.Err != "" {
		return
	}
	p, ok := plugins[n.Name]
	if !ok {
		n.Err = fmt.Sprintf("unknown plugin {%s}. The plugins are %s", n.Name, strings.Join(names(), ", "))
		return
	}
	cmds, ok := p.forms[n.Form]
	if !ok || !(slices.Contains(cmds, n.Command) || (n.Command != "" && slices.Contains(cmds, "*"))) {
		n.Err = fmt.Sprintf("{%s} is not written this way. Use %s", callName(*n), p.usage)
		return
	}
	if n.Arg != "" && !p.arg {
		n.Err = fmt.Sprintf("{%s} takes nothing after the braces. Use %s", callName(*n), p.usage)
		return
	}
	for _, a := range n.Attrs {
		ok, known := p.attrs[a.Key]
		switch {
		case !known:
			n.Err = fmt.Sprintf("{%s} takes no %s. Use %s", n.Name, a.Key, p.usage)
			return
		case !ok(a.Value):
			n.Err = fmt.Sprintf("%s=%s is not allowed. Use %s", a.Key, a.Value, p.usage)
			return
		}
	}
	if p.body != nil {
		n.Err = p.body(*n)
	}
}

var size = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)

func isSize(v string) bool { return size.MatchString(v) }

// ValidDate reports whether s is a date written YYYY-MM-DD.
func ValidDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil && len(s) == 10
}

var clockRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// validTime reports whether s is a time of day written HH:MM.
func validTime(s string) bool { return clockRE.MatchString(s) }

// Target splits a link or embed body, "Note#Heading" or
// "shown text <Note#Heading>", into its text, path and fragment.
func Target(body string) (text, path, fragment string) {
	b := trim(body)
	if strings.HasSuffix(b, ">") {
		if lt := strings.LastIndexByte(b, '<'); lt >= 0 {
			text, b = trim(b[:lt]), b[lt+1:len(b)-1]
		}
	}
	path, fragment, _ = strings.Cut(b, "#")
	return text, trim(path), trim(fragment)
}

// checkList checks a schedule:list body of "field: value" lines. It gives
// "" when the body is fine.
func checkList(body string) string {
	seen := map[string]bool{}
	for i, line := range splitLines(body) {
		if trim(line) == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		k, v = trim(k), trim(v)
		if !ok || v == "" {
			return fmt.Sprintf("line %d is not field: value", i+1)
		}
		if seen[k] {
			return fmt.Sprintf("%s is set twice", k)
		}
		seen[k] = true
		switch k {
		case "term", "course":
		case "status":
			if v != "open" && v != "done" && v != "all" {
				return "status is open, done or all"
			}
		case "from", "to":
			if !ValidDate(v) {
				return fmt.Sprintf("%s is a date, YYYY-MM-DD", k)
			}
		case "limit":
			if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 100 {
				return "limit is a number from 1 to 100"
			}
		default:
			return fmt.Sprintf("unknown field %s. The fields are term, course, status, from, to and limit", k)
		}
	}
	return ""
}

// Info is what a schedule:info block says about its course.
type Info struct {
	Links   []InfoLink
	Weights []InfoWeight
}

// InfoLink is a link line. Web is set for a web address, else Target is a
// note or file in the vault.
type InfoLink struct {
	Text, Target string
	Web          bool
}

// InfoWeight is a weight line: a row of the course's grade weights.
type InfoWeight struct{ Row, Share string }

var scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// ReadInfo reads a schedule:info body of "link: text | target" and
// "weight: row | share" lines. Its error is "" when the body is fine.
func ReadInfo(body string) (Info, string) {
	var in Info
	rows := map[string]bool{}
	for i, line := range splitLines(body) {
		if trim(line) == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		k, v = trim(k), trim(v)
		if !ok || v == "" {
			return in, fmt.Sprintf("line %d is not field: value", i+1)
		}
		a, b, ok := strings.Cut(v, "|")
		a, b = trim(a), trim(b)
		switch k {
		case "link":
			if !ok || a == "" || b == "" {
				return in, fmt.Sprintf("line %d: write link: shown text | https://example.com or a note in the vault", i+1)
			}
			web := false
			if m := scheme.FindString(b); m != "" {
				if s := strings.ToLower(m); s != "http:" && s != "https:" {
					return in, fmt.Sprintf("line %d: a link is a web address starting https:// or a note in the vault", i+1)
				}
				web = true
			}
			in.Links = append(in.Links, InfoLink{Text: a, Target: b, Web: web})
		case "weight":
			if !ok || a == "" || b == "" {
				return in, fmt.Sprintf("line %d: write weight: row | share, such as weight: Assignments | 40%%", i+1)
			}
			if rows[a] {
				return in, fmt.Sprintf("%s is a weight row twice", a)
			}
			rows[a] = true
			in.Weights = append(in.Weights, InfoWeight{Row: a, Share: b})
		default:
			return in, fmt.Sprintf("unknown field %s. The fields are link and weight", k)
		}
	}
	return in, ""
}

// Link is a link or embed in a note.
type Link struct {
	Path     string // as written, "" for a heading in the same note
	Fragment string // heading, ^block or page=N
	Embed    bool
}

// Links returns the note's valid link and embed calls.
func (d Doc) Links() []Link {
	var out []Link
	for _, n := range d.Nodes {
		if n.Err != "" || (n.Name != "link" && n.Name != "embed") {
			continue
		}
		_, p, f := Target(n.Body)
		out = append(out, Link{Path: p, Fragment: f, Embed: n.Name == "embed"})
	}
	return out
}

// codeSpan wraps s in backticks, enough of them that none inside close it.
func codeSpan(s string) string {
	longest, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	tick := strings.Repeat("`", longest+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") || (len(s) > 1 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "") {
		s = " " + s + " "
	}
	return tick + s + tick
}

// Write gives the inline call for a header and body, such as
// {due}`2026-10-26` for ("due", "2026-10-26").
func Write(header, body string) string {
	return "{" + header + "}" + codeSpan(body)
}

var embedSize = regexp.MustCompile(`^(\d+)(?:x(\d+))?$`)

// wikiCall writes the inside of an Obsidian [[link]] or ![[embed]] as a
// call's header and body.
func wikiCall(inner string, embed bool) (header, body string) {
	target, fragment, alias := splitWiki(inner)
	body = target
	if fragment != "" {
		body += "#" + fragment
	}
	header = "link"
	if embed {
		header = "embed"
		if m := embedSize.FindStringSubmatch(alias); m != nil {
			header += " width=" + m[1]
			if m[2] != "" {
				header += " height=" + m[2]
			}
			alias = ""
		}
	}
	if alias != "" {
		body = alias + " <" + body + ">"
	}
	return header, body
}

func linkCall(inner string) string  { return Write(wikiCall(inner, false)) }
func embedCall(inner string) string { return Write(wikiCall(inner, true)) }

// calloutKind is an Obsidian callout type as a callout command.
func calloutKind(s string) string {
	k := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return '-'
	}, s)
	if !word.MatchString(k) {
		return "note"
	}
	return k
}

// calloutOpen writes the opening line of a callout from Obsidian's head,
// split by calloutRE.
func calloutOpen(m []string, colons int) string {
	h := "callout:" + calloutKind(m[1])
	switch m[2] {
	case "-":
		h += " fold=closed"
	case "+":
		h += " fold=open"
	}
	s := strings.Repeat(":", colons) + "{" + h + "}"
	if t := trim(m[3]); t != "" {
		s += " " + t
	}
	return s
}
