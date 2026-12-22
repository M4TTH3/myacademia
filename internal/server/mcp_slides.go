package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/pdf"
	"myacademia/internal/sessions"
	"myacademia/internal/vault"
)

// The slides tool renders one page of a vault PDF as an image, so Claude
// sees a slide as a screenshot would show it. It reads the file as it is
// now. Old versions of a deck are rarely wanted and stay on the HTTP door.

type slideIn struct {
	Path string `json:"path" jsonschema:"vault path of the PDF, such as Fall 2026/CS451/Slides/05 - Graphs.pdf"`
	Page int    `json:"page" jsonschema:"the PDF page to read, counting from 1 as a PDF viewer does"`
}

type slideMeta struct {
	Path  string `json:"path"`
	Page  int    `json:"page"`
	Pages int    `json:"pages"`
}

func (s *Server) addSlideTool(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "read_slide",
		Title:       "Read slide",
		Description: "Slides and PDF pages: see one page of a vault PDF as an image, as a screenshot would show it. Gives the page count. Pages count from 1.",
		Annotations: readHints,
	}, s.toolSlide)
}

func (s *Server) toolSlide(ctx context.Context, req *mcp.CallToolRequest, in slideIn) (*mcp.CallToolResult, any, error) {
	p, err := vault.Clean(in.Path)
	if err != nil || p == "" {
		return nil, nil, s.toolError("read_slide", vault.ErrBadPath)
	}
	if vault.KindOf(p) != vault.KindPDF {
		return nil, nil, errors.New("not_pdf: read_slide reads PDFs only. Use read_file for other files")
	}
	f, _, err := s.vault.Open(p)
	if err != nil {
		return nil, nil, s.pathError(ctx, "read_slide", p, err)
	}
	defer f.Close()
	pg, err := s.pdf.Page(ctx, f, in.Page)
	if err != nil {
		return nil, nil, s.pdfError("read_slide", err)
	}

	if actor, err := writer(req); err == nil {
		s.touched(ctx, actor, p, sessions.Read)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		jsonContent(slideMeta{Path: p, Page: in.Page, Pages: pg.Pages}),
		&mcp.ImageContent{Data: pg.Image, MIMEType: pg.MIME},
	}}, nil, nil
}

// pdfError is toolError with what poppler can say.
func (s *Server) pdfError(tool string, err error) error {
	var bp *pdf.BadPageError
	switch {
	case errors.As(err, &bp):
		return fmt.Errorf("bad_page: the PDF has %d pages, numbered from 1", bp.Pages)
	case errors.Is(err, pdf.ErrNotPDF):
		return errors.New("bad_pdf: the file could not be read as a PDF. It may be damaged or need a password")
	case errors.Is(err, pdf.ErrTooLarge):
		return errors.New("too_large: the page is too detailed to send as an image. Download the PDF over HTTP (skill vault-over-http)")
	case errors.Is(err, pdf.ErrTimeout):
		return errors.New("timeout: the PDF took too long to read. Try again later, or download it over HTTP (skill vault-over-http)")
	case errors.Is(err, pdf.ErrMissing):
		return errors.New("unavailable: this server cannot read PDFs because poppler-utils is not installed. Download the PDF over HTTP (skill vault-over-http)")
	}
	return s.toolError(tool, err)
}
