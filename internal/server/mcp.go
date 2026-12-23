package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"runtime/debug"
	"strings"
	"unicode/utf8"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	mcpskills "github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/auth"
	"myacademia/internal/skills"
	"myacademia/internal/vault"
)

// The MCP endpoint at /mcp is Claude's door: the official Go SDK in stateless
// Streamable HTTP mode. Every request needs an API key as a bearer token. A
// read-only key gets a server that has only the read tools, and every write
// tool checks the key again.

// principalKey holds the caller's auth.Principal in the SDK's TokenInfo, and
// originKey the server's address as the caller reached it.
const (
	principalKey = "principal"
	originKey    = "origin"
)

// newMCP builds the handler for /mcp.
func (s *Server) newMCP() http.Handler {
	full := s.newMCPServer(false)
	readOnly := s.newMCPServer(true)
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if p, ok := principalFromToken(mcpauth.TokenInfoFromContext(r.Context())); ok && !p.ReadOnly {
			return full
		}
		return readOnly
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// Its messages can quote request bodies, so they are dropped.
		Logger: slog.New(slog.DiscardHandler),
		// That check is for unauthenticated local servers. Here every request
		// needs a key, which a rebinding page cannot have, and a reverse proxy
		// on the same host sends the public Host header.
		DisableLocalhostProtection: true,
	})
	return mcpauth.RequireBearerToken(s.verifyKey, &mcpauth.RequireBearerTokenOptions{AllowMissingExpiration: true})(h)
}

// verifyKey checks an API key for the SDK's bearer-token middleware.
func (s *Server) verifyKey(ctx context.Context, token string, r *http.Request) (*mcpauth.TokenInfo, error) {
	key, err := s.keys.Authenticate(ctx, token)
	if errors.Is(err, auth.ErrNotFound) {
		return nil, mcpauth.ErrInvalidToken
	}
	if err != nil {
		s.log.Error("authenticate key", "route", r.Pattern, "err", err.Error())
		return nil, errors.New("internal error")
	}
	p := auth.Principal{Via: auth.ViaKey, KeyID: key.ID, KeyName: key.Name, ReadOnly: key.ReadOnly}
	setActor(r, p)
	return &mcpauth.TokenInfo{UserID: p.Actor(), Extra: map[string]any{principalKey: p, originKey: s.publicOrigin(r)}}, nil
}

func principalFromToken(ti *mcpauth.TokenInfo) (auth.Principal, bool) {
	if ti == nil {
		return auth.Principal{}, false
	}
	p, ok := ti.Extra[principalKey].(auth.Principal)
	return p, ok && p.Via == auth.ViaKey
}

// newMCPServer builds the MCP server with the vault tools and served skills.
func (s *Server) newMCPServer(readOnly bool) *mcp.Server {
	caps := &mcp.ServerCapabilities{}
	caps.AddExtension(mcpskills.ExtensionID, nil)
	instructions := mcpInstructions
	if readOnly {
		instructions += mcpReadOnlyNote
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "myacademia", Title: "myacademia", Version: "1.0.0"}, &mcp.ServerOptions{
		Instructions: instructions,
		Capabilities: caps,
		Logger:       slog.New(slog.DiscardHandler),
		// Results hold the user's notes, so no shared cache may keep them.
		SetCacheable: func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) { c.CacheScope = "private" },
	})
	s.addTools(srv, readOnly)
	s.addSlideTool(srv)
	s.addScheduleTools(srv, readOnly)
	s.addSessionTools(srv, readOnly)
	s.addStatusTool(srv)
	s.addShowTools(srv, readOnly)
	srv.AddReceivingMiddleware(s.visitMiddleware)
	if !readOnly {
		srv.AddReceivingMiddleware(s.connectMiddleware)
	}
	// Added last, so it wraps all the others.
	srv.AddReceivingMiddleware(s.recoverMiddleware)

	// Skill files are read as resources under skill://<name>/<path>.
	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "skill://{name}/{+path}",
		Name:        "skill-file",
		Description: "A file of a skill in the vault's Skills folder.",
	}, s.readSkillResource)
	err := mcpskills.AddHandlers(srv, &mcpskills.Handlers{
		List: s.listSkillsMCP,
		Get:  s.getSkillMCP,
	}, nil)
	if err != nil {
		panic(err) // only for missing handlers
	}
	return srv
}

