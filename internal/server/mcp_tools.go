package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/limit"
	"myacademia/internal/pdf"
	"myacademia/internal/sessions"
	"myacademia/internal/skills"
	"myacademia/internal/vault"
)

// Tool results stay well under the roughly 25,000 tokens a client keeps, so
// reads and listings come in pages of at most this many bytes.
const maxPageBytes = 40_000

const (
	maxPageLines = 2000
	maxPagesRead = 200 // of a PDF
	maxEdits     = 100
	maxToolText  = 16 << 20 // largest text file read_file and edit_file take
	maxToolImage = 4 << 20  // largest image read_file returns
	maxToolHist  = 100
)

var (
	errReadOnly = errors.New("forbidden: this API key is read-only")
	errInternal = errors.New("internal error")
)

func ptr[T any](v T) *T { return &v }

var readHints = &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: ptr(false)}

// addTools registers the vault tools. Descriptions lead with the words a
// tool search matches on.
func (s *Server) addTools(srv *mcp.Server, readOnly bool) {
	s.addFindTools(srv)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "read_file",
		Title:       "Read file",
		Description: "Read a vault file: its hash and text. Give the offset and limit of a place search found to read just that. Without them you get the start, up to 2,000 lines or 40 KB, and nextOffset to read on. A PDF gives the text of its pages, which offset and limit count: see a page with read_slide. Images come back as images. Set version (from file_history) to read an old version.",
		Annotations: readHints,
	}, s.toolRead)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "file_history",
		Title:       "File history",
		Description: "History of a vault file: its saved versions, newest first, with who changed it. Read one with read_file and version, at the path it gives if the file had another.",
		Annotations: readHints,
	}, s.toolHistory)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_skill",
		Title:       "Get skill",
		Description: "Skills: list the vault's skills, or get one skill's instructions (its SKILL.md) by name. Use it when your client did not load this server's skills.",
		Annotations: readHints,
	}, s.toolSkill)
	if readOnly {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "write_file",
		Title:       "Write file",
		Description: "Write a vault file: create it (leave out baseHash) or replace all of it (baseHash from your last read). Text only. Missing folders are created.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)},
	}, s.toolWrite)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "edit_file",
		Title:       "Edit file",
		Description: "Edit a vault file by replacing exact text, in one or more places at once. Each oldText must appear once, or set replaceAll. The edits are made in order, and all of them or none. Needs baseHash from your last read.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)},
	}, s.toolEdit)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "move",
		Title:       "Move or rename",
		Description: "Move or rename a vault file or folder. A file needs baseHash. The destination must not exist. Missing folders are created.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, s.toolMove)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "delete",
		Title:       "Delete to trash",
		Description: "Delete a vault file or folder by moving it to the trash (.trash/), where the user can restore it. A file needs baseHash.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)},
	}, s.toolDelete)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "upload_key",
		Title:       "Upload key",
		Description: "Upload files from your shell with no key setup: get a single-use upload key for a vault folder, then send one HTTP request of up to 100 files to the url it returns. File names may hold subfolders. The key lasts 10 minutes, works once, and writes only in that folder or below it. To replace a file, send the hash read_file gave in baseHashes. Use it for binary files and for bulk changes a program made, not to save typing a note. See the skill vault-over-http.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, s.toolUploadKey)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "checkpoint",
		Title:       "Checkpoint history",
		Description: "Checkpoint the vault's history now with a message, such as after a large change. Changes are also saved on a timer.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, s.toolCheckpoint)
}

// ---- inputs ----

type readIn struct {
	Path    string `json:"path" jsonschema:"vault path of the file, such as Fall 2026/CS451/Q&A.md"`
	Offset  int    `json:"offset,omitempty" jsonschema:"first line, or page of a PDF, from 1"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many lines, up to 2000, or pages"`
	Version string `json:"version,omitempty" jsonschema:"a version id from file_history, to read the file as it was then"`
}

type historyIn struct {
	Path  string `json:"path" jsonschema:"vault path of the file"`
	Limit int    `json:"limit,omitempty" jsonschema:"most versions, up to 100. Default 20"`
}

