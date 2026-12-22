package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"myacademia/internal/history"
	"myacademia/internal/sessions"
	"myacademia/internal/vault"
)

const maxVersions = 500

// fileHistory lists the committed versions of a file, newest first.
func (s *Server) fileHistory(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	vs, err := s.history.Repo().Versions(r.Context(), p, maxVersions)
	if err != nil {
		s.internalError(w, r, "list versions", err)
		return
	}
	out := make([]fileVersion, len(vs))
	for i, v := range vs {
		out[i] = fileVersion{ID: v.ID, Time: v.Time, Path: v.Path}
		out[i].Title, out[i].Changes = v.Said()
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": p, "versions": out})
}

type fileVersion struct {
	ID      string           `json:"id"`
	Time    time.Time        `json:"time"`
	Path    string           `json:"path"`
	Title   string           `json:"title"`
	Changes []history.Change `json:"changes"`
}

// oldVersion serves a file as it was in a version, like /api/raw/.
func (s *Server) oldVersion(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	// Staged in state/tmp (0600) so Range works, and removed once served.
	tmp, err := os.CreateTemp(s.tempDir, "version-*")
	if err != nil {
		s.internalError(w, r, "temp file", err)
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	if err := s.history.Repo().Show(r.Context(), r.PathValue("id"), p, io.MultiWriter(tmp, h)); err != nil {
		s.vaultError(w, r, "read version", err)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		s.internalError(w, r, "temp file", err)
		return
	}
	// No Last-Modified: the temp file's time says nothing about the version.
	serveContent(w, r, p, tmp, time.Time{}, hex.EncodeToString(h.Sum(nil)), r.URL.Query().Get("download") == "1")
}

type restoreRequest struct {
	Version  string `json:"version"`
	BaseHash string `json:"baseHash"`
}

// restore writes a file's content from an old version back as a new
// change, through the normal write path (base hash, leases, history). The
// file may have had another name in it.
func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	var req restoreRequest
	if !decodeJSON(w, r, 4<<10, &req) {
		return
	}
	short := req.Version[:min(12, len(req.Version))]
	from, err := s.history.Repo().PathIn(r.Context(), req.Version, p, maxVersions)
	if err != nil {
		s.vaultError(w, r, "restore", err)
		return
	}
	out, err := s.vault.WriteFunc(r.Context(), actor(r), p, req.BaseHash, vault.OpRestore, short, func(w io.Writer) error {
		return s.history.Repo().Show(r.Context(), req.Version, from, w)
	})
	if err != nil {
		s.vaultError(w, r, "restore", err)
		return
	}
	s.touched(r.Context(), actor(r), out.Path, sessions.Edited)
	writeJSON(w, http.StatusOK, map[string]any{"file": out, "restoredFrom": req.Version})
}

type checkpointRequest struct {
	Message string `json:"message"`
}

const maxCheckpointMessage = 2000

// checkpoint commits the vault now with the user's message as the title.
// Nothing is committed if nothing changed.
func (s *Server) checkpoint(w http.ResponseWriter, r *http.Request) {
	var req checkpointRequest
	if !decodeJSON(w, r, 16<<10, &req) {
		return
	}
	msg := strings.TrimSpace(req.Message)
	if !validMessage(msg) {
		writeError(w, http.StatusBadRequest, "message must be 1 to 2000 characters of text")
		return
	}
	id, err := s.history.Commit(r.Context(), msg)
	if err != nil {
		s.internalError(w, r, "checkpoint", err)
		return
	}
	s.log.Info("checkpoint", "committed", id != "", "commit", id)
	writeJSON(w, http.StatusOK, map[string]any{"committed": id != "", "id": id})
}

// validMessage needs no UTF-8 check: JSON decoding already replaced invalid bytes.
func validMessage(m string) bool {
	if m == "" || utf8.RuneCountInString(m) > maxCheckpointMessage {
		return false
	}
	for _, c := range m {
		if unicode.IsControl(c) && c != '\n' && c != '\t' {
			return false
		}
	}
	return true
}

// repoState says where the history is pushed and how the last push went.
// The URL is empty when it is not pushed.
func (s *Server) repoState(w http.ResponseWriter, r *http.Request) {
	state := history.MirrorState{}
	if m := s.history.Mirror(); m != nil {
		state = m.State()
	}
	writeJSON(w, http.StatusOK, state)
}