// recoverMiddleware turns a panic in a handler, or in a vault observer a
// tool's write ran, into an internal error. The SDK serves each request in a
// goroutine the HTTP recovery in logRequests cannot reach.
func (s *Server) recoverMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
		defer func() {
			if v := recover(); v != nil {
				// The value could hold request data: only its type is logged, or a runtime error.
				what := fmt.Sprintf("%T", v)
				if re, ok := v.(runtime.Error); ok {
					what = re.Error()
				}
				s.log.Error("panic", "route", "/mcp", "method", method, "panic", what, "stack", string(debug.Stack()))
				res, err = nil, errInternal
			}
		}()
		return next(ctx, method, req)
	}
}

func (s *Server) listSkillsMCP(ctx context.Context, _ *mcpskills.ListSkillsRequest) (*mcpskills.ListSkillsResult, error) {
	all, err := skills.List(s.vault)
	if err != nil {
		s.log.Error("list skills", "route", "/mcp", "err", err.Error())
		return nil, errors.New("internal error")
	}
	out := []*mcpskills.Skill{}
	for _, sk := range all {
		if sk.Served() {
			out = append(out, sk.Entry())
		}
	}
	// Skills are edited in the app, so a client should ask again each time.
	return &mcpskills.ListSkillsResult{Skills: out, Cacheable: mcp.Cacheable{TTLMs: 0, CacheScope: "private"}}, nil
}

func (s *Server) getSkillMCP(ctx context.Context, req *mcpskills.GetSkillRequest) (*mcpskills.GetSkillResult, error) {
	name, rel, ok := skills.ParseURI(req.Params.URI)
	if !ok || rel != skills.MainFile {
		return nil, nil
	}
	sk, err := skills.Get(s.vault, name)
	if errors.Is(err, skills.ErrNotFound) || (err == nil && !sk.Served()) {
		return nil, nil
	}
	if err != nil {
		s.log.Error("get skill", "route", "/mcp", "err", err.Error())
		return nil, errors.New("internal error")
	}
	return &mcpskills.GetSkillResult{Skill: sk.Entry(), Cacheable: mcp.Cacheable{TTLMs: 0, CacheScope: "private"}}, nil
}

// readSkillResource serves one file of a served skill. Only files in the
// skill's manifest are served.
func (s *Server) readSkillResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	uri := req.Params.URI
	name, rel, ok := skills.ParseURI(uri)
	if !ok {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	sk, err := skills.Get(s.vault, name)
	if err != nil || !sk.Served() {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	f, ok := sk.File(rel)
	if !ok {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	b, _, err := s.readAll(f.Path, maxSkillFile)
	if err != nil {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	content := &mcp.ResourceContents{URI: uri, MIMEType: mimeOf(f.Path)}
	if vault.KindOf(f.Path).IsText() && utf8.Valid(b) {
		content.Text = string(b)
	} else {
		content.Blob = b
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{content}}, nil
}

const maxSkillFile = 16 << 20

// mimeOf is the content type of a vault file without its parameters.
func mimeOf(p string) string {
	t, _, _ := strings.Cut(vault.ContentType(p), ";")
	return t
}

// mcpInstructions is sent to every client at connect time. Clients have cut
// it at 2,048 characters, so a test keeps it and the notes added under that.
const mcpInstructions = `The user's study vault: markdown notes, slides (PDF) and images in folders. Paths are relative to the vault root, like "Fall 2026/CS451/Q&A.md".

Finding: search first. It covers notes, slide text, each course's Q&A.md (what the user asked before) and session recaps, and returns places: a file with lines or a page. Read only those with read_file (offset, limit), not the whole note. If a place is missing, search again with the words a note would use. Deadlines are in query_schedule.

Notes are CommonMark with GitHub tables and task lists. Everything else is a plugin call, never Obsidian syntax: {link}` + "`Note#Heading`" + ` links by file name, {embed}` + "`deck.pdf#page=7`" + ` shows a slide, {math}` + "`x^2`" + ` is inline LaTeX, a ` + "```{math}" + ` block is display math, :::{callout:tip} Title ... ::: is a callout, and {due}` + "`2026-10-26`" + `, {done} and {time}` + "`16:00`" + ` date tasks. A write with new syntax problems is refused and says what to write instead.

Changing: write_file and edit_file need baseHash from your last read. conflict means the file changed, usually by the user: read it again and redo your change on the new text. busy means the user has it open in the editor: wait.

Skills: before you work in the vault, load how-i-learn (the user's preferences) and using-the-vault. If your client has no skills from this server, use get_skill. Load session-recap and session-notes when the talk turns into a run of questions to learn something.

Beside the user: viewing says what they have open, for "this slide" or "here". show opens a file at a slide or heading in front of them.

status says what changed since you were last here. Call it when a conversation picks up earlier work.`

const mcpReadOnlyNote = `

This API key is read-only: you can read and search the vault and its sessions but not change them.`
