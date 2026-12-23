// Package server is the HTTP side of myacademia: the JSON API under /api/,
// sign-in, and the prebuilt frontend.
//
// Every route is listed once in the routes table with its access level.
package server

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"myacademia/internal/auth"
	"myacademia/internal/history"
	"myacademia/internal/index"
	"myacademia/internal/lease"
	"myacademia/internal/pdf"
	"myacademia/internal/schedule"
	"myacademia/internal/sessions"
	"myacademia/internal/vault"
	"myacademia/internal/workspace"
)

// Options configures a Server. PlainHTTP and TrustedProxies are optional.
type Options struct {
	Logger      *slog.Logger
	Username    string
	Credentials auth.Credentials
	Sessions    *auth.Sessions
	Keys        *auth.Keys
	Limiter     *auth.SignInLimiter
	FrontendDir string

	Vault      *vault.Vault
	Index      *index.Index
	History    *history.History
	Leases     *lease.Store
	Schedule   *schedule.Store
	Learning   *sessions.Store // learning sessions, not sign-in sessions
	Workspaces *workspace.Store
	TempDir    string       // private scratch space (state/tmp) for old versions being served
	PDF        *pdf.Poppler // reads slides. Nil, or without poppler, the slides tool says so

	// PlainHTTP is for local development without TLS. The session cookie
	// loses Secure and its __Host- prefix, and HSTS is not sent.
	PlainHTTP bool

	// TrustedProxies are reverse proxies whose X-Forwarded-For is believed.
	TrustedProxies []netip.Prefix
}

// Server serves the API and the frontend. It is an http.Handler.
type Server struct {
	log            *slog.Logger
	username       string
	creds          auth.Credentials
	sessions       *auth.Sessions
	keys           *auth.Keys
	limiter        *auth.SignInLimiter
	frontend       *os.Root
	plainHTTP      bool
	trustedProxies []netip.Prefix
	cookieName     string
	handler        http.Handler

	vault      *vault.Vault
	index      *index.Index
	history    *history.History
	leases     *lease.Store
	schedule   *schedule.Store
	learning   *sessions.Store
	workspaces *workspace.Store
	tempDir    string
	pdf        *pdf.Poppler
	hub        *eventHub
	heartbeat  time.Duration
	shows      showDesk
	showWait   time.Duration
	views      viewBoard
	mcp        http.Handler

	untrustedXFF sync.Once
	// enterMu keeps the workspace in use and the session recording edits in step.
	enterMu sync.Mutex
}

// New builds a Server. The frontend directory must exist and hold index.html.
func New(o Options) (*Server, error) {
	if o.Logger == nil || o.Sessions == nil || o.Keys == nil || o.Limiter == nil ||
		o.Vault == nil || o.Index == nil || o.History == nil || o.Leases == nil || o.Schedule == nil || o.Learning == nil ||
		o.Workspaces == nil || o.TempDir == "" {
		return nil, errors.New("server: missing a required option")
	}
	if o.Username == "" {
		return nil, errors.New("server: empty username")
	}
	root, err := os.OpenRoot(o.FrontendDir)
	if err != nil {
		return nil, fmt.Errorf("frontend directory: %w", err)
	}
	if st, err := root.Stat("index.html"); err != nil || !st.Mode().IsRegular() {
		root.Close()
		return nil, fmt.Errorf("frontend directory %s has no index.html", filepath.Clean(o.FrontendDir))
	}

	s := &Server{
		log:            o.Logger,
		username:       o.Username,
		creds:          o.Credentials,
		sessions:       o.Sessions,
		keys:           o.Keys,
		limiter:        o.Limiter,
		frontend:       root,
		plainHTTP:      o.PlainHTTP,
		trustedProxies: o.TrustedProxies,
		cookieName:     "__Host-academia_session",
		vault:          o.Vault,
		index:          o.Index,
		history:        o.History,
		leases:         o.Leases,
		schedule:       o.Schedule,
		learning:       o.Learning,
		workspaces:     o.Workspaces,
		tempDir:        o.TempDir,
		pdf:            o.PDF,
		hub:            newEventHub(),
		heartbeat:      eventHeartbeat,
		showWait:       showWait,
	}
	if s.pdf == nil {
		s.pdf = &pdf.Poppler{}
	}
	o.Vault.Observe(s.shows.follow)
	o.Vault.Observe(s.views.follow)
	o.Vault.Observe(s.hub.publish)
	s.mcp = s.newMCP()
	if o.PlainHTTP {
		// Browsers reject __Host- cookies without Secure.
		s.cookieName = "academia_session"
	}

	mux := http.NewServeMux()
	for _, rt := range routes {
		mux.Handle(rt.pattern, s.guard(rt))
	}

	// Refuses cross-site browser requests on top of the CSRF token. Agents
	// send neither Sec-Fetch-Site nor Origin and pass.
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, "cross-origin request refused")
	}))

	s.handler = s.logRequests(s.securityHeaders(cop.Handler(mux)))
	return s, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Close ends the event streams and releases the frontend directory.