type skillIn struct {
	Name string `json:"name,omitempty" jsonschema:"the skill to get, such as how-i-learn. Leave out to list the skills"`
}

type writeIn struct {
	Path     string `json:"path" jsonschema:"vault path of the file"`
	Content  string `json:"content" jsonschema:"the whole new text of the file"`
	BaseHash string `json:"baseHash,omitempty" jsonschema:"hash of the file you are replacing, from your last read. Leave out to create a new file"`
}

type editIn struct {
	Path     string    `json:"path" jsonschema:"vault path of the file"`
	Edits    []oneEdit `json:"edits" jsonschema:"the replacements, in order"`
	BaseHash string    `json:"baseHash" jsonschema:"hash of the file from your last read"`
}

type oneEdit struct {
	OldText    string `json:"oldText" jsonschema:"exact text to replace, with enough around it to be unique"`
	NewText    string `json:"newText" jsonschema:"text to put in its place"`
	ReplaceAll bool   `json:"replaceAll,omitempty" jsonschema:"replace every occurrence of oldText"`
}

type moveIn struct {
	From     string `json:"from" jsonschema:"current vault path"`
	To       string `json:"to" jsonschema:"new vault path"`
	BaseHash string `json:"baseHash,omitempty" jsonschema:"hash of the file, from your last read. Not for folders"`
}

type deleteIn struct {
	Path     string `json:"path" jsonschema:"vault path of the file or folder"`
	BaseHash string `json:"baseHash,omitempty" jsonschema:"hash of the file, from your last read. Not for folders"`
}

type checkpointIn struct {
	Message string `json:"message" jsonschema:"what this point in history is, such as Rewrote the graphs notes"`
}

// ---- read tools ----

type readMeta struct {
	Hash       string     `json:"hash"`
	Lines      string     `json:"lines,omitempty"` // such as 71-86 of 358
	Pages      string     `json:"pages,omitempty"` // the same, of a PDF
	NextOffset int        `json:"nextOffset,omitempty"`
	Note       string     `json:"note,omitempty"`
	Lease      *leaseJSON `json:"lease,omitempty"`
}

var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func (s *Server) toolRead(ctx context.Context, req *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, any, error) {
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return nil, nil, s.toolError("read_file", vault.ErrBadPath)
	}
	kind := vault.KindOf(p)
	img := imageTypes[mimeOf(p)]
	var meta readMeta
	var data []byte
	var pages []string
	var total int // the PDF's pages
	if in.Version != "" {
		data, err = s.readVersion(ctx, in.Version, p)
		if err != nil {
			return nil, nil, s.toolError("read_file", err)
		}
		meta.Hash = vault.HashBytes(data)
	} else {
		e, err := s.vault.Stat(p)
		if err != nil {
			return nil, nil, s.pathError(ctx, "read_file", p, err)
		}
		if e.IsFolder() {
			return nil, nil, errors.New("is_folder: that path is a folder. Use list_folder")
		}
		if l, held, err := s.leases.Get(ctx, p); err == nil && held {
			meta.Lease = &leaseJSON{Holder: l.Holder, ExpiresAt: l.ExpiresAt}
		}
		switch {
		case kind.IsText() && e.Size <= maxToolText:
			data, meta.Hash, err = s.readAll(p, maxToolText)
		case img && e.Size <= maxToolImage:
			data, meta.Hash, err = s.readAll(p, maxToolImage)
		case kind == vault.KindPDF:
			pages, total, meta.Hash, err = s.readPDF(ctx, p, in.Offset, in.Limit)
			if bp, ok := errors.AsType[*pdf.BadPageError](err); ok {
				return nil, nil, fmt.Errorf("bad_offset: the PDF has %d pages", bp.Pages)
			}
			if err != nil && meta.Hash != "" {
				// Its hash is still wanted, to move or replace it.
				meta.Note, err = s.pdfError("read_file", err).Error(), nil
			}
		default:
			meta.Hash, err = s.hashOnly(p)
		}
		if err != nil {
			return nil, nil, s.toolError("read_file", err)
		}
	}
	meta.Hash = vault.ShortHash(meta.Hash)

	if actor, err := writer(req); err == nil {
		s.touched(ctx, actor, p, sessions.Read)
	}
	out := func(more ...mcp.Content) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: append([]mcp.Content{jsonContent(meta)}, more...)}, nil, nil
	}
	switch {
	case data != nil && kind.IsText() && utf8.Valid(data):
		text, first, last, total, err := page(string(data), in.Offset, in.Limit)
		if err != nil {
			return nil, nil, err
		}
		if total == 0 {
			meta.Note = "the file is empty"
			return out()
		}
		meta.Lines = fmt.Sprintf("%d-%d of %d", first, last, total)
		if last < total {
			meta.NextOffset = last + 1
		}
		return out(&mcp.TextContent{Text: text})
	case data != nil && img && int64(len(data)) <= maxToolImage:
		return out(&mcp.ImageContent{Data: data, MIMEType: mimeOf(p)})
	case pages != nil:
		if len(pages) == total && !slices.ContainsFunc(pages, func(t string) bool { return t != "" }) {
			meta.Note = fmt.Sprintf("none of its %d pages has text, as in a scan. See them with read_slide", total)
			return out()
		}
		first := max(in.Offset, 1)
		text, last := pageText(pages, first)
		meta.Pages = fmt.Sprintf("%d-%d of %d", first, last, total)
		if last < total {
			meta.NextOffset = last + 1
		}
		return out(&mcp.TextContent{Text: text})
	}
	meta.Note = cmp.Or(meta.Note, "not shown here: too large or not text. Download it over HTTP (skill vault-over-http)")
	return out()
}

