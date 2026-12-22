package schedule

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"myacademia/internal/syntax"
	"myacademia/internal/vault"
)

// parserVersion is stored with each parsed file, so a newer parser
// reads every schedule again.
const parserVersion = 5

const maxScheduleBytes = 4 << 20

// Files finds indexed files by name. The index implements it.
type Files interface {
	FilesNamed(ctx context.Context, nameKey string) (map[string]string, error)
}

// Store keeps the parsed schedules and the change feed in SQLite.
type Store struct {
	db    *sql.DB
	v     *vault.Vault
	files Files
	log   *slog.Logger
	now   func() time.Time
	mu    sync.Mutex
}

// NewStore returns the store over db.
func NewStore(db *sql.DB, v *vault.Vault, files Files, log *slog.Logger) *Store {
	return &Store{db: db, v: v, files: files, log: log, now: time.Now}
}

// File is a parsed Schedule.md.
type File struct {
	Path    string   `json:"path"`
	Term    string   `json:"term"`
	Title   string   `json:"title"`
	Hash    string   `json:"hash"`
	Courses []Course `json:"courses"`
}

// Reconcile parses every schedule file whose content changed since it was
// last read, and drops those that are gone. Item changes go to the feed.
func (s *Store) Reconcile(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, err := s.files.FilesNamed(ctx, "schedule")
	if err != nil {
		return err
	}
	type known struct {
		hash   string
		parser int
	}
	have := map[string]known{}
	rows, err := s.db.QueryContext(ctx, `SELECT path, hash, parser FROM schedules`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p string
		var k known
		if err := rows.Scan(&p, &k.hash, &k.parser); err != nil {
			rows.Close()
			return err
		}
		have[p] = k
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for p, hash := range files {
		if !IsSchedule(p) {
			delete(files, p)
			continue
		}
		if k, ok := have[p]; ok && k.hash == hash && k.parser == parserVersion {
			continue
		}
		text, hash, err := s.read(p)
		if errors.Is(err, vault.ErrNotFound) {
			delete(files, p)
			continue
		}
		if err != nil {
			return err
		}
		if err := s.save(ctx, p, hash, Parse(p, text)); err != nil {
			return err
		}
	}
	for p := range have {
		if _, ok := files[p]; !ok {
			if err := s.save(ctx, p, "", Doc{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// read returns a schedule's text, empty if it is too large or not UTF-8.
func (s *Store) read(p string) (string, string, error) {
	f, err := s.v.Read(p)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if f.Size > maxScheduleBytes {
		return "", f.Hash, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxScheduleBytes))
	if err != nil {
		return "", "", err
	}
	if !utf8.Valid(b) {
		return "", f.Hash, nil
	}
	return string(b), f.Hash, nil
}

// save replaces a file's items and journals what changed. An empty hash
// drops the file.
func (s *Store) save(ctx context.Context, p, hash string, doc Doc) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old := map[string]Item{}
	rows, err := tx.QueryContext(ctx, `SELECT item FROM schedule_items WHERE path = ?`, p)
	if err != nil {
		return err
	}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var it Item
		if json.Unmarshal([]byte(raw), &it) == nil {
			old[it.ID] = it
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schedule_items WHERE path = ?`, p); err != nil {
		return err
	}

	// A row whose item has another id than the row is a retitled item.
	at := s.now().UnixMilli()
	journal := func(id, kind string, it Item) error {
		b, _ := json.Marshal(it)
		_, err := tx.ExecContext(ctx, `INSERT INTO schedule_changes (at, id, kind, item) VALUES (?, ?, ?, ?)`, at, id, kind, string(b))
		return err
	}
	was, err := retitled(ctx, tx, old, doc.Items)
	if err != nil {
		return err
	}
	for i, it := range doc.Items {
		b, _ := json.Marshal(it)
		if _, err := tx.ExecContext(ctx, `INSERT INTO schedule_items (id, path, seq, item) VALUES (?, ?, ?, ?)`, it.ID, p, i, string(b)); err != nil {
			return err
		}
		before, ok := old[it.ID]
		delete(old, it.ID)
		switch from := was[it.ID]; {
		case from != "":
			delete(old, from)
			if _, err = tx.ExecContext(ctx, `UPDATE sync_events SET item = ? WHERE item = ?`, it.ID, from); err == nil {
				err = journal(from, "changed", it)
			}
		case !ok:
			err = journal(it.ID, "added", it)
		case sameItem(before, it):
		default:
			err = journal(it.ID, "changed", it)
		}
		if err != nil {
			return err
		}
	}
	for _, it := range sortedItems(old) {
		if err := journal(it.ID, "removed", it); err != nil {
			return err
		}
	}

	if hash == "" {
		_, err = tx.ExecContext(ctx, `DELETE FROM schedules WHERE path = ?`, p)
	} else {
		b, _ := json.Marshal(File{Path: p, Term: TermOf(p), Title: doc.Title, Hash: hash, Courses: doc.Courses})
		_, err = tx.ExecContext(ctx,
			`INSERT INTO schedules (path, hash, parser, doc) VALUES (?, ?, ?, ?)
			 ON CONFLICT (path) DO UPDATE SET hash = excluded.hash, parser = excluded.parser, doc = excluded.doc`,
			p, hash, parserVersion, string(b))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// retitled finds the items whose title changed in place: new ones on the
// line and in the course of one that is gone. It maps their ids to the old
// ones. An id a sync target may still know as another item is left out.
func retitled(ctx context.Context, tx *sql.Tx, old map[string]Item, items []Item) (map[string]string, error) {
	type place struct {
		line   int
		course string
	}
	gone := map[place]string{}
	for id, it := range old {
		gone[place{it.Line, it.Course}] = id
	}
	for _, it := range items {
		if was, ok := old[it.ID]; ok {
			delete(gone, place{was.Line, was.Course})
		}
	}
	out := map[string]string{}
	for _, it := range items {
		from := gone[place{it.Line, it.Course}]
		if _, ok := old[it.ID]; ok || from == "" {
			continue
		}
		var free bool
		if err := tx.QueryRowContext(ctx,
			`SELECT NOT EXISTS (SELECT 1 FROM sync_events WHERE item = ?1)
			   AND COALESCE((SELECT json_extract(item, '$.id') <> id FROM schedule_changes WHERE id = ?1 ORDER BY seq DESC LIMIT 1), 1)`,
			it.ID).Scan(&free); err != nil {
			return nil, err
		}
		if free {
			out[it.ID] = from
		}
	}
	return out, nil
}

// sameItem ignores the line, which moves when other lines are added.
func sameItem(a, b Item) bool {
	a.Line, b.Line = 0, 0
	return a == b
}

func sortedItems(m map[string]Item) []Item {
	out := make([]Item, 0, len(m))
	for _, it := range m {
		out = append(out, it)
	}
	SortItems(out)
	return out
}

// SortItems orders items soonest first: by due date (none last), time
// (none last), then file and line.
func SortItems(items []Item) { slices.SortStableFunc(items, compareItems) }

func compareItems(a, b Item) int {
	last := func(s string) string {
		if s == "" {
			return "~"
		}
		return s
	}
	return cmp.Or(
		cmp.Compare(last(a.Due), last(b.Due)),
		cmp.Compare(last(a.Time), last(b.Time)),
		cmp.Compare(a.Path, b.Path),
		cmp.Compare(a.Line, b.Line),
	)
}

// Apply keeps the store in step with the vault. It is a vault observer and
// must be registered after the index's.
func (s *Store) Apply(ctx context.Context, c vault.Change) {
	if !c.Folder && !IsSchedule(c.Path) && !IsSchedule(c.To) {
		return
	}
	if err := s.Reconcile(ctx); err != nil {
		s.log.Error("schedule update failed", "op", string(c.Op), "err", err.Error())
	}
}

// Filter narrows a query. Empty fields match everything.
type Filter struct {
	From, To string // due dates, inclusive
	Course   string
	Status   string // "", "all", "open" or "done"
}

// Snapshot is every schedule and the items a filter matched.
type Snapshot struct {
	Schedules []File `json:"schedules"`
	Items     []Item `json:"items"`
}

var errFilter = &InputError{"from and to must be YYYY-MM-DD dates and status one of open, done or all"}

// Query returns the schedules and the matching items, soonest first.
func (s *Store) Query(ctx context.Context, f Filter) (Snapshot, error) {
	if (f.From != "" && !syntax.ValidDate(f.From)) || (f.To != "" && !syntax.ValidDate(f.To)) ||
		!slices.Contains([]string{"", "all", "open", "done"}, f.Status) {
		return Snapshot{}, errFilter
	}
	out := Snapshot{Schedules: []File{}, Items: []Item{}}
	rows, err := s.db.QueryContext(ctx, `SELECT doc FROM schedules ORDER BY path`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return out, err
		}
		var file File
		if json.Unmarshal([]byte(raw), &file) == nil {
			out.Schedules = append(out.Schedules, file)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	items, err := s.items(ctx, s.db)
	if err != nil {
		return out, err
	}
	for _, it := range items {
		switch {
		case f.Course != "" && !strings.EqualFold(it.Course, strings.TrimSpace(f.Course)):
		case f.Status == "open" && it.Done, f.Status == "done" && !it.Done:
		case (f.From != "" || f.To != "") && it.Due == "":
		case f.From != "" && it.Due < f.From, f.To != "" && it.Due > f.To:
		default:
			out.Items = append(out.Items, it)
		}
	}
	SortItems(out.Items)
	return out, nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) items(ctx context.Context, q queryer) ([]Item, error) {
	rows, err := q.QueryContext(ctx, `SELECT item FROM schedule_items ORDER BY path, seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var it Item
		if json.Unmarshal([]byte(raw), &it) == nil {
			out = append(out, it)
		}
	}
	return out, rows.Err()
}

// Item returns the item with id.
func (s *Store) Item(ctx context.Context, id string) (Item, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT item FROM schedule_items WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrNoItem
	}
	if err != nil {
		return Item{}, err
	}
	var it Item
	err = json.Unmarshal([]byte(raw), &it)
	return it, err
}

// FileWith returns the schedules that have a course with this code.
func (s *Store) FileWith(ctx context.Context, course string) ([]File, error) {
	snap, err := s.Query(ctx, Filter{})
	if err != nil {
		return nil, err
	}
	var out []File
	for _, f := range snap.Schedules {
		if slices.ContainsFunc(f.Courses, func(c Course) bool { return strings.EqualFold(c.Code, strings.TrimSpace(course)) }) {
			out = append(out, f)
		}
	}
	return out, nil
}

// ---- the change feed ----

// Entry is one item's net change since a target last synced.
type Entry struct {
	Change  string `json:"change"` // added, changed or removed
	Item    Item   `json:"item"`   // as it is now, or as it was when removed
	EventID string `json:"eventId,omitempty"`
}

// Feed is what a sync target has not seen yet.
type Feed struct {
	Target    string     `json:"target"`
	FirstSync bool       `json:"firstSync"`
	SyncedAt  *time.Time `json:"syncedAt,omitempty"`
	Since     int64      `json:"since"`
	Cursor    int64      `json:"cursor"`
	Changes   []Entry    `json:"changes"`
}

// Target is a sync target's state.
type Target struct {
	Name     string    `json:"name"`
	Cursor   int64     `json:"cursor"`
	SyncedAt time.Time `json:"syncedAt"`
	Pending  int       `json:"pending"`
}

var (
	targetRE    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	errTarget   = &InputError{"target must be a name of lower-case letters, digits and hyphens, such as google-calendar"}
	errCursor   = &InputError{"cursor must be one the change feed gave"}
	errEvents   = &InputError{"events map item ids to event ids of 1 to 1024 characters, \"\" to forget one, at most 2000 at a time"}
	maxEvents   = 2000
	maxEventLen = 1024
)

// ValidTarget reports whether name can name a sync target.
func ValidTarget(name string) bool { return len(name) <= 64 && targetRE.MatchString(name) }

// Changes returns what target has not seen. A target that never synced
// gets every item as added.
func (s *Store) Changes(ctx context.Context, target string) (Feed, error) {
	if !ValidTarget(target) {
		return Feed{}, errTarget
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	feed := Feed{Target: target, Changes: []Entry{}}
	var err error
	if feed.Cursor, err = s.version(ctx); err != nil {
		return feed, err
	}
	var syncedAt int64
	err = s.db.QueryRowContext(ctx, `SELECT cursor, synced_at FROM sync_targets WHERE name = ?`, target).Scan(&feed.Since, &syncedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		feed.FirstSync = true
		items, err := s.items(ctx, s.db)
		if err != nil {
			return feed, err
		}
		for _, it := range items {
			feed.Changes = append(feed.Changes, Entry{Change: "added", Item: it})
		}
	case err != nil:
		return feed, err
	default:
		t := time.UnixMilli(syncedAt).UTC()
		feed.SyncedAt = &t
		if feed.Changes, err = s.pending(ctx, feed.Since); err != nil {
			return feed, err
		}
	}
	events, err := s.events(ctx, target)
	if err != nil {
		return feed, err
	}
	for i := range feed.Changes {
		feed.Changes[i].EventID = events[feed.Changes[i].Item.ID]
	}
	slices.SortStableFunc(feed.Changes, func(a, b Entry) int { return compareItems(a.Item, b.Item) })
	return feed, nil
}

// version is the feed's newest change.
func (s *Store) version(ctx context.Context) (int64, error) {
	var v int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'schedule_changes'), 0)`).Scan(&v)
	return v, err
}

// pending nets out the journal after cursor, one entry per item.
func (s *Store) pending(ctx context.Context, cursor int64) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, item FROM schedule_changes WHERE seq > ? ORDER BY seq`, cursor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type net struct {
		first, last string
		item        Item
	}
	byID := map[string]*net{}
	var order []*net
	for rows.Next() {
		var id, kind, raw string
		if err := rows.Scan(&id, &kind, &raw); err != nil {
			return nil, err
		}
		var it Item
		json.Unmarshal([]byte(raw), &it)
		n := byID[id]
		if n == nil {
			n = &net{first: kind}
			byID[id] = n
			order = append(order, n)
		}
		n.last, n.item = kind, it
		if it.ID != id { // retitled: it goes on under its new id
			delete(byID, id)
			byID[it.ID] = n
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, n := range order {
		switch {
		case n.first == "added" && n.last == "removed":
			// The target never saw it.
		case n.first == "added":
			out = append(out, Entry{Change: "added", Item: n.item})
		case n.last == "removed":
			out = append(out, Entry{Change: "removed", Item: n.item})
		default:
			out = append(out, Entry{Change: "changed", Item: n.item})
		}
	}
	return out, nil
}

func (s *Store) events(ctx context.Context, target string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item, event FROM sync_events WHERE target = ?`, target)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var item, event string
		if err := rows.Scan(&item, &event); err != nil {
			return nil, err
		}
		out[item] = event
	}
	return out, rows.Err()
}

// Ack records that target has caught up to cursor, and the event each item
// maps to there ("" forgets an item's event).
func (s *Store) Ack(ctx context.Context, target string, cursor int64, events map[string]string) (Target, error) {
	if !ValidTarget(target) {
		return Target{}, errTarget
	}
	if len(events) > maxEvents {
		return Target{}, errEvents
	}
	for id, ev := range events {
		if !ValidID(id) || len(ev) > maxEventLen || strings.ContainsFunc(ev, unicode.IsControl) || !utf8.ValidString(ev) {
			return Target{}, errEvents
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.version(ctx)
	if err != nil {
		return Target{}, err
	}
	if cursor < 0 || cursor > v {
		return Target{}, errCursor
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Target{}, err
	}
	defer tx.Rollback()
	now := s.now()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO sync_targets (name, cursor, synced_at) VALUES (?, ?, ?)
		 ON CONFLICT (name) DO UPDATE SET cursor = MAX(cursor, excluded.cursor), synced_at = excluded.synced_at`,
		target, cursor, now.UnixMilli()); err != nil {
		return Target{}, err
	}
	for id, ev := range events {
		if id, err = s.idNow(ctx, tx, id, cursor); err != nil {
			return Target{}, err
		}
		if ev == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM sync_events WHERE target = ? AND item = ?`, target, id)
		} else {
			_, err = tx.ExecContext(ctx,
				`INSERT INTO sync_events (target, item, event) VALUES (?, ?, ?)
				 ON CONFLICT (target, item) DO UPDATE SET event = excluded.event`, target, id, ev)
		}
		if err != nil {
			return Target{}, err
		}
	}
	var t Target
	var at int64
	if err := tx.QueryRowContext(ctx, `SELECT name, cursor, synced_at FROM sync_targets WHERE name = ?`, target).Scan(&t.Name, &t.Cursor, &at); err != nil {
		return Target{}, err
	}
	t.SyncedAt = time.UnixMilli(at).UTC()
	// Events of items removed before the cursor are gone from the calendar too.
	stmts := []string{
		`DELETE FROM sync_events WHERE target = ?1 AND item NOT IN (SELECT id FROM schedule_items)
		   AND item NOT IN (SELECT id FROM schedule_changes WHERE seq > ?2)`,
		`DELETE FROM schedule_changes WHERE seq <= (SELECT MIN(cursor) FROM sync_targets)`,
	}
	for _, q := range stmts {
		if _, err := tx.ExecContext(ctx, q, target, t.Cursor); err != nil {
			return Target{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Target{}, err
	}
	pend, err := s.pending(ctx, t.Cursor)
	t.Pending = len(pend)
	return t, err
}

// idNow is the id of the item that was id at cursor.
func (s *Store) idNow(ctx context.Context, tx *sql.Tx, id string, cursor int64) (string, error) {
	for {
		var next string
		err := tx.QueryRowContext(ctx,
			`SELECT seq, json_extract(item, '$.id') FROM schedule_changes WHERE id = ? AND json_extract(item, '$.id') <> id AND seq > ? ORDER BY seq LIMIT 1`,
			id, cursor).Scan(&cursor, &next)
		if errors.Is(err, sql.ErrNoRows) {
			return id, nil
		}
		if err != nil {
			return "", err
		}
		id = next
	}
}

// Targets lists the sync targets with how many changes each has not seen.
func (s *Store) Targets(ctx context.Context) ([]Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT name, cursor, synced_at FROM sync_targets ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var out []Target
	for rows.Next() {
		var t Target
		var at int64
		if err := rows.Scan(&t.Name, &t.Cursor, &at); err != nil {
			rows.Close()
			return nil, err
		}
		t.SyncedAt = time.UnixMilli(at).UTC()
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		pend, err := s.pending(ctx, out[i].Cursor)
		if err != nil {
			return nil, err
		}
		out[i].Pending = len(pend)
	}
	return out, nil
}
