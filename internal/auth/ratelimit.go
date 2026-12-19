package auth

import (
	"net/netip"
	"sync"
	"time"
)

// Limiter counts failures per key. After free failures each further one
// locks the key out for base, doubling up to max. A key with no failure for
// forget starts over. It is in memory only, so a restart clears it.
type Limiter struct {
	free   int
	base   time.Duration
	max    time.Duration
	forget time.Duration

	mu        sync.Mutex
	entries   map[string]*limitEntry
	lastSweep time.Time
	now       func() time.Time
}

type limitEntry struct {
	failures int
	last     time.Time // last failure
	until    time.Time // locked out until
}

// NewLimiter returns a limiter with the given policy.
func NewLimiter(free int, base, max, forget time.Duration) *Limiter {
	return &Limiter{free: free, base: base, max: max, forget: forget,
		entries: map[string]*limitEntry{}, now: time.Now}
}

// Wait returns how long key is locked out for, or 0 if it may try now.
func (l *Limiter) Wait(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil {
		return 0
	}
	if d := e.until.Sub(l.now()); d > 0 {
		return d
	}
	return 0
}

// Fail records a failure for key.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	e := l.entries[key]
	if e == nil || now.Sub(e.last) >= l.forget {
		e = &limitEntry{}
		l.entries[key] = e
	}
	e.failures++
	e.last = now
	if over := e.failures - l.free; over > 0 {
		e.until = now.Add(l.backoff(over))
	}
}

// Reset forgets key's failures.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// backoff is the lockout after the nth failure past the free ones (n ≥ 1).
func (l *Limiter) backoff(n int) time.Duration {
	d := l.base
	for i := 1; i < n && d < l.max; i++ {
		d *= 2
	}
	return min(d, l.max)
}

// sweep drops idle entries at most once a minute, so the map stays bounded.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for k, e := range l.entries {
		if now.Sub(e.last) >= l.forget && !now.Before(e.until) {
			delete(l.entries, k)
		}
	}
}

// SignInLimiter limits failed sign-ins per client IP and across all clients,
// so many addresses cannot share the guessing. The global lockout is short,
// so an attack delays the owner by at most a minute at a time.
type SignInLimiter struct {
	mu     sync.Mutex
	perIP  *Limiter
	global *Limiter
}

const globalKey = "*"

// NewSignInLimiter returns the default policy. Per IP: 5 free failures, then
// 1s doubling up to 15 minutes. Globally: 50 free, then up to 1 minute.
// Counts are forgotten after an hour without failures.
func NewSignInLimiter() *SignInLimiter {
	return &SignInLimiter{
		perIP:  NewLimiter(5, time.Second, 15*time.Minute, time.Hour),
		global: NewLimiter(50, time.Second, time.Minute, time.Hour),
	}
}

// Attempt returns how long a sign-in from ip must wait, or 0 if it may try
// now. A try counts as a failure until Succeed, so concurrent guesses cannot
// all pass before the first one fails.
func (s *SignInLimiter) Attempt(ip string) time.Duration {
	key := limitKey(ip)
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := max(s.perIP.Wait(key), s.global.Wait(globalKey)); d > 0 {
		return d
	}
	s.perIP.Fail(key)
	s.global.Fail(globalKey)
	return 0
}

// Succeed clears the failures after a correct sign-in from ip. Only the owner
// can succeed, so clearing the global count too is safe.
func (s *SignInLimiter) Succeed(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.perIP.Reset(limitKey(ip))
	s.global.Reset(globalKey)
}

// limitKey groups IPv6 clients by /64, the block one host usually has.
func limitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is6() || a.Is4In6() {
		return ip
	}
	p, _ := a.Prefix(64)
	return p.String()
}
