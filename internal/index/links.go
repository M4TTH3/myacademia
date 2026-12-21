package index

import (
	"context"
	"path"
	"strings"

	"myacademia/internal/syntax"
)

// rawLink is a link or embed call as written, from syntax.Doc.Links.
type rawLink struct {
	target   string // path or name as written, without the #fragment
	fragment string // heading, ^block or page=N
	embed    bool
}

// extractLinks finds the link and embed calls in a markdown note. A link to a
// heading in the same note has no target and is left out. Bump
// parserVersion when what it finds changes.
func extractLinks(md string) []rawLink {
	var out []rawLink
	for _, l := range syntax.Parse(md).Links() {
		if l.Path != "" {
			out = append(out, rawLink{target: l.Path, fragment: l.Fragment, embed: l.Embed})
		}
	}
	return out
}

// nameKey is what a file name and a link target are matched on: the last
// segment, lower-case, with a .md extension dropped. {link}`Lectures`,
// {link}`lectures.md` and Lectures.md all have the key "lectures".
func nameKey(p string) string {
	b := path.Base(p)
	if strings.EqualFold(path.Ext(b), ".md") {
		b = b[:len(b)-3]
	}
	return strings.ToLower(b)
}

// resolve picks the file a link target refers to, the way Obsidian does,
// from candidates (every indexed file with the target's name key):
//
//   - A target starting with ./ or ../ is relative to the linking note.
//   - Otherwise the target matches a file whose vault path ends with it,
//     with or without .md, ignoring case. {link}`Graphs` matches any
//     Graphs.md, {link}`CS451/Lectures` only one under a CS451 folder.
//   - Among several, an exact vault path wins, then a file in the same
//     folder as the note, then the one with the shortest path.
func resolve(target, src string, candidates []string) (string, bool) {
	t := strings.ToLower(strings.TrimPrefix(target, "/"))
	if strings.HasPrefix(t, "./") || strings.HasPrefix(t, "../") {
		j := path.Join(path.Dir(strings.ToLower(src)), t)
		if strings.HasPrefix(j, "../") || j == ".." {
			return "", false
		}
		for _, c := range candidates {
			lc := strings.ToLower(c)
			if lc == j || lc == j+".md" {
				return c, true
			}
		}
		return "", false
	}

	best, bestRank := "", [3]int{}
	srcDir := strings.ToLower(path.Dir(src))
	for _, c := range candidates {
		lc := strings.ToLower(c)
		exact := lc == t || lc == t+".md"
		if !exact && !strings.HasSuffix(lc, "/"+t) && !strings.HasSuffix(lc, "/"+t+".md") {
			continue
		}
		rank := [3]int{1, 1, strings.Count(c, "/")*10000 + len(c)}
		if exact {
			rank[0] = 0
		}
		if path.Dir(lc) == srcDir {
			rank[1] = 0
		}
		if best == "" || less(rank, bestRank) || (rank == bestRank && c < best) {
			best, bestRank = c, rank
		}
	}
	return best, best != ""
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Link is one {link} or {embed} call in a note.
type Link struct {
	Target   string `json:"target"`   // as written, without #fragment and |alias
	Fragment string `json:"fragment"` // heading, ^block or page=N, "" if none
	Embed    bool   `json:"embed"`
	Resolved string `json:"resolved"` // the vault path it points to, "" if none
}

// Backlink is a note that links to (or embeds) a file.
type Backlink struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// Links returns the links in the note at p, each resolved to a vault path,
// and the notes that link to p.
func (x *Index) Links(ctx context.Context, p string) (out []Link, back []Backlink, err error) {
	out, back = []Link{}, []Backlink{}

	rows, err := x.db.QueryContext(ctx,
		`SELECT target, target_key, fragment, embed FROM links WHERE src = ? ORDER BY seq`, p)
	if err != nil {
		return nil, nil, err
	}
	type pending struct {
		Link
		key string
	}
	var ls []pending
	for rows.Next() {
		var l pending
		if err := rows.Scan(&l.Target, &l.key, &l.Fragment, &l.Embed); err != nil {
			rows.Close()
			return nil, nil, err
		}
		ls = append(ls, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	cache := map[string][]string{}
	for _, l := range ls {
		cands, ok := cache[l.key]
		if !ok {
			if cands, err = x.pathsWithKey(ctx, l.key); err != nil {
				return nil, nil, err
			}
			cache[l.key] = cands
		}
		l.Resolved, _ = resolve(l.Target, p, cands)
		out = append(out, l.Link)
	}

	back, err = x.backlinks(ctx, p)
	return out, back, err
}

// backlinks finds notes with a link that resolves to p. Resolving at query
// time keeps backlinks right after files move, with nothing to update.
func (x *Index) backlinks(ctx context.Context, p string) ([]Backlink, error) {
	key := nameKey(p)
	cands, err := x.pathsWithKey(ctx, key)
	if err != nil {
		return nil, err
	}
	rows, err := x.db.QueryContext(ctx,
		`SELECT DISTINCT l.src, l.target, f.title FROM links l JOIN files f ON f.path = l.src
		 WHERE l.target_key = ? ORDER BY l.src`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Backlink{}
	for rows.Next() {
		var src, target, title string
		if err := rows.Scan(&src, &target, &title); err != nil {
			return nil, err
		}
		if got, ok := resolve(target, src, cands); ok && got == p {
			if len(out) == 0 || out[len(out)-1].Path != src {
				out = append(out, Backlink{Path: src, Title: title})
			}
		}
	}
	return out, rows.Err()
}

func (x *Index) pathsWithKey(ctx context.Context, key string) ([]string, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT path FROM files WHERE name_key = ?`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
