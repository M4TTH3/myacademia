// Package auth holds the sign-in check, server-side sessions, CSRF tokens,
// the sign-in rate limiter and API keys.
//
// Every bearer secret is 256 bits from crypto/rand, stored only as its
// SHA-256 hash. A fast hash is fine because the secrets are random.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
)

// ErrNotFound means a session or key does not exist, has expired or was revoked.
var ErrNotFound = errors.New("not found")

const tokenBytes = 32

// newToken returns prefix followed by 256 random bits in unpadded base64url.
func newToken(prefix string) string {
	b := make([]byte, tokenBytes)
	rand.Read(b) // never fails since Go 1.24
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// hashToken is what the database stores in place of a token.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Credentials keeps SHA-256 digests of the username and password, so a check
// takes the same time whatever the lengths and the password is not kept.
type Credentials struct {
	user, pass [sha256.Size]byte
}

// NewCredentials returns a checker for the given username and password.
func NewCredentials(username, password string) Credentials {
	return Credentials{user: sha256.Sum256([]byte(username)), pass: sha256.Sum256([]byte(password))}
}

// SessionKey keys the stored session hashes, so new credentials end every
// session. It is slow to derive, so a stolen database and cookie do not make
// guessing the password cheap.
func (c Credentials) SessionKey() []byte {
	key, err := pbkdf2.Key(sha256.New, string(c.pass[:]), c.user[:], 200_000, sha256.Size)
	if err != nil {
		panic(err) // only for invalid parameters
	}
	return key
}

// Match reports whether both are correct, always comparing both in constant time.
func (c Credentials) Match(username, password string) bool {
	u := sha256.Sum256([]byte(username))
	p := sha256.Sum256([]byte(password))
	okUser := subtle.ConstantTimeCompare(u[:], c.user[:])
	okPass := subtle.ConstantTimeCompare(p[:], c.pass[:])
	return okUser&okPass == 1
}
