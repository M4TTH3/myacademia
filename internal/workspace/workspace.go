// Package workspace keeps the web app's tabs and panes: one workspace for
// when no learning session is entered, and one per session. They live in
// the database, not the vault, so reading never makes history.
package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"path"
	"sync"

	"myacademia/internal/sessions"
	"myacademia/internal/vault"
)

// Limits on what a workspace holds.
const (
	MaxTabs  = 40
	maxLine  = 10_000_000
	maxPage  = 1_000_000
	maxBytes = 64 << 10
)

// Spot is where someone was in a file: a note's source line, a PDF's page,
// or, for anything else, how far down it was scrolled (0 to 1).
type Spot struct {
	Line int     `json:"line,omitempty"`
	Page int     `json:"page,omitempty"`
	Frac float64 `json:"frac,omitempty"`
}

// Place is a file and a spot in it.
type Place struct {
	Path string `json:"path"`
	Spot
}

// Workspace is the tabs, in order, and what each pane shows. Main is nil
// for the workspace's home page, Side nil when the view is not split.
type Workspace struct {
	Tabs []Place `json:"tabs"`
	Main *Place  `json:"main"`
	Side *Place  `json:"side"`
}

// Errors.
var (
	ErrInvalid = errors.New("invalid workspace")
	ErrStale   = errors.New("the workspace changed since the version sent")
)

// Store keeps workspaces in the database.
type Store struct {
	db  *sql.DB
	log *slog.Logger
	mu  sync.Mutex
	// renamed maps a session's old ids to its id now, for saves sent before
	// the app heard of a rename. It forgets after maxRenamed.
	renamed map[string]string
}

const maxRenamed = 64

// NewStore returns a store on db.
func NewStore(db *sql.DB, log *slog.Logger) *Store {
	return &Store{db: db, log: log}
}

// Valid checks a workspace sent by a client and tidies it: tab paths must
// be vault paths and appear once.
func (w *Workspace) Valid() error {
	if len(w.Tabs) > MaxTabs {
		return fmt.Errorf("%w: at most %d tabs", ErrInvalid, MaxTabs)
	}
	seen := map[string]bool{}
	for i := range w.Tabs {
		if err := w.Tabs[i].valid(); err != nil {
			return err
		}
		if seen[w.Tabs[i].Path] {
			return fmt.Errorf("%w: %q is in two tabs", ErrInvalid, w.Tabs[i].Path)
		}
		seen[w.Tabs[i].Path] = true
	}
	for _, p := range []*Place{w.Main, w.Side} {
		if p != nil {
			if err := p.valid(); err != nil {
				return err
			}
		}
	}
	if w.Tabs == nil {
		w.Tabs = []Place{}
	}
	return nil
}

func (p *Place) valid() error {
	clean, err := vault.Clean(p.Path)
	if err != nil || clean == "" || clean != p.Path {
		return fmt.Errorf("%w: %q is not a vault path", ErrInvalid, p.Path)
	}
	s := p.Spot
	if s.Line < 0 || s.Line > maxLine || s.Page < 0 || s.Page > maxPage || math.IsNaN(s.Frac) || s.Frac < 0 || s.Frac > 1 {
		return fmt.Errorf("%w: a spot in %q is out of range", ErrInvalid, p.Path)
	}
	return nil
}

// Get returns a workspace and its version. One never saved is empty, at
// version 0.
func (s *Store) Get(ctx context.Context, session string) (Workspace, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(ctx, s.db, session)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) get(ctx context.Context, q querier, session string) (Workspace, int64, error) {
	var data string
	var version int64
	err := q.QueryRowContext(ctx, `SELECT data, version FROM workspaces WHERE session = ?`, session).Scan(&data, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{Tabs: []Place{}}, 0, nil
	}
	if err != nil {
		return Workspace{}, 0, err
	}
	var w Workspace
	if err := json.Unmarshal([]byte(data), &w); err != nil || w.Valid() != nil {
		// A row this code wrote always parses. Start again rather than fail.
		s.log.Error("a saved workspace could not be read", "session", session)
		return Workspace{Tabs: []Place{}}, version, nil
	}
	return w, version, nil
}

