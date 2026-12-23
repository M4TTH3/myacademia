package server

import (
	"context"
	"errors"
	"net/http"

	"myacademia/internal/workspace"
)

// workspaceJSON is a workspace as the web app gets it.
type workspaceJSON struct {
	Session   string              `json:"session"`
	Version   int64               `json:"version"`
	Workspace workspace.Workspace `json:"workspace"`
	Left      string              `json:"left,omitempty"` // an entered session that no longer exists
}

var errNoSession = errors.New("that session no longer exists")

// getWorkspace returns the entered workspace, or with ?session= that
// session's without entering it.
func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request) {
	var out workspaceJSON
	var err error
	if id := r.URL.Query().Get("session"); id != "" {
		out, err = s.savedWorkspace(r.Context(), id)
	} else {
		out, err = s.currentWorkspace(r.Context())
	}
	if errors.Is(err, errNoSession) {
		writeJSON(w, http.StatusNotFound, problem{Error: err.Error(), Code: "not_found"})
		return
	}
	if err != nil {
		s.internalError(w, r, "get workspace", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// currentWorkspace is the entered workspace. One whose session is gone is
// left for the default one, and named in Left. It runs under the vault's
// lock, as entering does, so a rename is seen whole (its folder and its
// workspace row move together) and an enter is never undone by a stale read.
func (s *Server) currentWorkspace(ctx context.Context) (workspaceJSON, error) {
	var out workspaceJSON
	err := s.vault.Exclusive(func() error {
		session, err := s.workspaces.Current(ctx)
		if err != nil {
			return err
		}
		if session != "" && !s.learning.Exists(session) {
			out.Left, session = session, ""
			if err := s.workspaces.Enter(ctx, ""); err != nil {
				return err
			}
		}
		out.Session = session
		out.Workspace, out.Version, err = s.workspaces.Get(ctx, session)
		return err
	})
	return out, err
}

// savedWorkspace is a session's workspace as it was left.
func (s *Server) savedWorkspace(ctx context.Context, session string) (workspaceJSON, error) {
	out := workspaceJSON{Session: session}
	err := s.vault.Exclusive(func() error {
		if !s.learning.Exists(session) {
			return errNoSession
		}
		var err error
		out.Workspace, out.Version, err = s.workspaces.Get(ctx, session)
		return err
	})
	return out, err
}

type putWorkspaceRequest struct {
	Session     string              `json:"session"`
	BaseVersion int64               `json:"baseVersion"`
	Workspace   workspace.Workspace `json:"workspace"`
}

// putWorkspace saves a workspace over the version it was based on. A stale
// base gets 409 with the saved one, for the app to redo its changes on.
func (s *Server) putWorkspace(w http.ResponseWriter, r *http.Request) {
	var req putWorkspaceRequest
	if !decodeJSON(w, r, 128<<10, &req) {
		return
	}
	ctx := r.Context()
	var version int64
	var saved workspaceJSON
	err := s.vault.Exclusive(func() error {
		if req.Session != "" && !s.learning.Exists(req.Session) {
			// A save sent just before a rename reached the app goes to the
			// new name. Its version is behind, so the app redoes it there.
			to := s.workspaces.Renamed(req.Session)
			if to == "" || !s.learning.Exists(to) {
				return errNoSession
			}
			req.Session = to
		}
		var err error
		version, err = s.workspaces.Put(ctx, req.Session, req.BaseVersion, req.Workspace)
		if errors.Is(err, workspace.ErrStale) {
			saved.Session = req.Session
			if saved.Workspace, saved.Version, err = s.workspaces.Get(ctx, req.Session); err == nil {
				err = workspace.ErrStale
			}
		}
		return err
	})
	switch {
	case errors.Is(err, errNoSession):
		writeJSON(w, http.StatusNotFound, problem{Error: err.Error(), Code: "not_found"})
	case errors.Is(err, workspace.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error(), Code: "bad_request"})
	case errors.Is(err, workspace.ErrStale):
		writeJSON(w, http.StatusConflict, struct {
			problem
			workspaceJSON
		}{problem{Error: "the workspace changed since the version sent", Code: "stale"}, saved})
	case err != nil:
		s.internalError(w, r, "put workspace", err)
	default:
		writeJSON(w, http.StatusOK, map[string]int64{"version": version})
	}
}

type enterRequest struct {
	Session string `json:"session"`
}

// enterWorkspace switches to a session's workspace, "" for the default one.
// Entering a session also records your changes in it, and leaving stops
// that. enterMu keeps two windows doing this at once from leaving edits
// recorded in a session not in use.
func (s *Server) enterWorkspace(w http.ResponseWriter, r *http.Request) {
	var req enterRequest
	if !decodeJSON(w, r, 4<<10, &req) {
		return
	}
	ctx := r.Context()
	s.enterMu.Lock()
	defer s.enterMu.Unlock()
	var prev string
	err := s.vault.Exclusive(func() error {
		if req.Session != "" && !s.learning.Exists(req.Session) {
			return errNoSession
		}
		var err error
		if prev, err = s.workspaces.Current(ctx); err != nil {
			return err
		}
		return s.workspaces.Enter(ctx, req.Session)
	})
	if errors.Is(err, errNoSession) {
		writeJSON(w, http.StatusNotFound, problem{Error: err.Error(), Code: "not_found"})
		return
	}
	if err != nil {
		s.internalError(w, r, "enter workspace", err)
		return
	}
	if err := s.learning.Attach(ctx, actor(r), req.Session); err != nil {
		// Recording did not follow, so neither does the workspace.
		if undo := s.workspaces.Enter(context.WithoutCancel(ctx), prev); undo != nil {
			s.log.Error("enter workspace: undo", "err", undo)
		}
		s.vaultError(w, r, "record in session", err)
		return
	}
	out, err := s.currentWorkspace(ctx)
	if err != nil {
		s.internalError(w, r, "get workspace", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
