package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// UploadPrefix starts every upload key, so one is never taken for an API key.
const UploadPrefix = "myup_"

// UploadTTL is how long an unused upload key lasts.
const UploadTTL = 10 * time.Minute

// MaxOpenUploads caps the unused upload keys one API key may hold.
const MaxOpenUploads = 20

// ErrTooManyUploads means an API key already holds MaxOpenUploads unused upload keys.
var ErrTooManyUploads = errors.New("too many unused upload keys")

// Upload is what an upload key allows: one upload request into Folder or
// below it, on behalf of Key.
type Upload struct {
	Key    Key
	Folder string
}

// CreateUpload makes a single-use upload key for folder on behalf of the
// read-write API key with id keyID. Only its hash is stored. It returns the
// token and when it expires, or ErrNotFound if the API key is gone.
func (k *Keys) CreateUpload(ctx context.Context, keyID int64, folder string) (string, time.Time, error) {
	now := k.now()
	if _, err := k.db.ExecContext(ctx, `DELETE FROM upload_keys WHERE expires_at <= ?`, now.Unix()); err != nil {
		return "", time.Time{}, err
	}
	token := newToken(UploadPrefix)
	expires := now.Add(UploadTTL).Unix()
	// One statement, so a revoke or another call cannot slip in between the
	// checks and the insert.
	res, err := k.db.ExecContext(ctx, `INSERT INTO upload_keys (token_hash, key_id, folder, expires_at)
		SELECT ?, id, ?, ? FROM api_keys WHERE id = ? AND read_only = 0
		AND (SELECT count(*) FROM upload_keys WHERE key_id = ?) < ?`,
		hashToken(token), folder, expires, keyID, keyID, MaxOpenUploads)
	if err != nil {
		return "", time.Time{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", time.Time{}, err
	} else if n == 0 {
		var open int
		if err := k.db.QueryRowContext(ctx, `SELECT count(*) FROM upload_keys WHERE key_id = ?`, keyID).Scan(&open); err != nil {
			return "", time.Time{}, err
		}
		if open >= MaxOpenUploads {
			return "", time.Time{}, ErrTooManyUploads
		}
		return "", time.Time{}, ErrNotFound
	}
	return token, time.Unix(expires, 0), nil
}

// ClaimUpload uses up an upload key and returns what it allows. A key works
// once: claiming deletes it. It returns ErrNotFound for an unknown, used or
// expired key, and for one whose API key is revoked or read-only.
func (k *Keys) ClaimUpload(ctx context.Context, token string) (Upload, error) {
	if !strings.HasPrefix(token, UploadPrefix) {
		return Upload{}, ErrNotFound
	}
	var keyID, expires int64
	var folder string
	err := k.db.QueryRowContext(ctx,
		`DELETE FROM upload_keys WHERE token_hash = ? RETURNING key_id, folder, expires_at`,
		hashToken(token)).Scan(&keyID, &folder, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Upload{}, ErrNotFound
	}
	if err != nil {
		return Upload{}, err
	}
	if k.now().Unix() >= expires {
		return Upload{}, ErrNotFound
	}
	key, err := k.Writable(ctx, keyID)
	if err != nil {
		return Upload{}, err
	}
	return Upload{Key: key, Folder: folder}, nil
}

// Writable returns the API key with id, or ErrNotFound if it is gone or
// read-only. An upload checks it again before writing, since a revoke may
// come while the files arrive.
func (k *Keys) Writable(ctx context.Context, id int64) (Key, error) {
	key, err := scanKey(k.db.QueryRowContext(ctx,
		`SELECT id, name, read_only, created_at, last_used_at FROM api_keys WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && key.ReadOnly) {
		return Key{}, ErrNotFound
	}
	return key, err
}
