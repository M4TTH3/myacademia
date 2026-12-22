// Package history keeps the vault's history in a non-colocated jj
// repository, committed on a timer and on demand, with messages that say who
// changed what. History is never rewritten: a restore is a new change.
package history

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"myacademia/internal/vault"
)

// History ties the jj repository to the vault and the change journal.
type History struct {
	repo *Repo
	db   *sql.DB
	v    *vault.Vault
	log  *slog.Logger

	sessionOf   func(ctx context.Context, actor string) string
	keepsItself func(path string) bool
	mirror      *Mirror
	big         string // the files over the size limit last left out, to log a change once
}

// NameSessions makes commit messages name the session each change was made
// in. f runs inside a vault observer, so it must not touch the vault.
func (h *History) NameSessions(f func(ctx context.Context, actor string) string) {
	h.sessionOf = f
}

// New returns the history of v, journalling changes in db.
func New(repo *Repo, db *sql.DB, v *vault.Vault, log *slog.Logger) *History {
	return &History{repo: repo, db: db, v: v, log: log}
}

// Repo is the underlying jj repository.
func (h *History) Repo() *Repo { return h.repo }

// Push makes each new commit start a push to m. Call it before any commit.
func (h *History) Push(m *Mirror) { h.mirror = m }

// Mirror is where commits are pushed, or nil.
func (h *History) Mirror() *Mirror { return h.mirror }

// logBig warns when the files left out of commits for their size change.
// It runs under the vault lock.
func (h *History) logBig(big []string) {
	key := strings.Join(big, "\n")
	if key == h.big {
		return
	}
	h.big = key
	if len(big) > 0 {
		h.log.Warn("files over the size limit are left out of the history until they shrink",
			"files", len(big), "paths", strings.Join(big[:min(len(big), 20)], ", "))
	}
}

// KeepsItself sets which files the server rewrites as others are used.
// Edits to them are left out of commit messages and the change log.
func (h *History) KeepsItself(is func(path string) bool) { h.keepsItself = is }

func (h *History) bookkeeping(op, path string) bool {
	return op == string(vault.OpWrite) && h.keepsItself != nil && h.keepsItself(path)
}

// Record notes a change for the next commit message. It is a vault observer.
func (h *History) Record(ctx context.Context, c vault.Change) {
	actor := c.Actor
	if h.sessionOf != nil {
		if name := h.sessionOf(ctx, actor); name != "" {
			actor += " (session " + name + ")"
		}
	}
	now := time.Now().UnixMilli()
	_, err := h.db.ExecContext(ctx,
		`INSERT INTO vault_changes (at, actor, op, path, dest, note) VALUES (?, ?, ?, ?, ?, ?)`,
		now, actor, string(c.Op), c.Path, c.To, c.Note)
	if err == nil && !h.bookkeeping(string(c.Op), c.Path) {
		err = h.logChange(ctx, now, c.Actor, string(c.Op), c.Path, c.To)
	}
	if err != nil {
		h.log.Error("record vault change", "err", err.Error())
	}
}

// Commit commits the vault if anything changed and returns the commit's id,
// or "". A non-empty title replaces the message's first line. Changes wait
// under the vault lock meanwhile, so the message matches the commit.
func (h *History) Commit(ctx context.Context, title string) (string, error) {
	var id string
	err := h.v.Exclusive(func() error {
		recs, maxID, err := h.pending(ctx)
		if err != nil {
			return err
		}
		var outside, big []string
		id, big, err = h.repo.commit(ctx, func(changed, big []string) string {
			// A file left out for its size is not named, though a write made it.
			// jj leaves out a new one itself, so it is not in big.
			kept := slices.DeleteFunc(slices.Clone(recs), func(r record) bool {
				return slices.Contains(big, r.path) || h.repo.tooBig(r.path)
			})
			outside = uncovered(changed, kept)
			return message(title, kept, outside, h.bookkeeping)
		})
		h.logBig(big)
		if err != nil {
			return err
		}
		if id != "" {
			h.logOutside(ctx, outside)
			if h.mirror != nil {
				h.mirror.Kick()
			}
		}
		if maxID == 0 {
			return nil
		}
		// Committed, or written and put back. Either way they are accounted for.
		_, err = h.db.ExecContext(ctx, `DELETE FROM vault_changes WHERE id <= ?`, maxID)
		return err
	})
	return id, err
}

type record struct {
	actor, op, path, dest, note string
}

