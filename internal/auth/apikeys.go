package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// KeyPrefix starts every API key, so a leaked key is easy to recognise and
// secret scanners can match it.
const KeyPrefix = "myac_"

// lastUsedGranularity limits how often a key's last use is written.
const lastUsedGranularity = time.Minute

// MaxKeyNameLen is the longest allowed API-key name, in characters.
const MaxKeyNameLen = 64

// Key describes an API key. It never holds the key itself.
type Key struct {
	ID         int64
	Name       string
	ReadOnly   bool
	CreatedAt  time.Time
	LastUsedAt time.Time // zero if never used
}

// Keys stores API keys in SQLite, as hashes.
type Keys struct {
	db  *sql.DB
	now func() time.Time
}

// NewKeys returns an API-key store.
func NewKeys(db *sql.DB) *Keys { return &Keys{db: db, now: time.Now} }

// ErrBadKeyName means a key name is empty, too long or has control characters.
var ErrBadKeyName = errors.New("key name must be 1 to 64 printable characters")

// ErrKeyNameTaken means a key already has the name. Sessions, locks and
// history go by a key's name, so two keys with one name would act as one.
var ErrKeyNameTaken = errors.New("another key already has this name")

// CleanKeyName trims name and checks it is acceptable.
func CleanKeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxKeyNameLen || !utf8.ValidString(name) {
		return "", ErrBadKeyName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrBadKeyName
		}
	}
	return name, nil
}

// Create makes a key and returns it with its token. The token is not stored,
// so show it to the user once.
func (k *Keys) Create(ctx context.Context, name string, readOnly bool) (token string, key Key, err error) {
	name, err = CleanKeyName(name)
	if err != nil {
		return "", Key{}, err
	}
	token = newToken(KeyPrefix)
	now := k.now()
	res, err := k.db.ExecContext(ctx,
		`INSERT INTO api_keys (name, token_hash, read_only, created_at) SELECT ?1, ?2, ?3, ?4
		 WHERE NOT EXISTS (SELECT 1 FROM api_keys WHERE name = ?1 COLLATE NOCASE)`,
		name, hashToken(token), boolInt(readOnly), now.Unix())
	if err != nil {
		return "", Key{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", Key{}, err
	} else if n == 0 {
		return "", Key{}, ErrKeyNameTaken
	}
	id, err := res.LastInsertId()
	if err != nil {
		return "", Key{}, err
	}
	return token, Key{ID: id, Name: name, ReadOnly: readOnly, CreatedAt: time.Unix(now.Unix(), 0)}, nil
}

// List returns all keys, oldest first.
func (k *Keys) List(ctx context.Context) ([]Key, error) {
	rows, err := k.db.QueryContext(ctx,
		`SELECT id, name, read_only, created_at, last_used_at FROM api_keys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []Key{}
	for rows.Next() {
		key, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// Revoke deletes a key, and with it its upload keys. It returns ErrNotFound
// if there is no such key.
func (k *Keys) Revoke(ctx context.Context, id int64) error {
	res, err := k.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Authenticate returns the key for token and records that it was used.
// It returns ErrNotFound for an unknown or revoked key.
func (k *Keys) Authenticate(ctx context.Context, token string) (Key, error) {
	if !strings.HasPrefix(token, KeyPrefix) {
		return Key{}, ErrNotFound
	}
	row := k.db.QueryRowContext(ctx,
		`SELECT id, name, read_only, created_at, last_used_at FROM api_keys WHERE token_hash = ?`,
		hashToken(token))
	key, err := scanKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if err != nil {
		return Key{}, err
	}
	now := k.now()
	if now.Sub(key.LastUsedAt) >= lastUsedGranularity {
		if _, err := k.db.ExecContext(ctx,
			`UPDATE api_keys SET last_used_at = ? WHERE id = ?`, now.Unix(), key.ID); err != nil {
			return Key{}, err
		}
		key.LastUsedAt = time.Unix(now.Unix(), 0)
	}
	return key, nil
}

// Exists returns nil if key id has not been revoked, ErrNotFound if it has.
func (k *Keys) Exists(ctx context.Context, id int64) error {
	err := k.db.QueryRowContext(ctx, `SELECT id FROM api_keys WHERE id = ?`, id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// VisitGap is how long a key must be away before its next MCP connect
// starts a new visit. Clients may reconnect within a conversation.
const VisitGap = 10 * time.Minute

// Connected records that key id connected over MCP. A connect at least
// VisitGap after the one before starts a new visit, and that one becomes
// when the key was last here.
func (k *Keys) Connected(ctx context.Context, id int64) error {
	now := k.now().Unix()
	_, err := k.db.ExecContext(ctx, `UPDATE api_keys SET
		last_here_at = CASE WHEN connected_at IS NULL OR ? - connected_at >= ? THEN connected_at ELSE last_here_at END,
		connected_at = ?
		WHERE id = ?`, now, int64(VisitGap/time.Second), now, id)
	return err
}

// LastHere is when key id was last here: its latest MCP connect before the
// current visit. Before a second visit it is when the key was created, and
// first is true.
func (k *Keys) LastHere(ctx context.Context, id int64) (at time.Time, first bool, err error) {
	var created int64
	var last sql.NullInt64
	err = k.db.QueryRowContext(ctx, `SELECT created_at, last_here_at FROM api_keys WHERE id = ?`, id).Scan(&created, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, ErrNotFound
	}
	if err != nil {
		return time.Time{}, false, err
	}
	if !last.Valid {
		return time.Unix(created, 0), true, nil
	}
	return time.Unix(last.Int64, 0), false, nil
}

func scanKey(row interface{ Scan(...any) error }) (Key, error) {
	var (
		key      Key
		readOnly int64
		created  int64
		lastUsed sql.NullInt64
	)
	if err := row.Scan(&key.ID, &key.Name, &readOnly, &created, &lastUsed); err != nil {
		return Key{}, err
	}
	key.ReadOnly = readOnly == 1
	key.CreatedAt = time.Unix(created, 0)
	if lastUsed.Valid {
		key.LastUsedAt = time.Unix(lastUsed.Int64, 0)
	}
	return key, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
