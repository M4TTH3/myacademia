package auth

import "context"

// Via says how a request was authenticated.
type Via string

const (
	ViaSession Via = "session" // the browser, with a sign-in cookie
	ViaKey     Via = "key"     // an agent, with an API key
)

// Principal is who made an authenticated request.
type Principal struct {
	Via      Via
	KeyID    int64  // set when Via is ViaKey
	KeyName  string // set when Via is ViaKey
	ReadOnly bool   // a read-only API key

	// Upload marks a single-use upload key acting for the API key. It may
	// only create files in Folder or below it.
	Upload bool
	Folder string
}

// Actor names p in logs, edit leases and commit messages: "web" or "key:<name>".
func (p Principal) Actor() string {
	if p.Via == ViaKey {
		return "key:" + p.KeyName
	}
	return "web"
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal in ctx, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}
