package index

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Hit is a file found, with its best place.
type Hit struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Snippet string `json:"snippet,omitempty"`
	Line    int    `json:"line,omitempty"` // the line that matched, of a text file
	Page    int    `json:"page,omitempty"` // the page that matched, of a PDF
}

// Place is a part of a file that matched.
type Place struct {
	Line, Last int    // its lines, 0 if it is not lines
	Page       int    // its page, 0 if it is not one
	Match      int    // the line the snippet starts to match on, 0 if it is not lines
	Head       string // the headings it is under
	Snippet    string // the text around the match
	id         int64
}

// Found is a file that matched, with its best places first.
type Found struct {
	Path, Title string
	Places      []Place // none if only its name matched
}

const (
	topFiles   = 3 // the files given up to filePlaces places. The rest get one
	filePlaces = 3
	fewFiles   = 5    // with fewer than this, places with only some of the words are added
	maxParts   = 2000 // the most parts looked at, best first
	maxMisses  = 50   // the parts of a file looked at that match by its name alone
)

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

// common holds words too common to tell one place from another.
var common = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a an and are as at be but by can did do does for from has have how i if in into is it its
		me my not of on or our should so some that the their them then there these they this to too was we were what when
		where which who why will with without would you your`) {
		m[w] = true
	}
	return m
}()

// match is an FTS5 expression for words, joined by op. Each word is quoted,
// so operators in it are taken literally, and matches as a prefix, so a
// half-typed word already matches.
func match(words []string, op string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
	}
	return strings.Join(out, op)
}

var endingRE = regexp.MustCompile(`^([A-Za-z]{4,}?)(?:ies|ing|ed|es|s|e|y)$`)

// trimEnding cuts a word's ending, so "clusters" also finds "cluster" and
// "overfitting" finds "overfit".
func trimEnding(w string) string {
	w = strings.TrimRight(w, "?.,!;:")
	m := endingRE.FindStringSubmatch(w)
	if m == nil {
		return w
	}
	s := m[1]
	if n := len(s); n > 4 && s[n-1] == s[n-2] && strings.HasSuffix(w, "ing") {
		s = s[:n-1]
	}
	return s
}

// Find finds the places that match q, best first, in at most limit files:
// under the folder or file at under, or anywhere but in Skills/. Places with
// every word come first. If they are in few files, places with some of the
// words follow. some is set if no place had every word.
func (x *Index) Find(ctx context.Context, q, under string, limit int) (found []Found, some bool, err error) {
	words := terms(q)
	for i, w := range words {
		words[i] = trimEnding(w)
	}
	return x.find(ctx, words, under, limit)
}

// Search is Find for the web app: one place per file, and words as they are
// typed.
func (x *Index) Search(ctx context.Context, q string, limit int) ([]Hit, error) {
	found, _, err := x.find(ctx, terms(q), "", limit)
	hits := []Hit{}
	for _, f := range found {
		h := Hit{Path: f.Path, Title: f.Title}
		if len(f.Places) > 0 {
			p := f.Places[0]
			h.Snippet, h.Line, h.Page = p.Snippet, p.Match, p.Page
		}
		hits = append(hits, h)
	}
	return hits, err
}

func (x *Index) find(ctx context.Context, words []string, under string, limit int) (found []Found, some bool, err error) {
	rare := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return common[strings.ToLower(w)] })
	if len(rare) > 0 {
		words = rare
	}
	if len(words) == 0 {
		return nil, false, nil
	}
	if found, err = x.collect(ctx, nil, match(words, " "), under, limit); err != nil {
		return nil, false, err
	}
	if len(found) < fewFiles && len(words) > 1 {
		some = len(found) == 0
		if found, err = x.collect(ctx, found, match(words, " OR "), under, limit); err != nil {
			return nil, false, err
		}
	}
	return found, some && len(found) > 0, nil
}

// collect adds the places that match expr to found.
func (x *Index) collect(ctx context.Context, found []Found, expr, under string, limit int) ([]Found, error) {
	parts, err := x.matches(ctx, expr, under)
	if err != nil {
		return nil, err
	}
	misses := map[string]int{}
	for _, f := range parts {
		p := f.Places[0]
		i := slices.IndexFunc(found, func(g Found) bool { return g.Path == f.Path })
		if i < 0 {
			if len(found) == limit {
				continue
			}
			i, found = len(found), append(found, Found{Path: f.Path, Title: f.Title})
		}
		most := 1
		switch {
		case f.Path == under:
			most = limit // the only file searched
		case i < topFiles:
			most = filePlaces
		}
		if len(found[i].Places) == most || misses[f.Path] == maxMisses || slices.ContainsFunc(found[i].Places, func(g Place) bool { return g.id == p.id }) {
			continue
		}
		ok, err := x.snippet(ctx, expr, &p)
		if err != nil {
			return nil, err
		}
		if !ok {
			misses[f.Path]++
			continue
		}
		found[i].Places = append(found[i].Places, p)
	}
	return found, nil
}

// matches lists the parts that match expr, best first, each as its file with
// the one place.
func (x *Index) matches(ctx context.Context, expr, under string) ([]Found, error) {
	rows, err := x.db.QueryContext(ctx,
		`SELECT p.id, f.path, f.title, p.line, p.last, p.page, parts_fts.head
		 FROM parts_fts JOIN parts p ON p.id = parts_fts.rowid JOIN files f ON f.id = p.file
		 WHERE parts_fts MATCH ?1 AND CASE ?2
		   WHEN '' THEN f.path NOT GLOB 'Skills/*'
		   ELSE f.path = ?2 OR (f.path >= ?2 || '/' AND f.path < ?2 || '0') END
		 ORDER BY bm25(parts_fts, 1.0, 3.0, 2.0, 1.0)
		 LIMIT ?3`, expr, under, maxParts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Found
	for rows.Next() {
		var f Found
		var p Place
		if err := rows.Scan(&p.id, &f.Path, &f.Title, &p.Line, &p.Last, &p.Page, &p.Head); err != nil {
			return nil, err
		}
		f.Places = []Place{p}
		out = append(out, f)
	}
	return out, rows.Err()
}

// snippet fills in the text around p's match for expr, and its line. It
// reports false if only the file's path or title matched, which every part
// of the file has.
func (x *Index) snippet(ctx context.Context, expr string, p *Place) (bool, error) {
	const mark = "\x01" // goes before each word that matched
	var head, around, body string
	err := x.db.QueryRowContext(ctx,
		`SELECT snippet(parts_fts, 2, ?1, '', '', 32), snippet(parts_fts, 3, ?1, '', '…', 32), body
		 FROM parts_fts WHERE parts_fts MATCH ?2 AND rowid = ?3`,
		mark, expr, p.id).Scan(&head, &around, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // written over since
	}
	if err != nil {
		return false, err
	}
	before, _, inBody := strings.Cut(around, mark)
	if !inBody && !strings.Contains(head, mark) {
		return false, nil
	}
	if p.Line > 0 {
		p.Match = p.Line
		if inBody {
			text := strings.TrimSuffix(strings.TrimPrefix(strings.ReplaceAll(around, mark, ""), "…"), "…")
			at := max(strings.Index(body, text), 0) + len(strings.TrimPrefix(before, "…"))
			p.Match += strings.Count(body[:min(at, len(body))], "\n")
		}
	}
	p.Snippet = strings.Join(strings.Fields(strings.ReplaceAll(around, mark, "")), " ")
	return true, nil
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

// Near finds the files and folders named like the last part of p: those
// whose name has all its words, the same name first.
func (x *Index) Near(ctx context.Context, p string, limit int) ([]string, error) {
	want := nameKey(p)
	words := strings.FieldsFunc(want, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	if len(words) == 0 {
		return nil, nil
	}
	rows, err := x.db.QueryContext(ctx, `SELECT path FROM files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	seen := map[string]bool{".": true}
	for rows.Next() {
		var item string
		if err := rows.Scan(&item); err != nil {
			return nil, err
		}
		for ; !seen[item]; item = path.Dir(item) {
			seen[item] = true
			name := nameKey(item)
			if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) {
				out = append(out, item)
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(
			cmp.Compare(len(nameKey(a)), len(nameKey(b))), // the least besides the words
			cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
	return out[:min(len(out), limit)], rows.Err()
}
