package index

import (
	"context"
	"database/sql"
	"errors"

	"myacademia/internal/pdf"
	"myacademia/internal/vault"
)

// The text of PDFs is read apart from the rest. Poppler can take a while,
// and a change is indexed with the vault locked.

// unread is the parser of a PDF whose text is not in the index yet. Until
// then it is found by its name.
const unread = -parserVersion

// Run reads the text of PDFs as they come in, until ctx is done.
func (x *Index) Run(ctx context.Context) {
	for {
		if n := x.ReadPDFs(ctx); n > 0 {
			x.log.Info("PDF text indexed", "files", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-x.wake:
		}
	}
}

// poke has Run look for unread PDFs.
func (x *Index) poke() {
	select {
	case x.wake <- struct{}{}:
	default: // it will look already
	}
}

// ReadPDFs reads the text of every unread PDF and counts them. One that
// fails stays unread for the next call.
func (x *Index) ReadPDFs(ctx context.Context) (n int) {
	x.reading.Lock()
	defer x.reading.Unlock()
	todo, err := x.unreadPDFs(ctx)
	if err != nil && ctx.Err() == nil {
		x.log.Error("list the PDFs to read", "err", err.Error())
	}
	for p, hash := range todo {
		if x.slow[hash] {
			continue
		}
		err := x.readPDF(ctx, p, hash)
		switch {
		case ctx.Err() != nil, errors.Is(err, pdf.ErrMissing):
			return n // the server warns of missing tools when it starts
		case err == nil:
			n++
			continue
		case errors.Is(err, pdf.ErrTimeout):
			x.slow[hash] = true // not again before a restart
		}
		// An error of poppler's says nothing of the file.
		x.log.Warn("a PDF's text was not read", "err", err.Error())
	}
	return n
}

// unreadPDFs maps the path of each unread PDF to its hash.
func (x *Index) unreadPDFs(ctx context.Context) (map[string]string, error) {
	rows, err := x.db.QueryContext(ctx, `SELECT path, hash FROM files WHERE parser = ?`, unread)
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

// readPDF puts the text of the PDF at p in the index, if its hash is still
// hash. A file poppler cannot open has no text.
func (x *Index) readPDF(ctx context.Context, p, hash string) error {
	f, err := x.v.Read(p)
	if errors.Is(err, vault.ErrNotFound) {
		return nil // Apply or Reconcile takes it out
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if f.Hash != hash {
		return nil // and here they index it again
	}
	pages, _, err := x.pdf.Text(ctx, f.File, 1, maxFileParts)
	if err != nil && !errors.Is(err, pdf.ErrNotPDF) {
		return err
	}
	parts := pageParts(pages)
	if len(parts) == 0 {
		parts = []part{{}}
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	var title string
	err = tx.QueryRowContext(ctx, `UPDATE files SET parser = ? WHERE path = ? AND hash = ? AND parser = ? RETURNING id, title`,
		parserVersion, p, hash, unread).Scan(&id, &title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // changed while it was read
	}
	if err != nil {
		return err
	}
	if err := putParts(ctx, tx, id, p, title, parts); err != nil {
		return err
	}
	return tx.Commit()
}
