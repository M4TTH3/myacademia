package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"

	"myacademia/internal/vault"
)

const maxUploadFiles = 100

// upload puts the files of a multipart body in the folder in the URL, all
// or none. Each file streams to a temporary file next to its target, never
// to memory. An optional "baseHashes" field maps file names to the hashes
// they replace.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	folder, ok := s.pathParam(w, r, true)
	if !ok {
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusUnsupportedMediaType, "body must be multipart/form-data")
		return
	}

	var staged []*vault.Staged
	defer func() {
		for _, st := range staged {
			st.Discard()
		}
	}()
	names := map[string]bool{}
	bases := map[string]string{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid multipart body")
			return
		}
		name := part.FileName()
		if name == "" {
			if part.FormName() == "baseHashes" {
				b, err := io.ReadAll(io.LimitReader(part, 256<<10))
				if err != nil || json.Unmarshal(b, &bases) != nil {
					writeError(w, http.StatusBadRequest, "baseHashes must be a JSON object of file name to hash")
					return
				}
			}
			continue
		}
		if len(staged) == maxUploadFiles {
			writeError(w, http.StatusBadRequest, "too many files in one upload")
			return
		}
		target := name
		if folder != "" {
			target = folder + "/" + name
		}
		if _, err := vault.Clean(target); err != nil || names[name] {
			writeJSON(w, http.StatusBadRequest, problem{Error: "invalid or repeated file name", Code: "bad_path"})
			return
		}
		names[name] = true
		st, err := s.vault.Stage(target, func(w io.Writer) error {
			_, err := io.Copy(w, part)
			return err
		})
		if errors.Is(err, io.ErrUnexpectedEOF) {
			writeError(w, http.StatusBadRequest, "invalid multipart body")
			return
		}
		if err != nil {
			s.vaultError(w, r, "stage upload", err)
			return
		}
		staged = append(staged, st)
	}
	if len(staged) == 0 {
		writeError(w, http.StatusBadRequest, "no files in the upload")
		return
	}

	puts := make([]vault.Put, len(staged))
	for i, st := range staged {
		puts[i] = vault.Put{Staged: st, BaseHash: bases[path.Base(st.Path)]}
	}
	written, err := s.vault.Commit(r.Context(), actor(r), puts)
	if be, ok := errors.AsType[*vault.BatchError](err); ok {
		s.uploadRefused(w, r, staged, be)
		return
	}
	if err != nil {
		s.vaultError(w, r, "commit upload", err)
		return
	}
	for _, wr := range written {
		s.touchedWrite(r.Context(), actor(r), wr)
	}
	writeJSON(w, http.StatusOK, map[string][]vault.Written{"files": written})
}

// uploadRefused lists the refused files of an upload that wrote nothing.
// The status is that of the first refusal: 409, 423, or 403 for a protected file.
func (s *Server) uploadRefused(w http.ResponseWriter, r *http.Request, staged []*vault.Staged, be *vault.BatchError) {
	out := problem{Error: "some files were refused; nothing was written", Code: "upload_refused"}
	status := 0
	for i, err := range be.Errs {
		if err == nil {
			continue
		}
		st, p, ok := s.describeVaultError(err)
		if !ok {
			s.internalError(w, r, "commit upload", err)
			return
		}
		if status == 0 {
			status = st
		}
		out.Files = append(out.Files, fileProblem{Name: path.Base(staged[i].Path), Path: staged[i].Path, problem: p})
	}
	writeJSON(w, status, out)
}
