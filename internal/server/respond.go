package server

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"syscall"
	"time"

	"myacademia/internal/history"
	"myacademia/internal/lease"
	"myacademia/internal/vault"
)

// Error messages are fixed strings. They never echo request input, so a
// password or key cannot be reflected.
type errorBody struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody{Error: msg})
}

// statusClientClosed records a request whose client left before the answer.
const statusClientClosed = 499

// internalError logs what failed and answers 500 without detail.
func (s *Server) internalError(w http.ResponseWriter, r *http.Request, what string, err error) {
	if r.Context().Err() != nil {
		w.WriteHeader(statusClientClosed) // nothing failed here, so nothing to log
		return
	}
	s.log.Error(what, "route", r.Pattern, "err", err.Error())
	writeError(w, http.StatusInternalServerError, "internal error")
}

// problem is an error response with a machine-readable code.
type problem struct {
	Error       string        `json:"error"`
	Code        string        `json:"code"`
	CurrentHash string        `json:"currentHash,omitempty"` // conflict: the hash now, absent if the file is gone
	Holder      string        `json:"holder,omitempty"`      // busy
	ExpiresAt   *time.Time    `json:"expiresAt,omitempty"`   // busy
	MaxBytes    int64         `json:"maxBytes,omitempty"`    // too_large
	Files       []fileProblem `json:"files,omitempty"`       // upload_refused
}

// fileProblem is one refused file in an upload.
type fileProblem struct {
	Name string `json:"name"`
	Path string `json:"path"`
	problem
}

var badPath = problem{Error: "invalid path", Code: "bad_path"}

// describeVaultError maps an error from the vault, leases, history or schedule to a
// status and problem. ok is false for unexpected errors.
func (s *Server) describeVaultError(err error) (status int, p problem, ok bool) {
	if status, p, ok := describeScheduleError(err); ok {
		return status, p, ok
	}
	if status, p, ok := describeSessionError(err); ok {
		return status, p, ok
	}
	var conflict *vault.ConflictError
	var exists *vault.ExistsError
	var busy *lease.BusyError
	switch {
	case errors.As(err, &conflict):
		p = problem{Code: "conflict", CurrentHash: conflict.Current}
		switch conflict.Reason {
		case "exists":
			p.Code, p.Error = "exists", "the file already exists; send its hash as baseHash to replace it"
		case "changed":
			p.Error = "the file has changed since the hash you sent"
		case "missing":
			p.Error = "the file no longer exists"
		default:
			p.Error = "baseHash is required to change an existing file"
		}
		return http.StatusConflict, p, true
	case errors.As(err, &exists):
		return http.StatusConflict, problem{Error: "something already exists at that path", Code: "exists"}, true
	case errors.As(err, &busy):
		return http.StatusLocked, problem{Error: "the file is being edited; try again later", Code: "busy", Holder: busy.Holder, ExpiresAt: &busy.ExpiresAt}, true
	case errors.Is(err, vault.ErrBadPath):
		return http.StatusBadRequest, badPath, true
	case errors.Is(err, vault.ErrNotFound):
		return http.StatusNotFound, problem{Error: "not found", Code: "not_found"}, true
	case errors.Is(err, vault.ErrIsFolder):
		return http.StatusConflict, problem{Error: "that path is a folder", Code: "is_folder"}, true
	case errors.Is(err, vault.ErrNotFolder):
		return http.StatusConflict, problem{Error: "a folder on that path is a file", Code: "not_folder"}, true
	case errors.Is(err, vault.ErrTooLarge):
		return http.StatusRequestEntityTooLarge, problem{Error: "file too large", Code: "too_large", MaxBytes: s.vault.MaxFileSize()}, true
	case errors.Is(err, vault.ErrForbidden):
		return http.StatusForbidden, problem{Error: "that cannot be changed", Code: "forbidden"}, true
	case errors.Is(err, history.ErrBadVersion):
		return http.StatusBadRequest, problem{Error: "invalid version id", Code: "bad_version"}, true
	case errors.Is(err, history.ErrNotFound):
		return http.StatusNotFound, problem{Error: "no such version of that file", Code: "not_found"}, true
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return http.StatusInsufficientStorage, problem{Error: "the server's disk is full", Code: "disk_full"}, true
	}
	return 0, problem{}, false
}

// vaultError answers err as describeVaultError maps it, or as a 500.
func (s *Server) vaultError(w http.ResponseWriter, r *http.Request, what string, err error) {
	status, p, ok := s.describeVaultError(err)
	if !ok {
		s.internalError(w, r, what, err)
		return
	}
	if p.Code == "disk_full" {
		// The owner has to free space, so it is logged as a failure.
		s.log.Error(what, "route", r.Pattern, "err", err.Error())
	}
	writeJSON(w, status, p)
}

// decodeJSON reads a JSON body of at most limit bytes into dst, or answers
// and returns false. Requiring application/json keeps cross-site forms out.
// Decoder errors can quote the input, so they are never sent or logged.
func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "body must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err = dec.Decode(dst)
	if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
		writeError(w, http.StatusRequestEntityTooLarge, "body too large")
		return false
	}
	if err != nil || dec.More() {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

// pathParam returns the checked vault path in the URL, or answers 400 and
// returns false.
func (s *Server) pathParam(w http.ResponseWriter, r *http.Request, allowRoot bool) (string, bool) {
	p, err := vault.Clean(r.PathValue("path"))
	if err != nil || (p == "" && !allowRoot) {
		writeJSON(w, http.StatusBadRequest, badPath)
		return "", false
	}
	return p, true
}
