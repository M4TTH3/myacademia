// Package history keeps the vault's history in a non-colocated jj
// repository, committed on a timer and on demand, with messages that say who
// changed what. History is never rewritten: a restore is a new change.
package history

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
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

	sessionOf func(ctx context.Context, actor string) string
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

// Record notes a change for the next commit message. It is a vault observer.
func (h *History) Record(ctx context.Context, c vault.Change) {
	actor := c.Actor
	if h.sessionOf != nil {
		if name := h.sessionOf(ctx, actor); name != "" {
			actor += " (session " + name + ")"
		}
	}
	_, err := h.db.ExecContext(ctx,
		`INSERT INTO vault_changes (at, actor, op, path, dest, note) VALUES (?, ?, ?, ?, ?, ?)`,
		time.Now().UnixMilli(), actor, string(c.Op), c.Path, c.To, c.Note)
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
		id, err = h.repo.commit(ctx, func(changed []string) string {
			return message(title, recs, changed)
		})
		if err != nil {
			return err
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
func message(title string, recs []record, changed []string) string {
	var lines, actors []string
	seen := map[string]bool{}
	for _, r := range recs {
		l := r.actor + ": " + describe(r)
		if !seen[l] {
			seen[l] = true
			lines = append(lines, l)
		}
		if !slices.Contains(actors, r.actor) {
			actors = append(actors, r.actor)
		}
	}
	outside := 0
	for _, p := range changed {
		if !covered(p, recs) {
			lines = append(lines, outsideActor+": changed "+p)
			outside++
		}
	}
	if outside > 0 {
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
