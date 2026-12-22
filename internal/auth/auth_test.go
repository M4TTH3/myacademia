package auth

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"myacademia/internal/store"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.OpenDB(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// fakeClock is a settable clock for tests.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *fakeClock { return &fakeClock{t: time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)} }

// dump returns every value in every row of table as one string, to check
// that a secret was not stored.
func dump(t *testing.T, db *sql.DB, table string) string {
	t.Helper()
	rows, err := db.Query("SELECT * FROM " + table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var b strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if bs, ok := v.([]byte); ok {
				v = string(bs)
			}
			fmt.Fprintf(&b, "%v|", v)
		}
	}
	return b.String()
}

func TestCredentialsMatch(t *testing.T) {
	c := NewCredentials("alice", "correct horse battery staple")
	cases := []struct {
		user, pass string
		want       bool
	}{
		{"alice", "correct horse battery staple", true},
		{"alice", "correct horse battery stapl", false},
		{"alice", "correct horse battery staple ", false},
		{"Alice", "correct horse battery staple", false},
		{"bob", "correct horse battery staple", false},
		{"correct horse battery staple", "alice", false},
		{"alice", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		if got := c.Match(tc.user, tc.pass); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.user, tc.pass, got, tc.want)
		}
	}
}

func TestTokens(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		tok := newToken(KeyPrefix)
		if !strings.HasPrefix(tok, KeyPrefix) || len(tok) != len(KeyPrefix)+43 {
			t.Fatalf("bad token %q", tok)
		}
		if seen[tok] {
			t.Fatal("duplicate token")
		}
		seen[tok] = true
		h := hashToken(tok)
		if h != hashToken(tok) || len(h) != 64 || strings.Contains(h, tok[len(KeyPrefix):]) {
			t.Fatalf("bad hash %q", h)
		}
	}
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	clock := newClock()
	s := NewSessions(db, time.Hour, []byte("key"))
	s.now = clock.now

	token, expires, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(clock.t.Add(time.Hour)) {
		t.Errorf("expires = %v", expires)
	}
	if err := s.Check(ctx, token); err != nil {
		t.Fatalf("fresh session: %v", err)
	}
	if strings.Contains(dump(t, db, "sessions"), token) {
		t.Fatal("raw session token stored in the database")
	}
	if !strings.Contains(dump(t, db, "sessions"), s.hash(token)) {
		t.Fatal("session hash not stored")
	}

	for _, bad := range []string{"", "nope", token + "x", strings.ToUpper(token)} {
		if err := s.Check(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("Check(%q) = %v, want ErrNotFound", bad, err)
		}
	}

	// Expiry.
	clock.advance(time.Hour - time.Second)
	if err := s.Check(ctx, token); err != nil {
		t.Fatalf("just before expiry: %v", err)
	}
	clock.advance(time.Second)
	if err := s.Check(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("at expiry: %v", err)
	}

	// Creating a session prunes expired ones.
	token2, _, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow("SELECT count(*) FROM sessions").Scan(&n)
	if n != 1 {
		t.Fatalf("%d sessions after prune, want 1", n)
	}

	// Delete.
	if err := s.Delete(ctx, token2); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, token2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if err := s.Delete(ctx, "unknown"); err != nil {
		t.Fatalf("deleting unknown session: %v", err)
	}
}

func TestCSRF(t *testing.T) {
	a, b := newToken(""), newToken("")
	ta := CSRFToken(a)
	if ta != CSRFToken(a) {
		t.Fatal("CSRF token not stable for a session")
	}
	if ta == CSRFToken(b) {
		t.Fatal("two sessions share a CSRF token")
	}
	if strings.Contains(ta, a) || ta == a {
		t.Fatal("CSRF token reveals the session token")
	}
	if !CheckCSRF(a, ta) {
		t.Fatal("valid CSRF token refused")
	}
	for _, bad := range []string{"", ta[:len(ta)-1], CSRFToken(b), a} {
		if CheckCSRF(a, bad) {
			t.Errorf("CheckCSRF accepted %q", bad)
		}
	}
	if CheckCSRF("", CSRFToken("")) {
		t.Fatal("CSRF check passed without a session")
	}
}

