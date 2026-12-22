package server

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/index"
	"myacademia/internal/vault"
)

// The tools that find things: search, list_folder and get_links. Their
// results are text with each path written once, which costs Claude less to
// read than JSON.

const (
	maxToolSearch = 50
	// maxListImages is the most images a recursive listing names in a folder.
	maxListImages = 20
)

type listIn struct {
	Path      string `json:"path,omitempty" jsonschema:"folder to list, such as Fall 2026/CS451. Empty for the vault root"`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"list everything under the folder, not only what is directly in it"`
}

type searchIn struct {
	Query string `json:"query" jsonschema:"words to find"`
	Path  string `json:"path,omitempty" jsonschema:"search only this folder or file"`
	Limit int    `json:"limit,omitempty" jsonschema:"most files, up to 50. Default 8"`
}

type pathIn struct {
	Path string `json:"path" jsonschema:"vault path, such as Fall 2026/CS451/Q&A.md"`
}

func (s *Server) addFindTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "search",
		Title:       "Search",
		Description: `Search the vault for words: notes, slides (the text of PDFs), Q&A and session recaps. Returns places, best first: the file, then lines or page, the headings above and the matching text. Read a place with read_file: lines 120-168 is offset 120, limit 49, and p.7 is offset 7, limit 1. It matches words and their endings, not meaning, so if a place is missing search again with the words a note or lecture would use. LaTeX works, such as \kappa(A).`,
		Annotations: readHints,
	}, s.toolSearch)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_folder",
		Title:       "List folder",
		Description: "List a vault folder: each folder's path on a line ending in /, then its files with size and date. Leave path empty for the vault root. recursive lists everything under the folder, many images as a count. To find something, use search.",
		Annotations: readHints,
	}, s.toolList)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_links",
		Title:       "Links and backlinks",
		Description: "Links and backlinks of a note: the files it links to or embeds, with the headings or pages, and the notes that link to it.",
		Annotations: readHints,
	}, s.toolLinks)
}

func (s *Server) toolSearch(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
	limit := in.Limit
	if limit < 1 {
		limit = 8
	}
	under, err := vault.Clean(in.Path)
	if err != nil {
		return nil, nil, s.toolError("search", err)
	}
	if _, err := s.vault.Stat(under); err != nil {
		return nil, nil, s.pathError(ctx, "search", under, err)
	}
	found, some, err := s.index.Find(ctx, in.Query, under, min(limit, maxToolSearch))
	if err != nil {
		// SQLite's message could quote the query, so none of it is logged.
		s.log.Error("search failed", "route", "/mcp", "tool", "search")
		return nil, nil, errInternal
	}
	if len(found) == 0 {
		return textResult("Nothing found. Search again with other words a note or lecture would use, or fewer of them."), nil, nil
	}
	var b strings.Builder
	if some {
		b.WriteString("No place has all the words. These have some:\n")
	}
	for _, f := range found {
		fmt.Fprintf(&b, "%s\n", f.Path)
		for _, p := range f.Places {
			switch {
			case p.Page > 0:
				fmt.Fprintf(&b, "  p.%d\n", p.Page)
			case p.Line > 0:
				fmt.Fprintf(&b, "  %s\n", strings.TrimSpace(fmt.Sprintf("%d-%d %s", p.Line, p.Last, p.Head)))
			default:
				continue // found by its name
			}
			fmt.Fprintf(&b, "    %s\n", p.Snippet)
		}
	}
	return textResult(b.String()), nil, nil
}

func (s *Server) toolList(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, any, error) {
	p, err := vault.Clean(in.Path)
	if err != nil {
		return nil, nil, s.toolError("list_folder", err)
	}
	e, err := s.vault.Stat(p)
	if err != nil {
		return nil, nil, s.pathError(ctx, "list_folder", p, err)
	}
	if !e.IsFolder() {
		return nil, nil, errors.New("not_folder: that path is a file. Use read_file")
	}
	top := p
	if top == "" {
		top = "." // what path.Dir gives for a file at the root
	}
	folders, files := []string{top}, map[string][]vault.Entry{}
	add := func(c vault.Entry) error {
		switch {
		case c.IsFolder() && in.Recursive && c.Path == vault.TrashDir:
			return vault.SkipFolder
		case c.IsFolder():
			folders = append(folders, c.Path)
		default:
			files[path.Dir(c.Path)] = append(files[path.Dir(c.Path)], c)
		}
		return nil
	}
	if in.Recursive {
		err = s.vault.Walk(p, add)
	} else {
		var entries []vault.Entry
		entries, err = s.vault.List(p)
		for _, c := range entries {
			_ = add(c)
		}
	}
	if err != nil {
		return nil, nil, s.toolError("list_folder", err)
	}

	var b strings.Builder
	more := 0
	line := func(format string, args ...any) {
		if b.Len() >= maxPageBytes {
			more++
			return
		}
		fmt.Fprintf(&b, format+"\n", args...)
	}
	for _, d := range folders {
		if d != "." {
			line("%s/", d)
		}
		isImage := func(c vault.Entry) bool { return vault.KindOf(c.Path) == vault.KindImage }
		here, images := files[d], 0
		if in.Recursive {
			rest := slices.DeleteFunc(slices.Clone(here), isImage)
			if n := len(here) - len(rest); n > maxListImages {
				here, images = rest, n
			}
		}
		for _, c := range here {
			line("  %s  %s  %s", path.Base(c.Path), humanSize(c.Size), c.Modified.Format("2006-01-02"))
		}
		if images > 0 {
			line("  (%d images)", images)
		}
	}
	if len(folders) == 1 && len(files) == 0 {
		b.WriteString("(empty folder)\n")
	}
	if more > 0 {
		fmt.Fprintf(&b, "(%d more not shown. List a subfolder, or search.)\n", more)
	}
	return textResult(b.String()), nil, nil
}

func (s *Server) toolLinks(ctx context.Context, _ *mcp.CallToolRequest, in pathIn) (*mcp.CallToolResult, any, error) {
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return nil, nil, s.toolError("get_links", vault.ErrBadPath)
	}
	if _, err := s.vault.Stat(p); err != nil {
		return nil, nil, s.pathError(ctx, "get_links", p, err)
	}
	out, back, err := s.index.Links(ctx, p)
	if err != nil {
		return nil, nil, s.toolError("get_links", err)
	}
	return textResult(linkText(out, back)), nil, nil
}

// linkText lists each linked file once, with the headings or pages linked.
func linkText(out []index.Link, back []index.Backlink) string {
	var order []string
	places := map[string][]string{}
	for _, l := range out {
		file := l.Resolved
		if file == "" {
			file = l.Target + " (no such file)"
		}
		if _, ok := places[file]; !ok {
			order = append(order, file)
			places[file] = nil
		}
		if l.Fragment != "" && !slices.Contains(places[file], l.Fragment) {
			places[file] = append(places[file], l.Fragment)
		}
	}
	var b strings.Builder
	b.WriteString("Links to:\n")
	for _, file := range order {
		fmt.Fprintf(&b, "  %s", file)
		for i, at := range places[file] {
			sep := ", "
			if i == 0 {
				sep = "  "
			}
			b.WriteString(sep + "#" + at)
		}
		b.WriteByte('\n')
	}
	if len(order) == 0 {
		b.WriteString("  nothing\n")
	}
	b.WriteString("Linked from:\n")
	for _, l := range back {
		fmt.Fprintf(&b, "  %s\n", l.Path)
	}
	if len(back) == 0 {
		b.WriteString("  nothing\n")
	}
	return b.String()
}

// pathError is toolNoteError for an item at p. One that is not there gets the
// paths of items named like it. Errors never repeat what was sent.
func (s *Server) pathError(ctx context.Context, tool, p string, err error) error {
	if !errors.Is(err, vault.ErrNotFound) {
		return s.toolNoteError(tool, err)
	}
	near, nerr := s.index.Near(ctx, p, 3)
	if nerr != nil {
		return s.toolError(tool, nerr)
	}
	if len(near) == 0 {
		return errors.New("not_found: nothing at that path. Find it with search or list_folder")
	}
	return errors.New("not_found: nothing at that path. There is: " + strings.Join(near, ", "))
}