func (s *Server) Close() error {
	s.hub.close()
	return s.frontend.Close()
}

// access is what a route requires of the caller.
type access int

const (
	public      access = iota
	signedIn           // a browser session or an API key
	sessionOnly        // a browser session, API keys get 403
	uploadable         // signedIn, or a single-use upload key
	keyOnly            // an API key, checked by the MCP SDK's bearer middleware in the handler
)

type route struct {
	pattern string
	access  access
	handle  func(*Server, http.ResponseWriter, *http.Request)
}

// routes is every endpoint the server has. For signedIn, sessionOnly and
// uploadable routes, guard also refuses read-only keys and missing CSRF
// tokens on state-changing methods.
var routes = []route{
	{"GET /api/health", public, (*Server).health},
	{"POST /api/auth/signin", public, (*Server).signIn},
	{"POST /api/auth/signout", sessionOnly, (*Server).signOut},
	{"GET /api/auth/me", signedIn, (*Server).me},
	{"GET /api/keys", sessionOnly, (*Server).listKeys},
	{"POST /api/keys", sessionOnly, (*Server).createKey},
	{"DELETE /api/keys/{id}", sessionOnly, (*Server).revokeKey},

	// Vault files. {path...} is a vault path, checked by vault.Clean and
	// resolved through an os.Root. Every read is a GET, so read-only keys
	// can read everything and change nothing.
	{"GET /api/files/{path...}", signedIn, (*Server).getFile},
	{"PUT /api/files/{path...}", signedIn, (*Server).putFile},
	{"DELETE /api/files/{path...}", signedIn, (*Server).deleteFile},
	{"POST /api/folders/{path...}", signedIn, (*Server).createFolder},
	{"POST /api/move", signedIn, (*Server).move},
	{"GET /api/tree", signedIn, (*Server).tree},
	{"GET /api/raw/{path...}", signedIn, (*Server).raw},
	{"GET /api/demo/{path...}", sessionOnly, (*Server).demo},
	{"GET /api/download/{path...}", signedIn, (*Server).download},
	{"GET /api/backup", signedIn, (*Server).backup},
	{"POST /api/upload/{path...}", uploadable, (*Server).upload},
	{"PUT /api/leases/{path...}", signedIn, (*Server).acquireLease},
	{"DELETE /api/leases/{path...}", signedIn, (*Server).releaseLease},

	// Index.
	{"GET /api/search", signedIn, (*Server).search},
	{"GET /api/links/{path...}", signedIn, (*Server).links},

	// History.
	{"GET /api/history/{path...}", signedIn, (*Server).fileHistory},
	{"GET /api/versions/{id}/{path...}", signedIn, (*Server).oldVersion},
	{"POST /api/restore/{path...}", signedIn, (*Server).restore},
	{"POST /api/checkpoint", signedIn, (*Server).checkpoint},
	{"GET /api/repo", signedIn, (*Server).repoState},

	{"GET /api/events", signedIn, (*Server).events},

	// The schedule parsed from each Schedule.md, and edits to single items.
	// Adding items and calendar sync are MCP tools only.
	{"GET /api/schedule", signedIn, (*Server).getSchedule},
	{"POST /api/schedule/items/{id}", signedIn, (*Server).updateScheduleItem},

	// Learning sessions: folders under Sessions/ with what they touched and
	// a recap. "current" is the session the caller's changes are recorded in.
	{"GET /api/sessions", signedIn, (*Server).listSessions},
	{"GET /api/sessions/{id}", signedIn, (*Server).getSession},
	{"POST /api/sessions/{id}/aliases", signedIn, (*Server).setAliases},

	// The web app's tabs and panes, kept per learning session.
	{"GET /api/workspace", sessionOnly, (*Server).getWorkspace},
	{"PUT /api/workspace", sessionOnly, (*Server).putWorkspace},
	{"POST /api/workspace/enter", sessionOnly, (*Server).enterWorkspace},

	// What Claude asked to show, taken by the window that opens it, and what
	// each window shows, for Claude to ask.
	{"POST /api/show/{id}/claim", sessionOnly, (*Server).claimShow},
	{"PUT /api/viewing", sessionOnly, (*Server).putViewing},

	// Skills and Claude's MCP door. Every MCP call is a POST, so read-only
	// keys reach /mcp and get a server with only the read tools.
	{"GET /api/skills", signedIn, (*Server).listSkills},
	{"POST /api/skills/{name}/reset", signedIn, (*Server).resetSkill},
	{"/mcp", keyOnly, (*Server).serveMCP},

	{"/api/", public, (*Server).apiNotFound},
	{"/", public, (*Server).static},
}

// Routes returns every route pattern, for tests that must cover them all.
func Routes() []string {
	out := make([]string, len(routes))
	for i, rt := range routes {
		out[i] = rt.pattern
	}
	return out
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "no such endpoint")
}
