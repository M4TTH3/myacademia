// Package index keeps a searchable index of the vault in SQLite: each file's
// size, mtime and hash, the full text of text files, and the links between notes.
//
// The index is a cache that can be rebuilt from the files at any time.
// Hidden paths, the trash among them, are never indexed.
package index

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"myacademia/internal/vault"
)

// maxTextBytes is the largest text file whose content is indexed.
const maxTextBytes = 4 << 20

// Index is the vault index.
type Index struct {
	db  *sql.DB
	v   *vault.Vault
	log *slog.Logger
	mu  sync.Mutex // one writer at a time
}

// New returns the index over v, stored in db.
func New(db *sql.DB, v *vault.Vault, log *slog.Logger) *Index {
	return &Index{db: db, v: v, log: log}
}

// Stats counts what a reconcile or rebuild did.
type Stats struct {
	Files   int `json:"files"`   // files in the index afterwards
	Added   int `json:"added"`   // newly indexed
	Updated int `json:"updated"` // re-indexed because their content changed
	Removed int `json:"removed"` // gone from the vault
}

// parserVersion is stored with each indexed file. Bump it when what is
// taken from a file changes, such as its links, so every file is read again.
const parserVersion = 1

type row struct {
	size   int64
	mtime  int64
	hash   string
	parser int
}

// Reconcile brings the index in line with the files on disk. A file whose
// size and mtime match its row is skipped. Otherwise it is re-indexed if
// its hash differs. A file read by an older parserVersion is re-indexed.
func (x *Index) Reconcile(ctx context.Context) (Stats, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.reconcile(ctx)
}

// Rebuild throws the index away and builds it again from the files.
func (x *Index) Rebuild(ctx context.Context) (Stats, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return Stats{}, err
	}
	for _, q := range []string{`DELETE FROM files`, `DELETE FROM files_fts`, `DELETE FROM links`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			tx.Rollback()
			return Stats{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Stats{}, err
	}
	return x.reconcile(ctx)
}

func (x *Index) reconcile(ctx context.Context) (Stats, error) {
	known := map[string]row{}
	rows, err := x.db.QueryContext(ctx, `SELECT path, size, mtime, hash, parser FROM files`)
	if err != nil {
		return Stats{}, err
	}
	for rows.Next() {
		var p string
		var r row
		if err := rows.Scan(&p, &r.size, &r.mtime, &r.hash, &r.parser); err != nil {
			rows.Close()
			return Stats{}, err
		}
		known[p] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}

	var st Stats
	seen := map[string]bool{}
	err = x.walkFiles("", func(e vault.Entry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		seen[e.Path] = true
		r, ok := known[e.Path]
		if r.parser != parserVersion {
			r.hash = "" // read it again
		} else if ok && r.size == e.Size && r.mtime == e.Modified.UnixNano() {
			return nil
		}
		changed, err := x.indexFile(ctx, e.Path, r.hash)
		if errors.Is(err, vault.ErrNotFound) {
			delete(seen, e.Path) // vanished while walking
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case !ok:
			st.Added++
		case changed:
			st.Updated++
		}
		return nil
	})
	if err != nil {
		return st, err
	}
	for p := range known {
		if !seen[p] {
			if err := x.remove(ctx, p); err != nil {
				return st, err
			}
			st.Removed++
		}
	}
	st.Files = len(seen)
	return st, nil
}

// walkFiles calls fn for every file under p that is not hidden.
func (x *Index) walkFiles(p string, fn func(vault.Entry) error) error {
	return x.v.Walk(p, func(e vault.Entry) error {
		hidden := strings.HasPrefix(e.Name, ".")
		switch {
		case hidden && e.IsFolder():
			return vault.SkipFolder
		case hidden || e.IsFolder():
			return nil
		}
		return fn(e)
	})
}

