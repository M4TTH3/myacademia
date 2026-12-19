package server

import (
	"errors"
	"net/http"

	"myacademia/internal/sessions"
	"myacademia/internal/skills"
	"myacademia/internal/vault"
)

// listSessions lists every session, most recent first, or with ?file= the
// sessions that touched that file. current is the session the caller's
// changes are recorded in, "" for none.
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	var list []sessions.Session
	var err error
	if f := r.URL.Query().Get("file"); f != "" {
		p, cerr := vault.Clean(f)
		if cerr != nil || p == "" {
			writeJSON(w, http.StatusBadRequest, badPath)
			return
		}
		list, err = s.learning.Touching(r.Context(), p)
	} else {
		list, err = s.learning.List(r.Context())
	}
	if err != nil {
		s.vaultError(w, r, "list sessions", err)
		return
	}
	current, err := s.learning.Current(r.Context(), actor(r))
	if err != nil {
		s.vaultError(w, r, "current session", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list, "current": current})
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	d, err := s.learning.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.vaultError(w, r, "get session", err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type aliasesRequest struct {
	Aliases []struct {
		Path  string `json:"path"`
		Alias string `json:"alias"`
	} `json:"aliases"`
}

// setAliases renames files in the session view. Nothing on disk moves.
func (s *Server) setAliases(w http.ResponseWriter, r *http.Request) {
	var req aliasesRequest
	if !decodeJSON(w, r, 256<<10, &req) {
		return
	}
	if len(req.Aliases) == 0 {
		writeJSON(w, http.StatusBadRequest, problem{Error: "aliases is required", Code: "bad_request"})
		return
	}
	aliases := map[string]string{}
	for _, a := range req.Aliases {
		aliases[a.Path] = a.Alias
	}
	d, err := s.learning.SetAliases(r.Context(), actor(r), r.PathValue("id"), aliases)
	if err != nil {
		s.vaultError(w, r, "set aliases", err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type attachRequest struct {
	Session string `json:"session"`
}

// attachSession records the caller's later changes in a session, or stops
// with "". The web app uses it to attach the user's own edits.
func (s *Server) attachSession(w http.ResponseWriter, r *http.Request) {
	var req attachRequest
	if !decodeJSON(w, r, 4<<10, &req) {
		return
	}
	if err := s.learning.Attach(r.Context(), actor(r), req.Session); err != nil {
		s.vaultError(w, r, "attach session", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"current": req.Session})
}

// resetSkill writes a built-in skill's default back.
func (s *Server) resetSkill(w http.ResponseWriter, r *http.Request) {
	out, err := skills.Reset(r.Context(), s.vault, actor(r), r.PathValue("name"))
	if errors.Is(err, skills.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, problem{Error: "no built-in skill has that name", Code: "not_found"})
		return
	}
	if err != nil {
		s.vaultError(w, r, "reset skill", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// describeSessionError maps the sessions' own errors. Their messages are fixed.
func describeSessionError(err error) (int, problem, bool) {
	var ie *sessions.InputError
	switch {
	case errors.As(err, &ie):
		return http.StatusBadRequest, problem{Error: ie.Msg, Code: "bad_request"}, true
	case errors.Is(err, sessions.ErrNotFound), errors.Is(err, sessions.ErrNone):
		return http.StatusNotFound, problem{Error: "no such session", Code: "not_found"}, true
	case errors.Is(err, sessions.ErrExists):
		return http.StatusConflict, problem{Error: "a session with that title exists", Code: "exists"}, true
	case errors.Is(err, sessions.ErrBroken):
		return http.StatusConflict, problem{Error: "the session's session.yaml could not be read", Code: "broken"}, true
	case errors.Is(err, vault.ErrProtected):
		return http.StatusForbidden, problem{Error: "this file is built in: it cannot be deleted, moved or saved empty", Code: "protected"}, true
	}
	return 0, problem{}, false
}
