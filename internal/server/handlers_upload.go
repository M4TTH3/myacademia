package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"myacademia/internal/auth"
	"myacademia/internal/skills"
	"myacademia/internal/vault"
)

const maxUploadFiles = 100

// upload puts the files of a multipart body in the folder in the URL, all
// or none. A file name may hold subfolders, such as "Slides/05 - Graphs.pdf".
// Each file streams to a temporary file, never to memory. An optional
// "baseHashes" field maps file names to the hashes they replace. An upload
// key may only create files, in its folder or below it, outside Skills and
// hidden folders. A note from a key is checked as over MCP.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	folder, ok := s.pathParam(w, r, true)
	if !ok {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Upload && !within(folder, p.Folder) {
		writeError(w, http.StatusForbidden, "this upload key is for another folder")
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
	var names, targets []string
	var notes []keyNote
	seen := map[string]bool{}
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
		name := fileName(part)
		if name == "" {
			if part.FormName() == "baseHashes" {
				if p.Upload {
					writeError(w, http.StatusBadRequest, "an upload key can only create files, not replace them")
					return
				}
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
		if _, err := vault.Clean(target); err != nil || seen[target] {
			writeJSON(w, http.StatusBadRequest, problem{Error: "invalid or repeated file name", Code: "bad_path"})
			return
		}
		if p.Upload && !uploadKeyMay(target) {
			writeError(w, http.StatusForbidden, "an upload key cannot write in Skills or hidden folders")
			return
		}
		seen[target] = true
		names = append(names, name)
		targets = append(targets, target)
		var note *capped
		if p.Via == auth.ViaKey && vault.KindOf(target) == vault.KindMarkdown {
			note = &capped{max: maxKeyNote}
		}
		st, err := s.vault.Stage(target, func(w io.Writer) error {
			if note != nil {
				w = io.MultiWriter(w, note)
			}
			_, err := io.Copy(w, part)
			return err
		})
		if errors.Is(err, errNoteTooLarge) {
			writeJSON(w, errNoteTooLarge.status, problem{Error: name + ": " + errNoteTooLarge.msg, Code: errNoteTooLarge.code})
			return
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			writeError(w, http.StatusBadRequest, "invalid multipart body")
			return
		}
		if err != nil {
			s.vaultError(w, r, "stage upload", err)
			return
		}
		staged = append(staged, st)
		if note != nil {
			notes = append(notes, keyNote{len(staged) - 1, note.String()})
		}
	}
	if len(staged) == 0 {
		writeError(w, http.StatusBadRequest, "no files in the upload")
		return
	}
	// Checked once the base hashes are known, which may come last.
	for _, n := range notes {
		err := s.checkNote(targets[n.at], bases[names[n.at]], n.text)
		if _, stale := errors.AsType[*vault.ConflictError](err); stale {
			// The commit refuses it with the others. Checked as new until
			// then, which no base can loosen.
			err = checkSyntax("", n.text)
		}
		if err != nil {
			if e, ok := errors.AsType[*refusal](err); ok {
				writeJSON(w, e.status, problem{Error: names[n.at] + ": " + e.msg, Code: e.code})
				return
			}
			s.vaultError(w, r, "check upload", err)
			return
		}
	}

	if p.Upload {
		if _, err := s.keys.Writable(r.Context(), p.KeyID); errors.Is(err, auth.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "the API key behind this upload key was revoked")
			return
		} else if err != nil {
			s.internalError(w, r, "check upload key", err)
			return
		}
	}
	puts := make([]vault.Put, len(staged))
	for i, st := range staged {
		puts[i] = vault.Put{Staged: st, BaseHash: bases[names[i]]}
	}
	written, err := s.vault.Commit(r.Context(), actor(r), puts)
	if be, ok := errors.AsType[*vault.BatchError](err); ok {
		s.uploadRefused(w, r, staged, names, be)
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
func (s *Server) uploadRefused(w http.ResponseWriter, r *http.Request, staged []*vault.Staged, names []string, be *vault.BatchError) {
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
		// An upload key cannot replace files, so it learns no hashes or editors.
		if up, _ := auth.PrincipalFrom(r.Context()); up.Upload {
			p = problem{Error: p.Error, Code: p.Code}
			if p.Code == "exists" {
				p.Error = "the file already exists; an upload key cannot replace it"
			}
		}
		out.Files = append(out.Files, fileProblem{Name: names[i], Path: staged[i].Path, problem: p})
	}
	writeJSON(w, status, out)
}

// fileName is a part's file name as sent, subfolders included.
// Part.FileName keeps only the last element.
func fileName(part *multipart.Part) string {
	_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil {
		return ""
	}
	return params["filename"]
}

// uploadKeyMay reports whether an upload key may create p. Skills are
// Claude's instructions and hidden folders hold app settings and the trash,
// so a key that leaks cannot plant anything there.
func uploadKeyMay(p string) bool {
	if p == skills.Dir || strings.HasPrefix(p, skills.Dir+"/") {
		return false
	}
	for seg := range strings.SplitSeq(p, "/") {
		if strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}

// within reports whether folder is scope or below it. "" is the vault root.
func within(folder, scope string) bool {
	return scope == "" || folder == scope || strings.HasPrefix(folder, scope+"/")
}

// keyNote is a note a key uploads, at its place in the upload.
type keyNote struct {
	at   int
	text string
}

// capped keeps what is written to it, and fails past max bytes.
type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(b []byte) (int, error) {
	if c.Len()+len(b) > c.max {
		return 0, errNoteTooLarge
	}
	return c.Buffer.Write(b)
}
