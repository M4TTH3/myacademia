package server

import (
	"net/http"
	"path"
	"strings"
)

// static serves the frontend. A miss falls back to index.html only for
// navigations (Accept: text/html), so a missing script is a plain 404.
// Files open through an os.Root, so symlinks cannot leave the directory.
// Dotfiles are never served.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "405 method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if !hasDotSegment(name) && s.serveFile(w, r, name) {
		return
	}
	if acceptsHTML(r) && s.serveFile(w, r, "index.html") {
		return
	}
	http.Error(w, "404 page not found", http.StatusNotFound)
}

// serveFile serves name from the frontend directory if it is a regular file.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	f, err := s.frontend.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	// Vite names the files in assets/ by their content, so they never change.
	// The rest (index.html, theme.js, fonts) are checked again on every use,
	// so a new build is picked up at once.
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, st.ModTime(), f)
	return true
}

func hasDotSegment(name string) bool {
	for seg := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func acceptsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}
