package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/sessions"
	"myacademia/internal/skills"
	"myacademia/internal/vault"
)

// Tool results stay well under the roughly 25,000 tokens a client keeps, so
// reads and listings come in pages of at most this many bytes.
const maxPageBytes = 40_000

const (
	maxPageLines  = 2000
	maxToolText   = 16 << 20 // largest text file read_file and edit_file take
	maxToolImage  = 4 << 20  // largest image read_file returns
	maxToolSearch = 50
	maxToolHist   = 100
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
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_folder",
		Title:       "List folder",
		Description: "List a vault folder: its files and subfolders, with sizes and dates. Folders end in /. Leave path empty for the vault root. Set recursive to list everything under the folder.",
		Annotations: readHints,
	}, s.toolList)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "read_file",
		Title:       "Read file",
		Description: "Read a vault file: its hash and text, a page at a time (2,000 lines or 40 KB). Pass nextOffset as offset to read on. Images come back as images. For PDFs and other binary files you get the hash and size. Set version (from file_history) to read an old version.",
		Annotations: readHints,
	}, s.toolRead)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "search",
		Title:       "Search",
		Description: "Search the vault: the full text of notes and text files (kind text, the default, each word matching as a word prefix), or file paths (kind name).",
		Annotations: readHints,
	}, s.toolSearch)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_links",
		Title:       "Links and backlinks",
		Description: "Links and backlinks of a note: its {link} and {embed} calls resolved to vault paths, and the notes that link to it.",
		Annotations: readHints,
	}, s.toolLinks)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "file_history",
		Title:       "File history",
		Description: "History of a vault file: its saved versions, newest first, with who changed it. Read one with read_file and version.",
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
		Description: "Edit a vault file by replacing exact text: oldText must appear once, or set replaceAll. Needs baseHash from your last read.",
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

type listIn struct {
	Path      string `json:"path,omitempty" jsonschema:"folder to list, such as Fall 2026/CS451. Empty for the vault root"`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"list everything under the folder, not only what is directly in it"`
}

type readIn struct {
	Path    string `json:"path" jsonschema:"vault path of the file, such as Fall 2026/CS451/Q&A.md"`
	Offset  int    `json:"offset,omitempty" jsonschema:"first line to return, counting from 1"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most lines to return, up to 2000"`
	Version string `json:"version,omitempty" jsonschema:"a version id from file_history, to read the file as it was then"`
}

type searchIn struct {
	Query string `json:"query" jsonschema:"words to find"`
	Kind  string `json:"kind,omitempty" jsonschema:"text (the default) searches contents, name searches file paths"`
	Limit int    `json:"limit,omitempty" jsonschema:"most results, up to 50. Default 20"`
}

