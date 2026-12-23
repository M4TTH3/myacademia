package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"myacademia/internal/auth"
)

// requestInfo lets inner handlers tell the request log who the caller was.
type requestInfo struct{ actor string }

type requestInfoKey struct{}

// logRequests writes one line per request and turns a panic into a 500.
// It never records the query string, headers or bodies, so credentials,
// cookies and sign-in bodies cannot reach the log.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		s.warnUntrustedXFF(r)
		info := &requestInfo{actor: "anonymous"}
		r = r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, info))
		rec := &statusRecorder{ResponseWriter: w}

		defer func() {
			v := recover()
			if v != nil && v != http.ErrAbortHandler {
				// The panic value could hold request data, so only its type is logged.
				what := fmt.Sprintf("%T", v)
				if re, ok := v.(runtime.Error); ok {
					what = re.Error()
				}
				s.log.Error("panic", "route", r.Pattern, "panic", what, "stack", string(debug.Stack()))
				if rec.wroteHeader {
					v = http.ErrAbortHandler // a started response must not look complete
				} else {
					writeError(rec, http.StatusInternalServerError, "internal error")
					v = nil
				}
			}
			level := slog.LevelInfo
			if rec.status >= 500 {
				level = slog.LevelError
			}
			s.log.LogAttrs(r.Context(), level, "request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("route", r.Pattern),
				slog.Int("status", rec.status),
				slog.Int64("bytes", rec.bytes),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
				slog.String("ip", s.clientIP(r)),
				slog.String("actor", info.actor),
			)
			if v != nil {
				panic(v)
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status, r.wroteHeader = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// ReadFrom keeps net/http's sendfile path for served files.
func (r *statusRecorder) ReadFrom(src io.Reader) (int64, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := io.Copy(r.ResponseWriter, src)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach Flush and deadlines.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// appCSP is the policy for the app itself. frame-src 'self' lets it show
// vault HTML, which is served with SandboxCSP or DemoCSP.
const appCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; " +
	"font-src 'self'; connect-src 'self'; worker-src 'self' blob:; frame-src 'self'; " +
	"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// SandboxCSP is the policy for HTML and SVG from the vault. Without
// allow-same-origin the document gets an opaque origin and no scripts, so it
// cannot use the app's session. Never add allow-same-origin.
const SandboxCSP = "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; frame-ancestors 'self'"

// securityHeaders sets defaults on every response. serveContent overrides
// the CSP and X-Frame-Options for vault HTML and SVG.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", appCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if !s.plainHTTP {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// csrfHeader carries the CSRF token on state-changing cookie requests.
const csrfHeader = "X-CSRF-Token"

// guard enforces a route's access level.
func (s *Server) guard(rt route) http.Handler {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { rt.handle(s, w, r) })
	if rt.access == public || rt.access == keyOnly {
		return h
	}
	return s.requireAuth(rt.access, h)
}

// requireAuth signs the request in by API key, upload key or session cookie.
// An Authorization header decides alone: a bad key fails even with a good
// cookie. An upload key works only on uploadable routes, and only once.
func (s *Server) requireAuth(level access, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		unsafe := !isSafeMethod(r.Method)
		var p auth.Principal

		if header := r.Header.Get("Authorization"); header != "" {
			var err error = auth.ErrNotFound
			token, ok := bearerToken(header)
			upload := ok && strings.HasPrefix(token, auth.UploadPrefix)
			switch {
			case upload && level == uploadable:
				var up auth.Upload
				up, err = s.keys.ClaimUpload(ctx, token)
				p = auth.Principal{Via: auth.ViaKey, KeyID: up.Key.ID, KeyName: up.Key.Name, Upload: true, Folder: up.Folder}
			case ok && !upload:
				var key auth.Key
				key, err = s.keys.Authenticate(ctx, token)
				p = auth.Principal{Via: auth.ViaKey, KeyID: key.ID, KeyName: key.Name, ReadOnly: key.ReadOnly}
			}
			if errors.Is(err, auth.ErrNotFound) {
				w.Header().Set("WWW-Authenticate", "Bearer")
				msg := "invalid API key"
				if upload {
					msg = "invalid upload key: it is unknown, used, expired or not for this route. Get a new one with the upload_key tool"
				}
				writeError(w, http.StatusUnauthorized, msg)
				return
			}
			if err != nil {
				s.internalError(w, r, "authenticate key", err)
				return
			}
			setActor(r, p)
			if level == sessionOnly {
				writeError(w, http.StatusForbidden, "this needs a signed-in browser session; API keys cannot use it")
				return
			}
			if unsafe && p.ReadOnly {
				writeError(w, http.StatusForbidden, "this API key is read-only")
				return
			}
		} else {
			token := s.sessionToken(r)
			err := s.sessions.Check(ctx, token)
			if errors.Is(err, auth.ErrNotFound) {
				writeError(w, http.StatusUnauthorized, "sign-in required")
				return
			}
			if err != nil {
				s.internalError(w, r, "check session", err)
				return
			}
			p = auth.Principal{Via: auth.ViaSession}
			setActor(r, p)
			if unsafe && !auth.CheckCSRF(token, r.Header.Get(csrfHeader)) {
				writeError(w, http.StatusForbidden, "missing or invalid CSRF token")
				return
			}
		}

		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(ctx, p)))
	})
}

func setActor(r *http.Request, p auth.Principal) {
	if info, ok := r.Context().Value(requestInfoKey{}).(*requestInfo); ok {
		info.actor = p.Actor()
	}
}

// actor names the caller for leases and history: "web" or "key:<name>".
func actor(r *http.Request) string {
	p, _ := auth.PrincipalFrom(r.Context())
	return p.Actor()
}

func bearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

func (s *Server) sessionToken(r *http.Request) string {
	c, err := r.Cookie(s.cookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}