// readPDF reads the text of a PDF's pages from offset on, at most limit of
// them, and gives its page count and hash.
func (s *Server) readPDF(ctx context.Context, p string, offset, limit int) (pages []string, total int, hash string, err error) {
	f, err := s.vault.Read(p)
	if err != nil {
		return nil, 0, "", err
	}
	defer f.Close()
	if limit < 1 || limit > maxPagesRead {
		limit = maxPagesRead
	}
	offset = min(max(offset, 1), math.MaxInt32)
	pages, total, err = s.pdf.Text(ctx, f.File, offset, offset+limit-1)
	return pages, total, f.Hash, err
}

// pageText puts pages together, about maxPageBytes of them. The first has
// the number first, and last is the last one that fit.
func pageText(pages []string, first int) (text string, last int) {
	var b strings.Builder
	last = first - 1
	for _, t := range pages {
		t = cmp.Or(t, "(no text. See it with read_slide)")
		if len(t) > maxPageBytes {
			t = cutUTF8(t, maxPageBytes) + "\n(the rest of this page is too long to show. See it with read_slide)"
		}
		t = fmt.Sprintf("--- page %d ---\n%s\n", last+1, t)
		if b.Len() > 0 && b.Len()+len(t) > maxPageBytes {
			break
		}
		b.WriteString(t)
		last++
	}
	return b.String(), last
}

// page returns lines offset.. of text, at most limit lines and maxPageBytes
// bytes. A first line longer than a page is cut.
func page(text string, offset, limit int) (out string, first, last, total int, err error) {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	total = len(lines)
	if total == 0 {
		return "", 0, 0, 0, nil
	}
	if offset < 1 {
		offset = 1
	}
	if limit < 1 || limit > maxPageLines {
		limit = maxPageLines
	}
	if offset > total {
		return "", 0, 0, total, fmt.Errorf("bad_offset: the file has %d lines", total)
	}
	var b strings.Builder
	last = offset - 1
	for i := offset - 1; i < total && i < offset-1+limit; i++ {
		if b.Len()+len(lines[i]) > maxPageBytes {
			if b.Len() == 0 {
				b.WriteString(cutUTF8(lines[i], maxPageBytes))
				last = i + 1
			}
			break
		}
		b.WriteString(lines[i])
		last = i + 1
	}
	return b.String(), offset, last, total, nil
}