func TestAPIKeys(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	clock := newClock()
	k := NewKeys(db)
	k.now = clock.now

	token, key, err := k.Create(ctx, "  claude-desktop  ", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, KeyPrefix) || key.Name != "claude-desktop" || key.ReadOnly || !key.LastUsedAt.IsZero() {
		t.Fatalf("Create returned %q, %+v", token, key)
	}
	roToken, roKey, err := k.Create(ctx, "reader", true)
	if err != nil {
		t.Fatal(err)
	}
	if !roKey.ReadOnly {
		t.Fatal("read-only flag lost")
	}

	all := dump(t, db, "api_keys")
	for _, tok := range []string{token, roToken, token[len(KeyPrefix):], roToken[len(KeyPrefix):]} {
		if strings.Contains(all, tok) {
			t.Fatal("raw API key stored in the database")
		}
	}

	// Authenticate records last use, at most once a minute.
	clock.advance(time.Hour)
	got, err := k.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != key.ID || !got.LastUsedAt.Equal(clock.t) {
		t.Fatalf("Authenticate = %+v", got)
	}
	used := clock.t
	clock.advance(30 * time.Second)
	if got, _ := k.Authenticate(ctx, token); !got.LastUsedAt.Equal(used) {
		t.Fatalf("last used moved within a minute: %v", got.LastUsedAt)
	}
	clock.advance(time.Minute)
	if got, _ := k.Authenticate(ctx, token); !got.LastUsedAt.Equal(clock.t) {
		t.Fatalf("last used not updated: %v", got.LastUsedAt)
	}
	if got, err := k.Authenticate(ctx, roToken); err != nil || !got.ReadOnly {
		t.Fatalf("read-only key: %+v, %v", got, err)
	}

	list, err := k.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %v, %v", list, err)
	}
	if list[0].Name != "claude-desktop" || list[0].LastUsedAt.IsZero() || list[1].Name != "reader" || !list[1].ReadOnly {
		t.Fatalf("List = %+v", list)
	}

	for _, bad := range []string{"", "nope", KeyPrefix, token + "x", token[len(KeyPrefix):], strings.ToUpper(token)} {
		if _, err := k.Authenticate(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("Authenticate(%q) = %v, want ErrNotFound", bad, err)
		}
	}

	// Revoke.
	if err := k.Revoke(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Authenticate(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked key still works: %v", err)
	}
	if err := k.Revoke(ctx, key.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoking twice: %v", err)
	}
	if list, _ := k.List(ctx); len(list) != 1 || list[0].ID != roKey.ID {
		t.Fatalf("after revoke List = %+v", list)
	}
}

func TestKeyVisits(t *testing.T) {
	ctx := context.Background()
	clock := newClock()
	k := NewKeys(testDB(t))
	k.now = clock.now
	_, key, err := k.Create(ctx, "claude", false)
	if err != nil {
		t.Fatal(err)
	}
	created := clock.t
	lastHere := func(wantFirst bool, want time.Time) {
		t.Helper()
		at, first, err := k.LastHere(ctx, key.ID)
		if err != nil || first != wantFirst || !at.Equal(want) {
			t.Fatalf("LastHere = %v %v %v, want %v %v", at, first, err, want, wantFirst)
		}
	}
	connect := func(after time.Duration) {
		t.Helper()
		clock.advance(after)
		if err := k.Connected(ctx, key.ID); err != nil {
			t.Fatal(err)
		}
	}

	// Until a second visit, last here is when the key was created.
	lastHere(true, created)
	connect(time.Hour)
	lastHere(true, created)
	// Reconnects within the gap are the same visit.
	connect(VisitGap - time.Second)
	connect(VisitGap - time.Second)
	lastHere(true, created)
	latest := clock.t
	// A connect after the gap starts a new visit: last here is the latest
	// connect of the visit before.
	connect(VisitGap)
	lastHere(false, latest)
	connect(time.Minute)
	lastHere(false, latest)
	connect(24 * time.Hour)
	lastHere(false, clock.t.Add(-24*time.Hour))

	if _, _, err := k.LastHere(ctx, key.ID+100); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LastHere of no key: %v", err)
	}
}