type pathIn struct {
	Path string `json:"path" jsonschema:"vault path, such as Fall 2026/CS451/Q&A.md"`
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
	Path       string `json:"path" jsonschema:"vault path of the file"`
	OldText    string `json:"oldText" jsonschema:"exact text to replace, with enough around it to be unique"`
	NewText    string `json:"newText" jsonschema:"text to put in its place"`
	BaseHash   string `json:"baseHash" jsonschema:"hash of the file from your last read"`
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

func (s *Server) toolList(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, any, error) {
	p, err := vault.Clean(in.Path)
	if err != nil {
		return nil, nil, s.toolError("list_folder", err)
	}
	e, err := s.vault.Stat(p)
	if err != nil {
		return nil, nil, s.toolError("list_folder", err)
	}
	if !e.IsFolder() {
		return nil, nil, errors.New("not_folder: that path is a file. Use read_file")
	}
	var b strings.Builder
	shown, more := 0, 0
	add := func(c vault.Entry) {
		if b.Len() >= maxPageBytes {
			more++
			return
		}
		shown++
		if c.IsFolder() {
			fmt.Fprintf(&b, "%s/\n", c.Path)
		} else {
			fmt.Fprintf(&b, "%s  %s  %s\n", c.Path, humanSize(c.Size), c.Modified.Format("2006-01-02"))
		}
	}
	if in.Recursive {
		err = s.vault.Walk(p, func(c vault.Entry) error {
			if c.Path == vault.TrashDir {
				return vault.SkipFolder
			}
			add(c)
			return nil
		})
	} else {
		var entries []vault.Entry
		entries, err = s.vault.List(p)
		for _, c := range entries {
			add(c)
		}
	}
	if err != nil {
		return nil, nil, s.toolError("list_folder", err)
	}
	if shown == 0 {
		b.WriteString("(empty folder)\n")
	}
	if more > 0 {
		fmt.Fprintf(&b, "(%d more not shown. List a subfolder.)\n", more)
	}
	return textResult(b.String()), nil, nil
}

type readMeta struct {
	Path       string     `json:"path"`
	Version    string     `json:"version,omitempty"`
	Hash       string     `json:"hash"`
	Size       int64      `json:"size"`
	Kind       vault.Kind `json:"kind"`
	Lines      string     `json:"lines,omitempty"`
	TotalLines int        `json:"totalLines"`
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
	meta := readMeta{Path: p, Kind: kind, Version: in.Version}
	img := imageTypes[mimeOf(p)]
	var data []byte
	switch {
	case in.Version != "":
		data, err = s.readVersion(ctx, in.Version, p)
		if err != nil {
			return nil, nil, s.toolError("read_file", err)
		}
		meta.Hash, meta.Size = hashOf(data), int64(len(data))
	default:
		e, err := s.vault.Stat(p)
		if err != nil {
			return nil, nil, s.toolError("read_file", err)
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
		default:
			meta.Hash, err = s.hashOnly(p)
		}
		if err != nil {
			return nil, nil, s.toolError("read_file", err)
		}
		meta.Size = e.Size
	}

	if actor, err := writer(req); err == nil {
		s.touched(ctx, actor, p, sessions.Read)
	}
	switch {
	case data != nil && kind.IsText() && utf8.Valid(data):
		text, first, last, total, err := page(string(data), in.Offset, in.Limit)
		if err != nil {
			return nil, nil, err
		}
		meta.TotalLines = total
		if total == 0 {
			meta.Note = "the file is empty"
			return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(meta)}}, nil, nil
		}
		meta.Lines = fmt.Sprintf("%d-%d", first, last)
		if last < total {
			meta.NextOffset = last + 1
		}
		return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(meta), &mcp.TextContent{Text: text}}}, nil, nil
	case data != nil && img && int64(len(data)) <= maxToolImage:
		return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(meta), &mcp.ImageContent{Data: data, MIMEType: mimeOf(p)}}}, nil, nil
	}
	meta.Note = "not shown here: too large or not text. Download it over HTTP (skill vault-over-http)"
	return &mcp.CallToolResult{Content: []mcp.Content{jsonContent(meta)}}, nil, nil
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

func (s *Server) toolSearch(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
	limit := in.Limit
	if limit < 1 {
		limit = 20
	}
	limit = min(limit, maxToolSearch)
	var hits any
	var err error
	switch in.Kind {
	case "", "text":
		hits, err = s.index.Search(ctx, in.Query, limit)
	case "name":
		hits, err = s.index.FindNames(ctx, in.Query, limit)
	default:
		return nil, nil, errors.New("bad_kind: kind must be text or name")
	}
	if err != nil {
		// SQLite's message could quote the query, so none of it is logged.
		s.log.Error("search failed", "route", "/mcp", "tool", "search")
		return nil, nil, errInternal
	}
	return jsonResult(map[string]any{"results": hits}), nil, nil
}

func (s *Server) toolLinks(ctx context.Context, _ *mcp.CallToolRequest, in pathIn) (*mcp.CallToolResult, any, error) {
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return nil, nil, s.toolError("get_links", vault.ErrBadPath)
	}
	if _, err := s.vault.Stat(p); err != nil {
		return nil, nil, s.toolError("get_links", err)
	}
	out, back, err := s.index.Links(ctx, p)
	if err != nil {
		return nil, nil, s.toolError("get_links", err)
	}
	return jsonResult(map[string]any{"path": p, "links": out, "backlinks": back}), nil, nil
}

type versionOut struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Summary string    `json:"summary"`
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
		out[i] = versionOut{ID: v.ID, Time: v.Time, Summary: summaryFor(v.Message, p)}
	}
	return jsonResult(map[string]any{"path": p, "versions": out}), nil, nil
}