// indexFile stores the file at p and reports whether its content changed.
// If its hash is oldHash only the size and mtime are updated.
func (x *Index) indexFile(ctx context.Context, p, oldHash string) (bool, error) {
	f, err := x.v.Read(p)
	if err != nil {
		return false, err
	}
	defer f.Close()

	if f.Hash == oldHash {
		_, err := x.db.ExecContext(ctx, `UPDATE files SET size = ?, mtime = ? WHERE path = ?`,
			f.Size, f.Modified.UnixNano(), p)
		return false, err
	}

	kind := vault.KindOf(p)
	var body string
	if kind.IsText() && f.Size <= maxTextBytes {
		b, err := io.ReadAll(io.LimitReader(f, maxTextBytes))
		if err != nil {
			return false, err
		}
		if utf8.Valid(b) {
			body = string(b)
		}
	}
	var links []rawLink
	if kind == vault.KindMarkdown {
		links = extractLinks(body)
	}
	title := titleOf(p, kind, body)
	if kind == vault.KindHTML || kind == vault.KindSVG {
		body = stripTags(body)
	}

	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO files (path, name_key, size, mtime, hash, title, parser) VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (path) DO UPDATE SET name_key = excluded.name_key, size = excluded.size,
		   mtime = excluded.mtime, hash = excluded.hash, title = excluded.title, parser = excluded.parser
		 RETURNING id`,
		p, nameKey(p), f.Size, f.Modified.UnixNano(), f.Hash, title, parserVersion).Scan(&id)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM files_fts WHERE rowid = ?`, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO files_fts (rowid, path, title, body) VALUES (?, ?, ?, ?)`,
		id, p, title, body); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM links WHERE src = ?`, p); err != nil {
		return false, err
	}
	for i, l := range links {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO links (src, target, target_key, fragment, embed, seq) VALUES (?, ?, ?, ?, ?, ?)`,
			p, l.target, nameKey(l.target), l.fragment, boolInt(l.embed), i); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// remove drops p and everything under it from the index.
func (x *Index) remove(ctx context.Context, p string) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// "0" sorts right after "/": the range is everything under p/.
	const under = `(path = ?1 OR (path >= ?2 AND path < ?3))`
	args := []any{p, p + "/", p + "0"}
	stmts := []string{
		`DELETE FROM files_fts WHERE rowid IN (SELECT id FROM files WHERE ` + under + `)`,
		`DELETE FROM links WHERE src = ?1 OR (src >= ?2 AND src < ?3)`,
		`DELETE FROM files WHERE ` + under,
	}
	for _, q := range stmts {
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Apply updates the index for one change. It is a vault observer.
func (x *Index) Apply(ctx context.Context, c vault.Change) {
	x.mu.Lock()
	defer x.mu.Unlock()
	var err error
	switch c.Op {
	case vault.OpCreate, vault.OpWrite, vault.OpRestore:
		err = x.refresh(ctx, c.Path)
	case vault.OpMove:
		if err = x.remove(ctx, c.Path); err == nil {
			err = x.refresh(ctx, c.To)
		}
	case vault.OpDelete:
		err = x.remove(ctx, c.Path) // the trash is hidden: nothing to add
	}
	if err != nil {
		x.log.Error("index update failed", "op", string(c.Op), "err", err.Error())
	}
}

// refresh indexes the file at p, or everything under p if it is a folder.
func (x *Index) refresh(ctx context.Context, p string) error {
	if vault.Hidden(p) {
		return nil
	}
	e, err := x.v.Stat(p)
	if errors.Is(err, vault.ErrNotFound) {
		return x.remove(ctx, p)
	}
	if err != nil {
		return err
	}
	if !e.IsFolder() {
		_, err := x.indexFile(ctx, p, "")
		return err
	}
	return x.walkFiles(p, func(e vault.Entry) error {
		_, err := x.indexFile(ctx, e.Path, "")
		if errors.Is(err, vault.ErrNotFound) {
			return nil
		}
		return err
	})
}

var headingRE = regexp.MustCompile(`(?m)^#[ \t]+(.+?)[ \t#]*$`)

// titleOf is a note's first top-level heading, else the file name without
// its extension.
func titleOf(p string, kind vault.Kind, body string) string {
	if kind == vault.KindMarkdown {
		if m := headingRE.FindStringSubmatch(skipFrontMatter(body)); m != nil {
			return strings.TrimSpace(m[1])
		}
	}
	return strings.TrimSuffix(path.Base(p), path.Ext(p))
}

func skipFrontMatter(md string) string {
	if !strings.HasPrefix(md, "---\n") {
		return md
	}
	if i := strings.Index(md[4:], "\n---"); i >= 0 {
		return md[4+i+4:]
	}
	return md
}

var (
	scriptStyleRE = regexp.MustCompile(`(?is)<(script|style)\b.*?</(script|style)\s*>`)
	tagRE         = regexp.MustCompile(`(?s)<[^>]*>`)
)

// stripTags keeps the text of an HTML or SVG file for searching.
func stripTags(s string) string {
	s = scriptStyleRE.ReplaceAllString(s, " ")
	return tagRE.ReplaceAllString(s, " ")
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
