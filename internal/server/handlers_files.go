package server

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"myacademia/internal/vault"
)

// maxTextInJSON is the largest text file GET /api/files/ includes.
const maxTextInJSON = 4 << 20

// maxWriteBody caps a PUT /api/files/ body.
const maxWriteBody = 16 << 20

type leaseJSON struct {
	Holder    string    `json:"holder"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type fileJSON struct {
	vault.Entry
	Hash        string     `json:"hash"`
	Kind        vault.Kind `json:"kind"`
	ContentType string     `json:"contentType"`
	Text        *string    `json:"text,omitempty"`
	Lease       *leaseJSON `json:"lease,omitempty"`
}

type folderJSON struct {
	vault.Entry
	Entries []vault.Entry `json:"entries"`
}

// getFile reads a folder's entries, or a file's metadata, hash and text.
func (s *Server) getFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, true)
	if !ok {
		return
	}
	e, err := s.vault.Stat(p)
	if err != nil {
		s.vaultError(w, r, "stat", err)
		return
	}
	if e.IsFolder() {
		entries, err := s.vault.List(p)
		if err != nil {
			s.vaultError(w, r, "list folder", err)
			return
		}
		writeJSON(w, http.StatusOK, folderJSON{Entry: e, Entries: entries})
		return
	}

	f, err := s.vault.Read(p)
	if err != nil {
		s.vaultError(w, r, "read file", err)
		return
	}
	defer f.Close()
	out := fileJSON{Entry: f.Entry, Hash: f.Hash, Kind: vault.KindOf(p), ContentType: vault.ContentType(p)}
	if out.Kind.IsText() && f.Size <= maxTextInJSON {
		// The open handle is what Hash describes, even if the file is replaced meanwhile.
		b, err := io.ReadAll(io.LimitReader(f, maxTextInJSON))
		if err != nil {
			s.internalError(w, r, "read file", err)
			return
		}
		if utf8.Valid(b) {
			t := string(b)
			out.Text = &t
		}
	}
	// A failed lookup only hides the lease. Writes still check it.
	if l, held, err := s.leases.Get(r.Context(), p); err == nil && held {
		out.Lease = &leaseJSON{Holder: l.Holder, ExpiresAt: l.ExpiresAt}
	}
	writeJSON(w, http.StatusOK, out)
}

type writeRequest struct {
	Content  *string `json:"content"`
	BaseHash string  `json:"baseHash"`
}

// putFile creates a file (no baseHash) or replaces one (its current hash).
func (s *Server) putFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	var req writeRequest
	if !decodeJSON(w, r, maxWriteBody, &req) {
		return
	}
	if req.Content == nil {
		writeError(w, http.StatusBadRequest, "content is required")
		return
	}
	if byKey(r) && vault.KindOf(p) == vault.KindMarkdown {
		if err := s.checkNote(p, req.BaseHash, *req.Content); err != nil {
			s.noteError(w, r, "write file", err)
			return
		}
	}
	out, err := s.vault.Write(r.Context(), actor(r), p, strings.NewReader(*req.Content), req.BaseHash)
	if err != nil {
		s.vaultError(w, r, "write file", err)
		return
	}
	s.touchedWrite(r.Context(), actor(r), out)
	status := http.StatusOK
	if out.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}

// deleteFile moves a file or folder to the trash, or removes it for good
// inside the trash. The root is allowed through so the vault answers 403.
func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, true)
	if !ok {
		return
	}
	trashPath, err := s.vault.Delete(r.Context(), actor(r), p, r.URL.Query().Get("baseHash"))
	if err != nil {
		s.vaultError(w, r, "delete", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p, "trashPath": trashPath})
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	e, err := s.vault.Mkdir(r.Context(), actor(r), p)
	if err != nil {
		s.vaultError(w, r, "create folder", err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

type moveRequest struct {
	From     string `json:"from"`
	To       string `json:"to"`
	BaseHash string `json:"baseHash"`
}

func (s *Server) move(w http.ResponseWriter, r *http.Request) {
	var req moveRequest
	if !decodeJSON(w, r, 64<<10, &req) {
		return
	}
	base := req.BaseHash
	if byKey(r) {
		var err error
		if base, err = s.checkMove(req.From, req.To, base); err != nil {
			s.noteError(w, r, "move", err)
			return
		}
	}
	e, err := s.vault.Move(r.Context(), actor(r), req.From, req.To, base)
	if err != nil {
		s.vaultError(w, r, "move", err)
		return
	}
	s.moved(r.Context(), actor(r), req.From, e)
	writeJSON(w, http.StatusOK, e)
}

// tree lists every file and folder in the vault, except the trash.
func (s *Server) tree(w http.ResponseWriter, r *http.Request) {
	out := []vault.Entry{}
	err := s.vault.Walk("", func(e vault.Entry) error {
		if e.Path == vault.TrashDir {
			return vault.SkipFolder
		}
		out = append(out, e)
		return nil
	})
	if err != nil {
		s.internalError(w, r, "walk vault", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]vault.Entry{"entries": out})
}

func (s *Server) raw(w http.ResponseWriter, r *http.Request)      { s.sendFile(w, r, false) }
func (s *Server) download(w http.ResponseWriter, r *http.Request) { s.sendFile(w, r, true) }

// sendFile serves a file's bytes, as an attachment when download is set.
// A folder can only be downloaded, as a zip.
func (s *Server) sendFile(w http.ResponseWriter, r *http.Request, download bool) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	f, err := s.vault.Read(p)
	if download && errors.Is(err, vault.ErrIsFolder) {
		name := path.Base(p)
		s.writeZip(w, r, p, name, name+".zip")
		return
	}
	if err != nil {
		s.vaultError(w, r, "read file", err)
		return
	}
	defer f.Close()
	serveContent(w, r, p, f.File, f.Modified, f.Hash, download)
}

// serveContent serves vault bytes with Range and ETag support. Only
// allowlisted kinds are inline. HTML and SVG get SandboxCSP so a note cannot
// run script or act on the session.
func serveContent(w http.ResponseWriter, r *http.Request, name string, content io.ReadSeeker, modified time.Time, hash string, download bool) {
	h := w.Header()
	kind := vault.KindOf(name)
	disposition := "inline"
	if download || kind == vault.KindOther {
		disposition = "attachment"
	}
	h.Set("Content-Type", vault.ContentType(name))
	h.Set("Content-Disposition", contentDisposition(disposition, path.Base(name)))
	h.Set("ETag", `"`+hash+`"`)
	h.Set("Cache-Control", "private, no-cache")
	if kind == vault.KindHTML || kind == vault.KindSVG {
		h.Set("Content-Security-Policy", SandboxCSP)
		h.Set("X-Frame-Options", "SAMEORIGIN")
	}
	http.ServeContent(w, r, "", modified, content)
}

func contentDisposition(kind, filename string) string {
	if v := mime.FormatMediaType(kind, map[string]string{"filename": filename}); v != "" {
		return v
	}
	return kind
}

// backup streams the whole vault, trash included, as a zip under vault/.
func (s *Server) backup(w http.ResponseWriter, r *http.Request) {
	name := "myacademia-backup-" + time.Now().UTC().Format("2006-01-02-150405") + ".zip"
	s.writeZip(w, r, "", "vault", name)
}

type leaseResponse struct {
	Path       string    `json:"path"`
	Holder     string    `json:"holder"`
	ExpiresAt  time.Time `json:"expiresAt"`
	TTLSeconds int       `json:"ttlSeconds"`
}

// acquireLease takes or renews the caller's edit lease on a file.
func (s *Server) acquireLease(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	l, err := s.leases.Acquire(r.Context(), p, actor(r))
	if err != nil {
		s.vaultError(w, r, "acquire lease", err)
		return
	}
	writeJSON(w, http.StatusOK, leaseResponse{Path: p, Holder: l.Holder, ExpiresAt: l.ExpiresAt, TTLSeconds: int(s.leases.TTL().Seconds())})
}

func (s *Server) releaseLease(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathParam(w, r, false)
	if !ok {
		return
	}
	if err := s.leases.Release(r.Context(), p, actor(r)); err != nil {
		s.vaultError(w, r, "release lease", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