// Put saves a workspace over version base and returns its new version. It
// returns ErrStale when the saved one has moved on.
func (s *Store) Put(ctx context.Context, session string, base int64, w Workspace) (int64, error) {
	if err := w.Valid(); err != nil {
		return 0, err
	}
	b, err := json.Marshal(w)
	if err != nil {
		return 0, err
	}
	if len(b) > maxBytes {
		return 0, fmt.Errorf("%w: too large", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Version 0 is a workspace never saved: there may be no row yet.
	var res sql.Result
	if base == 0 {
		res, err = s.db.ExecContext(ctx, `INSERT INTO workspaces (session, data, version) VALUES (?, ?, 1)
			ON CONFLICT (session) DO UPDATE SET data = excluded.data, version = 1 WHERE workspaces.version = 0`, session, string(b))
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE workspaces SET data = ?, version = version + 1 WHERE session = ? AND version = ?`,
			string(b), session, base)
	}
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n == 0 {
		return 0, ErrStale
	}
	return base + 1, nil
}

// Current names the entered session, "" for none.
func (s *Store) Current(ctx context.Context) (string, error) {
	var session string
	err := s.db.QueryRowContext(ctx, `SELECT session FROM workspaces WHERE current = 1`).Scan(&session)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return session, err
}

// Enter makes a session's workspace the current one, "" for none.
func (s *Store) Enter(ctx context.Context, session string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET current = 0 WHERE current = 1`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO workspaces (session, data, version, current) VALUES (?, '{"tabs":[],"main":null,"side":null}', 0, 1)
		ON CONFLICT (session) DO UPDATE SET current = 1`, session); err != nil {
		return err
	}
	return tx.Commit()
}

// Renamed is the id a session renamed from id has now, or "".
func (s *Store) Renamed(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renamed[id]
}

// Names is every id the session with id has had: the one it has now first.
func (s *Store) Names(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if to, ok := s.renamed[id]; ok {
		id = to
	}
	names := []string{id}
	for from, to := range s.renamed {
		if to == id {
			names = append(names, from)
		}
	}
	return names
}

// forget drops what is known of id's names: another session has it now.
func (s *Store) forget(id string) {
	delete(s.renamed, id)
	for from, to := range s.renamed {
		if to == id {
			delete(s.renamed, from)
		}
	}
}

// Apply follows moves in the vault: tabs and panes keep pointing at files
// that moved, and a session's workspace follows its folder. A deleted file
// stays where it was, so its tab shows it is gone, and comes back if the
// file is restored. It is a vault observer, so it only touches the database.
func (s *Store) Apply(ctx context.Context, c vault.Change) {
	var err error
	switch {
	case c.Op == vault.OpMove && c.To != "":
		err = s.follow(ctx, c.Path, c.To)
	case c.Op == vault.OpCreate && vault.Parent(vault.Parent(c.Path)) == sessions.Dir && path.Base(c.Path) == sessions.MetaFile:
		err = s.reset(ctx, path.Base(vault.Parent(c.Path)))
	}
	if err != nil {
		s.log.Error("follow the vault in the workspaces", "op", string(c.Op), "err", err.Error())
	}
}

// reset empties a new session's workspace, left by one deleted earlier
// under the same id.
func (s *Store) reset(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forget(id)
	_, err := s.db.ExecContext(ctx, `UPDATE workspaces SET data = '{"tabs":[],"main":null,"side":null}', version = version + 1 WHERE session = ?`, id)
	return err
}

func (s *Store) follow(ctx context.Context, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT session FROM workspaces`)
	if err != nil {
		return err
	}
	var all []string
	for rows.Next() {
		var session string
		if err := rows.Scan(&session); err != nil {
			rows.Close()
			return err
		}
		all = append(all, session)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, session := range all {
		w, version, err := s.get(ctx, tx, session)
		if err != nil {
			return err
		}
		if !w.Follow(from, to) {
			continue
		}
		b, err := json.Marshal(w)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET data = ?, version = ? WHERE session = ?`, string(b), version+1, session); err != nil {
			return err
		}
	}
	// A session renamed within Sessions/ keeps its workspace. A stale row
	// under the new name, from a session deleted earlier, gives way.
	if vault.Parent(from) == sessions.Dir && vault.Parent(to) == sessions.Dir {
		oldID, newID := from[len(sessions.Dir)+1:], to[len(sessions.Dir)+1:]
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM workspaces WHERE session = ?`, oldID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM workspaces WHERE session = ?`, newID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET session = ?, version = version + 1 WHERE session = ?`, newID, oldID); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			if len(s.renamed) >= maxRenamed {
				clear(s.renamed)
			}
			if s.renamed == nil {
				s.renamed = map[string]string{}
			}
			s.forget(newID)
			for from, to := range s.renamed {
				if to == oldID {
					s.renamed[from] = newID
				}
			}
			s.renamed[oldID] = newID
			return nil
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// A folder moved in from elsewhere, such as the trash, takes over a name.
	if vault.Parent(to) == sessions.Dir {
		s.forget(to[len(sessions.Dir)+1:])
	}
	return nil
}

// Follow rewrites paths for a move of from (a file or a folder) to to, and
// reports whether anything changed. A tab that would repeat another goes.
func (w *Workspace) Follow(from, to string) bool {
	moved := func(p string) (string, bool) {
		if vault.Within(p, from) {
			return to + p[len(from):], true
		}
		return p, false
	}
	changed := false
	seen := map[string]bool{}
	tabs := w.Tabs[:0]
	for _, t := range w.Tabs {
		if p, ok := moved(t.Path); ok {
			t.Path, changed = p, true
		}
		if seen[t.Path] {
			changed = true
			continue
		}
		seen[t.Path] = true
		tabs = append(tabs, t)
	}
	w.Tabs = tabs
	for _, p := range []*Place{w.Main, w.Side} {
		if p == nil {
			continue
		}
		if np, ok := moved(p.Path); ok {
			p.Path, changed = np, true
		}
	}
	return changed
}
