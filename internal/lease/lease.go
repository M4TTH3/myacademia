// Package lease holds short, renewable edit leases on vault files. While an
// actor holds one, changes to the file by any other actor are refused as
// busy. Leases live in SQLite and expire unless renewed.
package lease

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// DefaultTTL is how long a lease lasts unless renewed.
const DefaultTTL = 2 * time.Minute

// Lease is one held lease.
type Lease struct {
	Path      string
	Holder    string // actor: "web" or "key:<name>"
	ExpiresAt time.Time
}

// BusyError means another actor holds a lease on the file.
type BusyError struct {
	Path      string
	Holder    string
	ExpiresAt time.Time
}

func (e *BusyError) Error() string { return "file is being edited" }

// Store keeps leases in the leases table.
type Store struct {
	db  *sql.DB
	ttl time.Duration
	now func() time.Time
}

// New returns a lease store whose leases last ttl.
func New(db *sql.DB, ttl time.Duration) *Store {
	return &Store{db: db, ttl: ttl, now: time.Now}
}

// TTL is how long a lease lasts.
func (s *Store) TTL() time.Duration { return s.ttl }

// Acquire takes or renews the lease on path for holder. It fails with a
// *BusyError if another holder has an unexpired lease on it.
func (s *Store) Acquire(ctx context.Context, path, holder string) (Lease, error) {
	now := s.now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Lease{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM leases WHERE expires_at <= ?`, now.UnixMilli()); err != nil {
		return Lease{}, err
	}
	var cur Lease
	var exp int64
	err = tx.QueryRowContext(ctx, `SELECT holder, expires_at FROM leases WHERE path = ?`, path).Scan(&cur.Holder, &exp)
	switch {
	case err == nil && cur.Holder != holder:
		return Lease{}, &BusyError{Path: path, Holder: cur.Holder, ExpiresAt: time.UnixMilli(exp).UTC()}
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return Lease{}, err
	}
	l := Lease{Path: path, Holder: holder, ExpiresAt: time.UnixMilli(now.Add(s.ttl).UnixMilli()).UTC()}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO leases (path, holder, expires_at) VALUES (?, ?, ?)
		 ON CONFLICT (path) DO UPDATE SET holder = excluded.holder, expires_at = excluded.expires_at`,
		path, holder, l.ExpiresAt.UnixMilli())
	if err != nil {
		return Lease{}, err
	}
	return l, tx.Commit()
}

// Release gives up holder's lease on path. Someone else's lease is a
// *BusyError, no lease at all is fine.
func (s *Store) Release(ctx context.Context, path, holder string) error {
	l, ok, err := s.Get(ctx, path)
	if err != nil {
		return err
	}
	if ok && l.Holder != holder {
		return &BusyError{Path: path, Holder: l.Holder, ExpiresAt: l.ExpiresAt}
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM leases WHERE path = ? AND holder = ?`, path, holder)
	return err
}

// Get returns the unexpired lease on path, if any.
func (s *Store) Get(ctx context.Context, path string) (Lease, bool, error) {
	var l Lease
	var exp int64
	err := s.db.QueryRowContext(ctx,
		`SELECT holder, expires_at FROM leases WHERE path = ? AND expires_at > ?`,
		path, s.now().UnixMilli()).Scan(&l.Holder, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return Lease{}, false, nil
	}
	if err != nil {
		return Lease{}, false, err
	}
	l.Path, l.ExpiresAt = path, time.UnixMilli(exp).UTC()
	return l, true, nil
}

// Check returns a *BusyError if any of paths, or anything under them, is
// leased by an actor other than actor.
func (s *Store) Check(ctx context.Context, actor string, paths ...string) error {
	now := s.now().UnixMilli()
	for _, p := range paths {
		var l BusyError
		var exp int64
		// "0" sorts right after "/", so the range is everything under p/.
		err := s.db.QueryRowContext(ctx,
			`SELECT path, holder, expires_at FROM leases
			 WHERE expires_at > ? AND holder != ?
			   AND (path = ? OR (path >= ? AND path < ?))
			 LIMIT 1`,
			now, actor, p, p+"/", p+"0").Scan(&l.Path, &l.Holder, &exp)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		l.ExpiresAt = time.UnixMilli(exp).UTC()
		return &l
	}
	return nil
}
