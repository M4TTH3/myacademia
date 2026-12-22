package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"myacademia/internal/auth"
	"myacademia/internal/syntax"
	"myacademia/internal/vault"
)

// The syntax check. A note a key writes, over MCP or HTTP, may not add
// syntax problems. Saves from the web app are never refused, and a restore
// puts a version back as it was.

// maxKeyNote is the largest note a key may write. The check parses it,
// which takes many times its size in memory.
const maxKeyNote = 1 << 20

// checking caps how many notes are parsed for the check at once.
var checking = make(chan struct{}, 2)

// refusal is a write the check refused.
type refusal struct {
	status int
	code   string
	msg    string
}

func (e *refusal) Error() string { return e.code + ": " + e.msg }

var (
	errNoteTooLarge = &refusal{http.StatusRequestEntityTooLarge, "too_large", "a note written with a key is at most 1 MiB. Split it into several notes"}
	errFolderNote   = &refusal{http.StatusBadRequest, "bad_request", "a folder cannot take a note's name. Leave off .md"}
)

// maxProblemsShown caps the problems a refusal lists.
const maxProblemsShown = 10

// checkSyntax refuses text when it has syntax problems old did not. A text
// over maxKeyNote is refused unread. An old one over it counts as having
// none.
func checkSyntax(old, text string) error {
	if len(text) > maxKeyNote {
		return errNoteTooLarge
	}
	checking <- struct{}{}
	defer func() { <-checking }()
	had := map[syntax.Problem]int{}
	if len(old) <= maxKeyNote {
		for _, p := range syntax.Parse(old).Problems {
			had[syntax.Problem{Text: p.Text, Msg: p.Msg}]++
		}
	}
	var added []syntax.Problem
	for _, p := range syntax.Parse(text).Problems {
		k := syntax.Problem{Text: p.Text, Msg: p.Msg}
		if had[k] > 0 {
			had[k]--
			continue
		}
		added = append(added, p)
	}
	if len(added) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "nothing was written. The note has %d new syntax problem", len(added))
	if len(added) > 1 {
		b.WriteByte('s')
	}
	b.WriteString(". Fix them, then write again (the using-the-vault skill describes the syntax):")
	for i, p := range added {
		if i == maxProblemsShown {
			fmt.Fprintf(&b, "\n... and %d more", len(added)-i)
			break
		}
		fmt.Fprintf(&b, "\nline %d, at %q: %s", p.Line, p.Text, p.Msg)
	}
	return &refusal{http.StatusBadRequest, "bad_syntax", b.String()}
}

// checkNote checks text written to the note p over the version base names,
// "" for a new file. A file not at base now is a conflict: it could change
// back to base before the write, which would then land unchecked.
func (s *Server) checkNote(p, base, text string) error {
	old := ""
	if base != "" {
		data, hash, err := s.readAll(p, maxToolText)
		switch {
		case errors.Is(err, vault.ErrNotFound):
			return &vault.ConflictError{Reason: "missing"}
		case errors.Is(err, errTooBigForTool):
			// Every problem counts as new. The write lands only over base.
		case err != nil:
			return err
		case !vault.SameHash(base, hash):
			return &vault.ConflictError{Current: hash, Reason: "changed"}
		default:
			old = string(data)
		}
	}
	return checkSyntax(old, text)
}

// checkMove checks a move that makes a file a note as a note written new,
// and returns the base the move must land over.
func (s *Server) checkMove(from, to, base string) (string, error) {
	f, err := vault.Clean(from)
	if err != nil || vault.KindOf(to) != vault.KindMarkdown || vault.KindOf(f) == vault.KindMarkdown {
		return base, nil
	}
	data, hash, err := s.readAll(f, maxToolText)
	switch {
	case errors.Is(err, vault.ErrIsFolder):
		return "", errFolderNote
	case errors.Is(err, errTooBigForTool):
		return "", errNoteTooLarge
	case err != nil:
		return "", err
	case base != "" && !vault.SameHash(base, hash):
		return "", &vault.ConflictError{Current: hash, Reason: "changed"}
	}
	return hash, checkSyntax("", string(data))
}

// byKey reports whether r is from an API or upload key, whose notes are checked.
func byKey(r *http.Request) bool {
	p, _ := auth.PrincipalFrom(r.Context())
	return p.Via == auth.ViaKey
}

// noteError answers an HTTP write that was refused or failed.
func (s *Server) noteError(w http.ResponseWriter, r *http.Request, what string, err error) {
	if e, ok := errors.AsType[*refusal](err); ok {
		writeJSON(w, e.status, problem{Error: e.msg, Code: e.code})
		return
	}
	s.vaultError(w, r, what, err)
}

// toolNoteError is noteError for an MCP tool.
func (s *Server) toolNoteError(tool string, err error) error {
	if e, ok := errors.AsType[*refusal](err); ok {
		return e
	}
	return s.toolError(tool, err)
}
