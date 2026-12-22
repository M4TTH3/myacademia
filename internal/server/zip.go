package server

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"myacademia/internal/vault"
)

// stored are extensions that are already compressed, so zips store them as they are.
var stored = map[string]bool{
	".pdf": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".avif": true, ".zip": true, ".gz": true, ".mp3": true, ".m4a": true, ".mp4": true,
	".webm": true, ".ogg": true, ".docx": true, ".pptx": true, ".xlsx": true,
}

// writeZip streams the folder at base as a zip with entries under prefix/.
// The vault walk leaves out .jj, temporary files and symlinks. A failure
// halfway, such as a file that cannot be read, aborts the connection, so a
// zip that lacks something never looks complete.
func (s *Server) writeZip(w http.ResponseWriter, r *http.Request, base, prefix, filename string) {
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", contentDisposition("attachment", filename))
	zw := zip.NewWriter(w)
	err := s.vault.WalkAll(base, func(e vault.Entry) error {
		name := prefix + "/" + strings.TrimPrefix(strings.TrimPrefix(e.Path, base), "/")
		if e.IsFolder() {
			_, err := zw.CreateHeader(&zip.FileHeader{Name: name + "/", Modified: e.Modified})
			return err
		}
		f, fe, err := s.vault.Open(e.Path)
		if err != nil {
			if _, gone := s.vault.Stat(e.Path); errors.Is(gone, vault.ErrNotFound) {
				return nil // removed while zipping
			}
			return fmt.Errorf("%s cannot be read", e.Path)
		}
		defer f.Close()
		method := zip.Deflate
		if stored[strings.ToLower(path.Ext(e.Path))] {
			method = zip.Store
		}
		zf, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: fe.Modified})
		if err != nil {
			return err
		}
		_, err = io.Copy(zf, f)
		return err
	})
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		s.log.Error("zip failed", "route", r.Pattern, "err", err.Error())
		panic(http.ErrAbortHandler)
	}
}