func cutUTF8(s string, n int) string {
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

type versionOut struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Path    string    `json:"path,omitempty"` // where the file was, if not where it is
	Title   string    `json:"title,omitempty"`
	Changes []string  `json:"changes,omitempty"`
}

func (s *Server) toolHistory(ctx context.Context, _ *mcp.CallToolRequest, in historyIn) (*mcp.CallToolResult, any, error) {
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return nil, nil, s.toolError("file_history", vault.ErrBadPath)
	}
	limit := in.Limit
	if limit < 1 {
		limit = 20
	}
	vs, err := s.history.Repo().Versions(ctx, p, min(limit, maxToolHist))
	if err != nil {
		return nil, nil, s.toolError("file_history", err)
	}
	out := make([]versionOut, len(vs))
	for i, v := range vs {
		title, changes := v.Said()
		out[i] = versionOut{ID: v.ID, Time: v.Time, Title: title}
		if v.Path != p {
			out[i].Path = v.Path
		}
		for _, c := range changes {
			out[i].Changes = append(out[i].Changes, c.Did+" by "+c.Actor)
		}
	}
	return jsonResult(map[string]any{"path": p, "versions": out}), nil, nil
}

func (s *Server) toolSkill(ctx context.Context, _ *mcp.CallToolRequest, in skillIn) (*mcp.CallToolResult, any, error) {
	if in.Name == "" {
		all, err := skills.List(s.vault)
		if err != nil {
			return nil, nil, s.toolError("get_skill", err)
		}
		return jsonResult(map[string]any{"skills": all, "next": "call get_skill with a name to read one"}), nil, nil
	}
	sk, err := skills.Get(s.vault, in.Name)
	if errors.Is(err, skills.ErrNotFound) || (err == nil && sk.Text == "") {
		return nil, nil, errors.New("not_found: no such skill. Call get_skill without a name to list them")
	}
	if err != nil {
		return nil, nil, s.toolError("get_skill", err)
	}
	others := []string{}
	for _, f := range sk.Files {
		if f.Rel != skills.MainFile {
			others = append(others, f.Path)
		}
	}
	meta := map[string]any{"name": sk.Name, "path": sk.Path, "otherFiles": others}
	if sk.Problem != "" {
		meta["problem"] = sk.Problem
	}
	return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(meta), &mcp.TextContent{Text: sk.Text}}}, nil, nil
}

// ---- write tools ----

// writer is the actor a write is recorded under. Read-only keys never get
// the write tools, and this refuses them again.
func writer(req *mcp.CallToolRequest) (string, error) {
	if req.Extra == nil {
		return "", errReadOnly
	}
	p, ok := principalFromToken(req.Extra.TokenInfo)
	if !ok || p.ReadOnly {
		return "", errReadOnly
	}
	return p.Actor(), nil
}

func (s *Server) toolWrite(ctx context.Context, req *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return nil, nil, s.toolError("write_file", vault.ErrBadPath)
	}
	// The write lands only over the version checked.
	if vault.KindOf(p) == vault.KindMarkdown {
		if err := s.checkNote(p, in.BaseHash, in.Content); err != nil {
			return nil, nil, s.toolNoteError("write_file", err)
		}
	}
	w, err := s.vault.Write(ctx, actor, p, strings.NewReader(in.Content), in.BaseHash)
	if err != nil {
		return nil, nil, s.toolError("write_file", err)
	}
	s.touchedWrite(ctx, actor, w)
	return jsonResult(map[string]any{"hash": vault.ShortHash(w.Hash), "created": w.Created}), nil, nil
}

