package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"myacademia/internal/auth"
)

// keyJSON is how a key is listed. It never includes the token.
type keyJSON struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	ReadOnly   bool       `json:"readOnly"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

func toKeyJSON(k auth.Key) keyJSON {
	j := keyJSON{ID: k.ID, Name: k.Name, ReadOnly: k.ReadOnly, CreatedAt: k.CreatedAt.UTC()}
	if !k.LastUsedAt.IsZero() {
		t := k.LastUsedAt.UTC()
		j.LastUsedAt = &t
	}
	return j
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.keys.List(r.Context())
	if err != nil {
		s.internalError(w, r, "list keys", err)
		return
	}
	out := make([]keyJSON, len(keys))
	for i, k := range keys {
		out[i] = toKeyJSON(k)
	}
	writeJSON(w, http.StatusOK, map[string][]keyJSON{"keys": out})
}

type createKeyRequest struct {
	Name     string `json:"name"`
	ReadOnly bool   `json:"readOnly"`
}

type createKeyResponse struct {
	Key   keyJSON `json:"key"`
	Token string  `json:"token"` // shown this once, only its hash is kept
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	var req createKeyRequest
	if !decodeJSON(w, r, 4<<10, &req) {
		return
	}
	token, key, err := s.keys.Create(r.Context(), req.Name, req.ReadOnly)
	if errors.Is(err, auth.ErrBadKeyName) {
		writeError(w, http.StatusBadRequest, err.Error()) // a fixed message, not the name
		return
	}
	if errors.Is(err, auth.ErrKeyNameTaken) {
		writeJSON(w, http.StatusConflict, problem{Error: err.Error(), Code: "key_name_taken"})
		return
	}
	if err != nil {
		s.internalError(w, r, "create key", err)
		return
	}
	s.log.Info("API key created", "key_id", key.ID, "key_name", key.Name, "read_only", key.ReadOnly)
	writeJSON(w, http.StatusCreated, createKeyResponse{Key: toKeyJSON(key), Token: token})
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "no such key")
		return
	}
	err = s.keys.Revoke(r.Context(), id)
	if errors.Is(err, auth.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such key")
		return
	}
	if err != nil {
		s.internalError(w, r, "revoke key", err)
		return
	}
	s.log.Info("API key revoked", "key_id", id)
	w.WriteHeader(http.StatusNoContent)
}
