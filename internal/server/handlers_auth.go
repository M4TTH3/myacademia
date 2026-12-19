package server

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"myacademia/internal/auth"
)

type signInRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type signInResponse struct {
	Username  string `json:"username"`
	CSRFToken string `json:"csrfToken"`
}

// signIn checks the credentials and starts a session. Tries are rate limited
// per IP and globally, and a locked-out password is not even checked. The
// log never records the attempted username, which may be a password.
func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	// A slow body must not hold the connection open.
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
	var req signInRequest
	if !decodeJSON(w, r, 4<<10, &req) {
		return
	}
	ip := s.clientIP(r)
	if wait := s.limiter.Attempt(ip); wait > 0 {
		s.tooManyAttempts(w, r, ip, wait)
		return
	}
	if !s.creds.Match(req.Username, req.Password) {
		s.log.Warn("sign-in failed", "ip", ip)
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	s.limiter.Succeed(ip)

	token, expires, err := s.sessions.Create(r.Context())
	if err != nil {
		s.internalError(w, r, "create session", err)
		return
	}
	http.SetCookie(w, s.sessionCookie(token, expires))
	setActor(r, auth.Principal{Via: auth.ViaSession})
	s.log.Info("signed in", "ip", ip)
	writeJSON(w, http.StatusOK, signInResponse{Username: s.username, CSRFToken: auth.CSRFToken(token)})
}

func (s *Server) tooManyAttempts(w http.ResponseWriter, r *http.Request, ip string, wait time.Duration) {
	secs := int(math.Ceil(wait.Seconds()))
	s.log.Warn("sign-in rate limited", "ip", ip, "retry_after_s", secs)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, struct {
		Error             string `json:"error"`
		RetryAfterSeconds int    `json:"retryAfterSeconds"`
	}{"too many failed sign-ins; try again later", secs})
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if err := s.sessions.Delete(r.Context(), s.sessionToken(r)); err != nil {
		s.internalError(w, r, "delete session", err)
		return
	}
	http.SetCookie(w, s.sessionCookie("", time.Time{}))
	w.WriteHeader(http.StatusNoContent)
}

type meResponse struct {
	Username  string   `json:"username"`
	Via       auth.Via `json:"via"`
	KeyName   string   `json:"keyName,omitempty"`
	ReadOnly  bool     `json:"readOnly,omitempty"`
	CSRFToken string   `json:"csrfToken,omitempty"`
}

// me says who the caller is. A browser session also gets its CSRF token
// back, so a reloaded page can pick it up again.
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	resp := meResponse{Username: s.username, Via: p.Via}
	if p.Via == auth.ViaKey {
		resp.KeyName, resp.ReadOnly = p.KeyName, p.ReadOnly
	} else {
		resp.CSRFToken = auth.CSRFToken(s.sessionToken(r))
	}
	writeJSON(w, http.StatusOK, resp)
}

// sessionCookie returns the session cookie, or a deleting one for an empty
// token. Lax, not Strict, so links from other apps arrive signed in. That is
// safe because GET never changes state and changes need the CSRF token.
func (s *Server) sessionCookie(token string, expires time.Time) *http.Cookie {
	c := &http.Cookie{
		Name:     s.cookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   !s.plainHTTP,
		SameSite: http.SameSiteLaxMode,
	}
	if token == "" {
		c.MaxAge = -1
	} else {
		c.Expires = expires
		c.MaxAge = int(time.Until(expires).Seconds())
	}
	return c
}
