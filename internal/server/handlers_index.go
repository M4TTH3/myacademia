package server

import (
	"net/http"
	"strconv"
)

// search is full-text search (kind=text) or the quick switcher's name
// search (kind=name). The query is in the query string, so it is never logged.
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 20
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "limit must be a positive number")
			return
		}
		limit = min(n, 100)
	}
	text := q.Get("q")
	var hits any
	var err error
	switch q.Get("kind") {
	case "", "text":
		hits, err = s.index.Search(r.Context(), text, limit)
	case "name":
		hits, err = s.index.FindNames(r.Context(), text, limit)
	default:
		writeError(w, http.StatusBadRequest, "kind must be text or name")
		return
	}
	if err != nil {
		// SQLite's message could quote the query, so none of it is logged.
		s.log.Error("search failed", "route", r.Pattern)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": hits})
}

func (s *Server) links(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	if _, err := s.vault.Stat(p); err != nil {
		s.vaultError(w, r, "stat", err)
		return
	}
	out, back, err := s.index.Links(r.Context(), p)
	if err != nil {
		s.internalError(w, r, "links", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": p, "links": out, "backlinks": back})
}

func (s *Server) rebuildIndex(w http.ResponseWriter, r *http.Request) {
	st, err := s.index.Rebuild(r.Context())
	if err != nil {
		s.internalError(w, r, "rebuild index", err)
		return
	}
	if err := s.schedule.Reconcile(r.Context()); err != nil {
		s.internalError(w, r, "reconcile schedule", err)
		return
	}
	s.log.Info("index rebuilt", "files", st.Files)
	writeJSON(w, http.StatusOK, st)
}