// summaryFor keeps a commit message's title and the lines about p, since a
// sync commit lists every file it saved.
func summaryFor(message, p string) string {
	lines := strings.Split(strings.TrimSpace(message), "\n")
	keep := []string{lines[0]}
	for _, l := range lines[1:] {
		if strings.Contains(l, p) {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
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
	return jsonResult(map[string]any{"path": w.Path, "hash": w.Hash, "size": w.Size, "created": w.Created}), nil, nil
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
	if in.OldText == "" {
		return nil, nil, errors.New("bad_request: oldText is empty. Use write_file to replace the whole file")
	}
	if !vault.KindOf(p).IsText() {
		return nil, nil, errors.New("not_text: only text files can be edited")
	}
	data, hash, err := s.readAll(p, maxToolText)
	if err != nil {
		return nil, nil, s.toolError("edit_file", err)
	}
	if in.BaseHash != hash {
		reason := "changed"
		if in.BaseHash == "" {
			reason = "base_required"
		}
		return nil, nil, s.toolError("edit_file", &vault.ConflictError{Current: hash, Reason: reason})
	}
	text := string(data)
	oldText, newText := in.OldText, in.NewText
	n := strings.Count(text, oldText)
	// Models write \n. A file with CRLF endings still matches.
	if n == 0 && strings.Contains(text, "\r\n") && !strings.Contains(oldText, "\r\n") {
		oldText = strings.ReplaceAll(oldText, "\n", "\r\n")
		newText = strings.ReplaceAll(newText, "\n", "\r\n")
		n = strings.Count(text, oldText)
	}
	switch {
	case n == 0:
		return nil, nil, errors.New("not_found: oldText is not in the file. Read it again and copy the text exactly")
	case n > 1 && !in.ReplaceAll:
		return nil, nil, fmt.Errorf("ambiguous: oldText appears %d times. Add surrounding text to make it unique, or set replaceAll", n)
	}
	// The new size is checked before the text is built: a short oldText
	// replaced often by a long newText could ask for terabytes.
	times := int64(1)
	if in.ReplaceAll {
		times = int64(n)
	}
	size := int64(len(text)) + times*(int64(len(newText))-int64(len(oldText)))
	if size > s.vault.MaxFileSize() {
		return nil, nil, s.toolError("edit_file", vault.ErrTooLarge)
	}
	note := vault.KindOf(p) == vault.KindMarkdown
	if note && size > maxKeyNote {
		return nil, nil, errNoteTooLarge
	}
	before := text
	if in.ReplaceAll {
		text = strings.ReplaceAll(text, oldText, newText)
	} else {
		text = strings.Replace(text, oldText, newText, 1)
	}
	if note {
		if err := checkSyntax(before, text); err != nil {
			return nil, nil, err
		}
	}
	// hash is the version before was read at, so nothing written since is lost.
	w, err := s.vault.Write(ctx, actor, p, strings.NewReader(text), hash)
	if err != nil {
		return nil, nil, s.toolError("edit_file", err)
	}
	s.touchedWrite(ctx, actor, w)
	return jsonResult(map[string]any{"path": w.Path, "hash": w.Hash, "size": w.Size, "replaced": n}), nil, nil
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
		return nil, nil, s.toolNoteError("move", err)
	}
	e, err := s.vault.Move(ctx, actor, in.From, in.To, base)
	if err != nil {
		return nil, nil, s.toolError("move", err)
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
		return nil, nil, s.toolError("delete", err)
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
			msg += ". Its hash now is " + p.CurrentHash
		}
		msg += ". Read the file again and redo your change on its current text"
	case "exists":
		if p.CurrentHash != "" {
			msg += ". Its hash is " + p.CurrentHash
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
	w := &capWriter{w: &buf, left: maxToolText}
	if err := s.history.Repo().Show(ctx, id, p, w); err != nil {
		if w.over {
			return nil, errTooBigForTool
		}
		return nil, err
	}
	return buf.Bytes(), nil
}

type capWriter struct {
	w    io.Writer
	left int64
	over bool
}

func (c *capWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		c.over = true
		return 0, errTooBigForTool
	}
	c.left -= int64(len(p))
	return c.w.Write(p)
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func textResult(t string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: t}}}
}

func jsonContent(v any) *mcp.TextContent {
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(`{"error":"internal error"}`)
	}
	return &mcp.TextContent{Text: string(b)}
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