func (s *Server) toolEdit(ctx context.Context, req *mcp.CallToolRequest, in editIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return nil, nil, s.toolError("edit_file", vault.ErrBadPath)
	}
	if len(in.Edits) == 0 || len(in.Edits) > maxEdits {
		return nil, nil, fmt.Errorf("bad_request: give 1 to %d edits", maxEdits)
	}
	if !vault.KindOf(p).IsText() {
		return nil, nil, errors.New("not_text: only text files can be edited")
	}
	data, hash, err := s.readAll(p, maxToolText)
	if err != nil {
		return nil, nil, s.pathError(ctx, "edit_file", p, err)
	}
	if !vault.SameHash(in.BaseHash, hash) {
		reason := "changed"
		if in.BaseHash == "" {
			reason = "base_required"
		}
		return nil, nil, s.toolError("edit_file", &vault.ConflictError{Current: hash, Reason: reason})
	}
	note := vault.KindOf(p) == vault.KindMarkdown
	most, tooLarge := maxToolText, error(errTooBigForTool)
	if note {
		most, tooLarge = maxKeyNote, errNoteTooLarge
	}
	text, replaced := string(data), 0
	for i, e := range in.Edits {
		var n int
		text, n, err = replace(text, e, most)
		if errors.Is(err, vault.ErrTooLarge) {
			return nil, nil, s.toolNoteError("edit_file", tooLarge)
		}
		if err != nil {
			if len(in.Edits) > 1 {
				err = fmt.Errorf("%w. That was edit %d of %d, and none was made", err, i+1, len(in.Edits))
			}
			return nil, nil, err
		}
		replaced += n
	}
	if note {
		if err := checkSyntax(string(data), text); err != nil {
			return nil, nil, err
		}
	}
	// hash is the version before was read at, so nothing written since is lost.
	w, err := s.vault.Write(ctx, actor, p, strings.NewReader(text), hash)
	if err != nil {
		return nil, nil, s.toolError("edit_file", err)
	}
	s.touchedWrite(ctx, actor, w)
	return jsonResult(map[string]any{"hash": vault.ShortHash(w.Hash), "replaced": replaced}), nil, nil
}

// replace makes one edit in text, which may grow to most bytes, and counts
// the replacements.
func replace(text string, e oneEdit, most int) (string, int, error) {
	if e.OldText == "" {
		return "", 0, errors.New("bad_request: oldText is empty. Use write_file to replace the whole file")
	}
	n := strings.Count(text, e.OldText)
	// Models write \n. A file with CRLF endings still matches.
	if n == 0 && strings.Contains(text, "\r\n") && !strings.Contains(e.OldText, "\r\n") {
		e.OldText = strings.ReplaceAll(e.OldText, "\n", "\r\n")
		e.NewText = strings.ReplaceAll(e.NewText, "\n", "\r\n")
		n = strings.Count(text, e.OldText)
	}
	switch {
	case n == 0:
		return "", 0, errors.New("not_found: oldText is not in the file. Read it again and copy the text exactly")
	case n > 1 && !e.ReplaceAll:
		return "", 0, fmt.Errorf("ambiguous: oldText appears %d times. Add surrounding text to make it unique, or set replaceAll", n)
	}
	// The new size is checked before the text is built: a short oldText
	// replaced often by a long newText could ask for terabytes.
	if size := len(text) + n*(len(e.NewText)-len(e.OldText)); size > most {
		return "", 0, vault.ErrTooLarge
	}
	return strings.ReplaceAll(text, e.OldText, e.NewText), n, nil
}

func (s *Server) toolMove(ctx context.Context, req *mcp.CallToolRequest, in moveIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	// A file that becomes a note is checked as if written new. The move
	// lands only over the version checked.
	base, err := s.checkMove(in.From, in.To, in.BaseHash)
	if err != nil {
		return nil, nil, s.pathError(ctx, "move", in.From, err)
	}
	e, err := s.vault.Move(ctx, actor, in.From, in.To, base)
	if err != nil {
		return nil, nil, s.pathError(ctx, "move", in.From, err)
	}
	s.moved(ctx, actor, in.From, e)
	return jsonResult(map[string]any{"from": in.From, "to": e.Path, "type": e.Type}), nil, nil
}

func (s *Server) toolDelete(ctx context.Context, req *mcp.CallToolRequest, in deleteIn) (*mcp.CallToolResult, any, error) {
	actor, err := writer(req)
	if err != nil {
		return nil, nil, err
	}
	p, err := vault.Clean(in.Path)
	if err != nil {
		return nil, nil, s.toolError("delete", err)
	}
	// Removing something for good is left to the user, in the web app.
	if p == "" || vault.InTrash(p) {
		return nil, nil, errors.New("forbidden: the vault root and the trash cannot be deleted here")
	}
	trashPath, err := s.vault.Delete(ctx, actor, p, in.BaseHash)
	if err != nil {
		return nil, nil, s.pathError(ctx, "delete", p, err)
	}
	return jsonResult(map[string]any{"path": p, "trashPath": trashPath}), nil, nil
}

