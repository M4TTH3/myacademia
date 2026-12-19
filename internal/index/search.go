package index

import (
	"context"
	"path"
	"slices"
	"strings"
	"unicode"
)

// Hit is one search result.
type Hit struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Snippet string `json:"snippet,omitempty"`
}

const (
	maxQueryTerms = 12
	maxTermBytes  = 100
)

// terms splits a query into words worth searching for.
func terms(q string) []string {
	var out []string
	for _, t := range strings.Fields(q) {
		if len(t) > maxTermBytes || !strings.ContainsFunc(t, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			continue
		}
		out = append(out, t)
		if len(out) == maxQueryTerms {
			break
		}
	}
	return out
}

// ftsQuery quotes every word, so FTS5 operators are taken literally, and
// matches each as a prefix, so a half-typed word already matches.
func ftsQuery(q string) string {
	ts := terms(q)
	for i, t := range ts {
		ts[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"*`
	}
	return strings.Join(ts, " ")
}

// Search finds files whose text, title or path match q, best first. Binary
// files match on their path only.
func (x *Index) Search(ctx context.Context, q string, limit int) ([]Hit, error) {
	expr := ftsQuery(q)
	if expr == "" {
		return []Hit{}, nil
	}
	rows, err := x.db.QueryContext(ctx,
		`SELECT f.path, f.title, snippet(files_fts, 2, '', '', '…', 16)
		 FROM files_fts JOIN files f ON f.id = files_fts.rowid
		 WHERE files_fts MATCH ?
		 ORDER BY bm25(files_fts, 4.0, 3.0, 1.0)
		 LIMIT ?`, expr, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hit{}
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.Path, &h.Title, &h.Snippet); err != nil {
			return nil, err
		}
		h.Snippet = strings.Join(strings.Fields(h.Snippet), " ")
		out = append(out, h)
	}
	return out, rows.Err()
}

// FindNames is the quick switcher: files whose path contains every word of
// q, ignoring case. Matches in the file name come first, then shorter paths.
func (x *Index) FindNames(ctx context.Context, q string, limit int) ([]Hit, error) {
	ts := terms(q)
	if len(ts) == 0 {
		return []Hit{}, nil
	}
	for i := range ts {
		ts[i] = strings.ToLower(ts[i])
	}
	rows, err := x.db.QueryContext(ctx, `SELECT path, title FROM files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scored struct {
		Hit
		inName bool
	}
	var found []scored
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.Path, &h.Title); err != nil {
			return nil, err
		}
		lp, ln := strings.ToLower(h.Path), strings.ToLower(path.Base(h.Path))
		all, inName := true, true
		for _, t := range ts {
			all = all && strings.Contains(lp, t)
			inName = inName && strings.Contains(ln, t)
		}
		if all {
			found = append(found, scored{h, inName})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(found, func(a, b scored) int {
		if a.inName != b.inName {
			if a.inName {
				return -1
			}
			return 1
		}
		if len(a.Path) != len(b.Path) {
			return len(a.Path) - len(b.Path)
		}
		return strings.Compare(a.Path, b.Path)
	})
	out := []Hit{}
	for i := 0; i < len(found) && i < limit; i++ {
		out = append(out, found[i].Hit)
	}
	return out, nil
}

// FilesNamed maps each indexed file whose name, lower-case and without
// ".md", is nameKey to its hash.
func (x *Index) FilesNamed(ctx context.Context, nameKey string) (map[string]string, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT path, hash FROM files WHERE name_key = ?`, nameKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, h string
		if err := rows.Scan(&p, &h); err != nil {
			return nil, err
		}
		out[p] = h
	}
	return out, rows.Err()
}
