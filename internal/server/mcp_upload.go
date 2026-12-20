package server

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"myacademia/internal/auth"
	"myacademia/internal/vault"
)

type uploadKeyIn struct {
	Folder string `json:"folder" jsonschema:"vault folder the files go in or below, such as Fall 2026/CS451. Empty for the vault root"`
}

// toolUploadKey makes a single-use upload key, so an agent with a shell can
// upload over HTTP without holding an API key of its own.
func (s *Server) toolUploadKey(ctx context.Context, req *mcp.CallToolRequest, in uploadKeyIn) (*mcp.CallToolResult, any, error) {
	p, ok := principalFromRequest(req)
	if !ok || p.ReadOnly {
		return nil, nil, errReadOnly
	}
	folder, err := vault.Clean(strings.Trim(in.Folder, "/"))
	if err != nil {
		return nil, nil, errors.New("bad_path: folder is not a valid vault path")
	}
	token, expires, err := s.keys.CreateUpload(ctx, p.KeyID, folder)
	if errors.Is(err, auth.ErrTooManyUploads) {
		return nil, nil, errors.New("too_many: 20 upload keys are unused. Use them, or wait for them to expire")
	}
	if errors.Is(err, auth.ErrNotFound) {
		return nil, nil, errors.New("forbidden: this API key was revoked")
	}
	if err != nil {
		s.log.Error("create upload key", "route", "/mcp", "err", err.Error())
		return nil, nil, errInternal
	}
	origin, _ := req.Extra.TokenInfo.Extra[originKey].(string)
	target := origin + "/api/upload/" + escapePath(folder)
	return jsonResult(map[string]any{
		"key":       token,
		"url":       target,
		"expiresAt": expires.UTC().Format(time.RFC3339),
		"example":   `curl -sS --fail-with-body -H "Authorization: Bearer $KEY" -F "file=@./05 - Graphs.pdf;filename=Slides/05 - Graphs.pdf" "$URL"`,
	}), nil, nil
}

// escapePath escapes each segment of a vault path for a URL.
func escapePath(p string) string {
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