func TestKeyNames(t *testing.T) {
	good := map[string]string{
		"laptop":                   "laptop",
		"  Claude desktop (home) ": "Claude desktop (home)",
		"ünïcødé ✓":                "ünïcødé ✓",
		strings.Repeat("é", 64):    strings.Repeat("é", 64),
	}
	for in, want := range good {
		if got, err := CleanKeyName(in); err != nil || got != want {
			t.Errorf("CleanKeyName(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "   ", "a\nb", "tab\there", "nul\x00", strings.Repeat("x", 65), "\xff"} {
		if _, err := CleanKeyName(bad); !errors.Is(err, ErrBadKeyName) {
			t.Errorf("CleanKeyName(%q) accepted", bad)
		}
	}
}

func TestKeyNamesAreUnique(t *testing.T) {
	ctx := context.Background()
	k := NewKeys(testDB(t))
	_, first, err := k.Create(ctx, "Claude", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Claude", "claude", " CLAUDE "} {
		if _, _, err := k.Create(ctx, name, false); !errors.Is(err, ErrKeyNameTaken) {
			t.Errorf("a second key named %q: %v", name, err)
		}
	}
	if _, _, err := k.Create(ctx, "Claude 2", false); err != nil {
		t.Error(err)
	}
	if err := k.Exists(ctx, first.ID); err != nil {
		t.Error(err)
	}
	if err := k.Revoke(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := k.Exists(ctx, first.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a revoked key: %v", err)
	}
	if _, _, err := k.Create(ctx, "Claude", false); err != nil {
		t.Errorf("a revoked key's name is free: %v", err)
	}
}

func TestLimiterBackoff(t *testing.T) {
	clock := newClock()
	l := NewLimiter(3, time.Second, 10*time.Second, time.Hour)
	l.now = clock.now

	for i := range 3 {
		if w := l.Wait("a"); w != 0 {
			t.Fatalf("free failure %d: wait %v", i, w)
		}
		l.Fail("a")
	}
	if w := l.Wait("a"); w != 0 {
		t.Fatalf("after free failures: wait %v", w)
	}
	// Each further failure doubles the lockout up to the maximum.
	for _, want := range []time.Duration{1, 2, 4, 8, 10, 10} {
		l.Fail("a")
		if w := l.Wait("a"); w != want*time.Second {
			t.Fatalf("wait = %v, want %v", w, want*time.Second)
		}
		if l.Wait("b") != 0 {
			t.Fatal("keys are not independent")
		}
		clock.advance(want * time.Second)
		if w := l.Wait("a"); w != 0 {
			t.Fatalf("still locked after the lockout: %v", w)
		}
	}

	// Reset clears the count.
	l.Reset("a")
	l.Fail("a")
	if w := l.Wait("a"); w != 0 {
		t.Fatalf("after reset: wait %v", w)
	}
}

func TestLimiterForgets(t *testing.T) {
	clock := newClock()
	l := NewLimiter(1, time.Second, time.Minute, time.Hour)
	l.now = clock.now
	l.Fail("a")
	l.Fail("a")
	if l.Wait("a") == 0 {
		t.Fatal("not locked")
	}
	clock.advance(time.Hour)
	l.Fail("a") // the old failures are forgotten: this is a free one
	if w := l.Wait("a"); w != 0 {
		t.Fatalf("old failures not forgotten: wait %v", w)
	}
	// The sweep drops idle entries.
	clock.advance(2 * time.Hour)
	l.Fail("b")
	if _, ok := l.entries["a"]; ok {
		t.Fatal("idle entry not swept")
	}
}

func TestSignInLimiter(t *testing.T) {
	clock := newClock()
	s := NewSignInLimiter()
	s.perIP.now, s.global.now = clock.now, clock.now

	// 51 tries from 51 addresses use up the global allowance without locking
	// any one address.
	for i := range 51 {
		if w := s.Attempt(fmt.Sprintf("198.51.100.%d", i)); w != 0 {
			t.Fatalf("try %d locked before the global limit: %v", i, w)
		}
	}
	if w := s.Attempt("203.0.113.1"); w != time.Second {
		t.Fatalf("global lockout = %v, want 1s", w)
	}

	// Per IP: 5 free, a sixth that locks, then nothing until the lockout ends.
	clock.advance(time.Hour)
	for i := range 6 {
		if s.Attempt("192.0.2.7") != 0 {
			t.Fatalf("try %d refused", i)
		}
	}
	if s.Attempt("192.0.2.7") != time.Second {
		t.Fatal("per-IP lockout missing")
	}
	if s.Attempt("192.0.2.8") != 0 {
		t.Fatal("another IP is locked")
	}
	s.Succeed("192.0.2.7")
	if s.Attempt("192.0.2.7") != 0 {
		t.Fatal("success did not clear the lockout")
	}

	// IPv6 addresses in one /64 share a count.
	clock.advance(time.Hour)
	for i := range 6 {
		s.Attempt(fmt.Sprintf("2001:db8:1:2::%x", i+1))
	}
	if s.Attempt("2001:db8:1:2:ffff::1") == 0 {
		t.Fatal("a new address in the same /64 is not locked")
	}
	if s.Attempt("2001:db8:1:3::1") != 0 {
		t.Fatal("another /64 is locked")
	}
}

// Concurrent tries all count, so a burst cannot slip past the limit.
func TestSignInLimiterBurst(t *testing.T) {
	s := NewSignInLimiter()
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if s.Attempt("192.0.2.9") == 0 {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if n := allowed.Load(); n != 6 {
		t.Fatalf("%d of 100 concurrent tries allowed, want 6", n)
	}
}

// New credentials give a new session key, so old sessions end.
func TestSessionKeyFollowsCredentials(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	a := NewCredentials("me", "first password").SessionKey()
	if !bytes.Equal(a, NewCredentials("me", "first password").SessionKey()) {
		t.Fatal("the key is not stable")
	}
	token, _, err := NewSessions(db, time.Hour, a).Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Credentials{NewCredentials("me", "second password"), NewCredentials("you", "first password")} {
		if err := NewSessions(db, time.Hour, c.SessionKey()).Check(ctx, token); !errors.Is(err, ErrNotFound) {
			t.Fatalf("session survived new credentials: %v", err)
		}
	}
}

func TestPrincipal(t *testing.T) {
	ctx := context.Background()
	if _, ok := PrincipalFrom(ctx); ok {
		t.Fatal("principal in empty context")
	}
	p := Principal{Via: ViaKey, KeyID: 3, KeyName: "laptop", ReadOnly: true}
	got, ok := PrincipalFrom(WithPrincipal(ctx, p))
	if !ok || got != p {
		t.Fatalf("got %+v", got)
	}
	if p.Actor() != "key:laptop" || (Principal{Via: ViaSession}).Actor() != "web" {
		t.Fatal("bad actor names")
	}
}
