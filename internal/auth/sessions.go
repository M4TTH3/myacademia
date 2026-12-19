package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"
)

// DefaultSessionTTL is how long a sign-in lasts.
const DefaultSessionTTL = 30 * 24 * time.Hour

// Sessions stores browser sessions in SQLite, by a hash of the token keyed
// with key. The raw token lives only in the cookie.
type Sessions struct {
	db  *sql.DB
	ttl time.Duration
	key []byte
	now func() time.Time
}

// NewSessions returns a session store whose sessions last ttl. key comes
// from Credentials.SessionKey.
func NewSessions(db *sql.DB, ttl time.Duration, key []byte) *Sessions {
	return &Sessions{db: db, ttl: ttl, key: key, now: time.Now}
}

func (s *Sessions) hash(token string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(token))
	return hex.EncodeToString(mac.Sum(nil))
}

// Create starts a session and returns its token, for the cookie only.
// Expired sessions are pruned on the way.
func (s *Sessions) Create(ctx context.Context) (token string, expires time.Time, err error) {
	now := s.now()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now.Unix()); err != nil {
		return "", time.Time{}, err
	}
	token = newToken("")
	expires = now.Add(s.ttl)
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		s.hash(token), now.Unix(), expires.Unix())
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// Check returns nil if token names a live session, ErrNotFound otherwise.
func (s *Sessions) Check(ctx context.Context, token string) error {
	if token == "" {
		return ErrNotFound
	}
	var expires int64
	err := s.db.QueryRowContext(ctx,
		`SELECT expires_at FROM sessions WHERE token_hash = ?`, s.hash(token)).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if s.now().Unix() >= expires {
		return ErrNotFound
	}
	return nil
}

// Delete ends a session. Deleting an unknown session is not an error.
func (s *Sessions) Delete(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, s.hash(token))
	return err
}

// CSRFToken is the anti-forgery token for a session, an HMAC keyed by the
// session token. It needs no storage and does not reveal the token.
func CSRFToken(sessionToken string) string {
	mac := hmac.New(sha256.New, []byte(sessionToken))
	mac.Write([]byte("myacademia csrf v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// CheckCSRF reports whether got is the CSRF token for sessionToken.
func CheckCSRF(sessionToken, got string) bool {
	if sessionToken == "" || got == "" {
		return false
	}
	want := CSRFToken(sessionToken)
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}