func (h *History) pending(ctx context.Context) ([]record, int64, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, actor, op, path, dest, note FROM vault_changes ORDER BY id`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var recs []record
	var maxID int64
	for rows.Next() {
		var r record
		if err := rows.Scan(&maxID, &r.actor, &r.op, &r.path, &r.dest, &r.note); err != nil {
			return nil, 0, err
		}
		recs = append(recs, r)
	}
	return recs, maxID, rows.Err()
}

// maxMessageLines caps the list of changes in one commit message.
const maxMessageLines = 60

// outsideActor stands for changes jj saw that no API call recorded.
const outsideActor = "outside the app"

// message builds a commit message:
//
//	Sync: web, key:claude (session Graph theory)
//
//	web: edited Fall 2026/CS451/Q&A.md
//	key:claude (session Graph theory): created Fall 2026/CS451/Rewritten notes/06 - Trees.md
//	outside the app: changed Fall 2026/Schedule.md
//
// title, if set, replaces the first line. Repeated changes are listed once.
// outside are the paths jj saw change that no record covers. Bookkeeping is
// not listed, though its actor is.
func message(title string, recs []record, outside []string, bookkeeping func(op, path string) bool) string {
	var lines, actors []string
	seen := map[string]bool{}
	for _, r := range recs {
		l := r.actor + ": " + describe(r)
		if !seen[l] && !bookkeeping(r.op, r.path) {
			seen[l] = true
			lines = append(lines, l)
		}
		if !slices.Contains(actors, r.actor) {
			actors = append(actors, r.actor)
		}
	}
	for _, p := range outside {
		lines = append(lines, outsideActor+": changed "+p)
	}
	if len(outside) > 0 {
		actors = append(actors, outsideActor)
	}
	if title == "" {
		title = "Sync: " + strings.Join(actors, ", ")
		if len(actors) == 0 {
			title = "Sync"
		}
	}
	if len(lines) > maxMessageLines {
		more := len(lines) - maxMessageLines
		lines = append(lines[:maxMessageLines], fmt.Sprintf("… and %d more", more))
	}
	if len(lines) == 0 {
		return title + "\n"
	}
	return title + "\n\n" + strings.Join(lines, "\n") + "\n"
}

func describe(r record) string {
	switch vault.Op(r.op) {
	case vault.OpCreate:
		return "created " + r.path
	case vault.OpWrite:
		return "edited " + r.path
	case vault.OpRestore:
		return "restored " + r.path + " to version " + r.note
	case vault.OpMkdir:
		return "created folder " + r.path
	case vault.OpMove:
		return "moved " + r.path + " to " + r.dest
	case vault.OpDelete:
		if r.dest == "" {
			return "deleted " + r.path + " for good"
		}
		return "moved " + r.path + " to the trash"
	}
	return r.op + " " + r.path
}

// Change is one thing done to a file, as a commit message tells it.
type Change struct {
	Actor string `json:"actor"`
	Did   string `json:"did"` // created, edited, restored, moved, changed or deleted
}

var changeRE = regexp.MustCompile(`^(.+?): (created|edited|restored|moved|changed|deleted) (.+)$`)

// Said reads back what v's message says: the user's words for it, "" for an
// automatic commit, and what was done to the file.
func (v Version) Said() (title string, changes []Change) {
	title, rest, _ := strings.Cut(v.Message, "\n")
	if title == "Sync" || strings.HasPrefix(title, "Sync: ") {
		title = ""
	}
	changes = []Change{}
	for l := range strings.Lines(rest) {
		m := changeRE.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil || !tells(m[2], m[3], v.Path) {
			continue
		}
		if c := (Change{m[1], m[2]}); !slices.Contains(changes, c) {
			changes = append(changes, c)
		}
	}
	return title, changes
}

// tells reports whether what describe wrote after the verb did covers p.
func tells(did, what, p string) bool {
	switch did {
	case "moved":
		if src, ok := strings.CutSuffix(what, " to the trash"); ok && vault.Within(p, src) {
			return true
		}
		// Names may hold " to " themselves.
		for i := range what {
			if to, ok := strings.CutPrefix(what[i:], " to "); ok && to != "" && i > 0 && (vault.Within(p, what[:i]) || vault.Within(p, to)) {
				return true
			}
		}
		return false
	case "restored":
		if i := strings.LastIndex(what, " to version "); i > 0 {
			what = what[:i]
		}
	case "deleted":
		return vault.Within(p, strings.TrimSuffix(what, " for good"))
	}
	return p == what
}

// uncovered are the paths in changed that no recorded change explains.
func uncovered(changed []string, recs []record) []string {
	var out []string
	for _, p := range changed {
		if !covered(p, recs) {
			out = append(out, p)
		}
	}
	return out
}

// covered reports whether a recorded change explains a path jj saw change.
// Folder moves and deletes cover everything under them.
func covered(p string, recs []record) bool {
	for _, r := range recs {
		if vault.Within(p, r.path) || (r.dest != "" && vault.Within(p, r.dest)) {
			return true
		}
	}
	return false
}
