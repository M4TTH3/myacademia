package history

import (
	"context"
	"encoding/json"
	"time"
)

// The change log keeps who changed what in the vault after the commit
// journal is emptied, so the status tool can say what changed since a key
// was last here. Changes made through the app are logged as they happen.
// Changes made outside it are logged when a commit finds them, as
// OpOutside by OutsideActor. Entries older than LogKeep are dropped.

const (
	// LogKeep is how long the change log keeps a change.
	LogKeep = 90 * 24 * time.Hour
	// OpOutside is the log's op for a change made outside the app.
	OpOutside = "change"
	// OutsideActor made the changes jj found that no API call recorded.
	OutsideActor = outsideActor
)

func (h *History) logChange(ctx context.Context, at int64, actor, op, path, dest string) error {
	_, err := h.db.ExecContext(ctx,
		`INSERT INTO vault_log (at, actor, op, path, dest) VALUES (?, ?, ?, ?, ?)`,
		at, actor, op, path, dest)
	return err
}

// logOutside logs the paths a commit found changed outside the app, and
// drops entries older than LogKeep. Failures are logged, not returned: the
// commit is made.
func (h *History) logOutside(ctx context.Context, paths []string) {
	now := time.Now().UnixMilli()
	for _, p := range paths {
		if err := h.logChange(ctx, now, outsideActor, OpOutside, p, ""); err != nil {
			h.log.Error("log outside change", "err", err.Error())
			return
		}
	}
	if _, err := h.db.ExecContext(ctx, `DELETE FROM vault_log WHERE at < ?`, now-LogKeep.Milliseconds()); err != nil {
		h.log.Error("prune change log", "err", err.Error())
	}
}

// Summary sums up the changes logged in a span of time.
type Summary struct {
	Changes int            `json:"changes"` // logged changes
	Files   int            `json:"files"`   // paths they changed
	ByActor map[string]int `json:"byActor"` // changes per actor
	Latest  []FileChange   `json:"latest"`  // a line per path, newest first
}

// FileChange is the latest change to one path in a summary.
type FileChange struct {
	Path  string    `json:"path"`
	Op    string    `json:"op"`           // the vault op, or OpOutside
	To    string    `json:"to,omitempty"` // where a move or delete put it
	At    time.Time `json:"at"`
	Times int       `json:"times"` // changes to the path in the span
	By    []string  `json:"by"`    // who made them
}

// Changes sums up the changes logged after since, leaving out those made by
// skip, with the latest change to up to limit paths.
func (h *History) Changes(ctx context.Context, since time.Time, skip string, limit int) (Summary, error) {
	from := since.UnixMilli()
	sum := Summary{ByActor: map[string]int{}}
	rows, err := h.db.QueryContext(ctx,
		`SELECT actor, COUNT(*) FROM vault_log WHERE at > ? AND actor <> ? GROUP BY actor`, from, skip)
	if err != nil {
		return Summary{}, err
	}
	for rows.Next() {
		var actor string
		var n int
		if err := rows.Scan(&actor, &n); err != nil {
			rows.Close()
			return Summary{}, err
		}
		sum.ByActor[actor] = n
		sum.Changes += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Summary{}, err
	}
	if sum.Changes == 0 {
		sum.Latest = []FileChange{}
		return sum, nil
	}
	if err := h.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT path) FROM vault_log WHERE at > ? AND actor <> ?`, from, skip).Scan(&sum.Files); err != nil {
		return Summary{}, err
	}
	// With max() the other bare columns come from the newest row of each path.
	rows, err = h.db.QueryContext(ctx,
		`SELECT path, max(id), op, dest, at, COUNT(*), json_group_array(DISTINCT actor)
		FROM vault_log WHERE at > ? AND actor <> ?
		GROUP BY path ORDER BY max(id) DESC LIMIT ?`, from, skip, limit)
	if err != nil {
		return Summary{}, err
	}
	defer rows.Close()
	sum.Latest = []FileChange{}
	for rows.Next() {
		var c FileChange
		var id, at int64
		var by string
		if err := rows.Scan(&c.Path, &id, &c.Op, &c.To, &at, &c.Times, &by); err != nil {
			return Summary{}, err
		}
		c.At = time.UnixMilli(at)
		if err := json.Unmarshal([]byte(by), &c.By); err != nil {
			return Summary{}, err
		}
		sum.Latest = append(sum.Latest, c)
	}
	return sum, rows.Err()
}