func (s *Server) toolCheckpoint(ctx context.Context, req *mcp.CallToolRequest, in checkpointIn) (*mcp.CallToolResult, any, error) {
	if _, err := writer(req); err != nil {
		return nil, nil, err
	}
	msg := strings.TrimSpace(in.Message)
	if !validMessage(msg) {
		return nil, nil, errors.New("bad_request: message must be 1 to 2000 characters of text")
	}
	id, err := s.history.Commit(ctx, msg)
	if err != nil {
		return nil, nil, s.toolError("checkpoint", err)
	}
	return jsonResult(map[string]any{"committed": id != "", "id": id}), nil, nil
}

// ---- helpers ----

// toolError puts a vault, lease or history error into words for the agent,
// with what to do next. Anything unexpected is logged and hidden.
func (s *Server) toolError(tool string, err error) error {
	_, p, ok := s.describeVaultError(err)
	if !ok {
		if errors.Is(err, errTooBigForTool) {
			return errors.New("too_large: the file is too large for this tool. Use the HTTP API (skill vault-over-http)")
		}
		s.log.Error("mcp tool failed", "route", "/mcp", "tool", tool, "err", err.Error())
		return errInternal
	}
	msg := p.Code + ": " + p.Error
	switch p.Code {
	case "conflict":
		if p.CurrentHash != "" {
			msg += ". Its hash now is " + vault.ShortHash(p.CurrentHash)
		}
		msg += ". Read the file again and redo your change on its current text"
	case "exists":
		if p.CurrentHash != "" {
			msg += ". Its hash is " + vault.ShortHash(p.CurrentHash)
		}
	case "busy":
		who := p.Holder
		if who == "web" {
			who = "the user, in the web editor"
		}
		msg = fmt.Sprintf("busy: the file is being edited by %s until %s. Wait and try again, or ask the user", who, p.ExpiresAt.UTC().Format(time.RFC3339))
	case "disk_full":
		s.log.Error("mcp tool failed", "route", "/mcp", "tool", tool, "err", err.Error())
	case "protected":
		msg += ". It can be edited, or reset to its default in the web app"
	}
	return errors.New(msg)
}

var errTooBigForTool = errors.New("too large for a tool")

// readAll reads a whole vault file of at most limit bytes, with its hash.
func (s *Server) readAll(p string, limit int64) ([]byte, string, error) {
	f, err := s.vault.Read(p)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	if f.Size > limit {
		return nil, "", errTooBigForTool
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(b)) > limit {
		return nil, "", errTooBigForTool
	}
	// The open handle is what the hash describes, even if the file was replaced meanwhile.
	return b, f.Hash, nil
}

func (s *Server) hashOnly(p string) (string, error) {
	f, err := s.vault.Read(p)
	if err != nil {
		return "", err
	}
	f.Close()
	return f.Hash, nil
}

// readVersion reads a file as it was in a version, up to maxToolText bytes.
func (s *Server) readVersion(ctx context.Context, id, p string) ([]byte, error) {
	var buf bytes.Buffer
	w := &limit.Writer{W: &buf, Left: maxToolText, Err: errTooBigForTool}
	if err := s.history.Repo().Show(ctx, id, p, w); err != nil {
		if w.Over {
			return nil, errTooBigForTool
		}
		return nil, err
	}
	return buf.Bytes(), nil
}

func textResult(t string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: t}}}
}

func jsonContent(v any) *mcp.TextContent {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // paths hold &
	if err := enc.Encode(v); err != nil {
		return &mcp.TextContent{Text: `{"error":"internal error"}`}
	}
	return &mcp.TextContent{Text: strings.TrimSpace(b.String())}
}

func jsonResult(v any) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(v)}}
}

func humanSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
}
