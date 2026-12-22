package vault

import (
	_ "embed"
	"encoding/json"
	"path"
	"strings"
)

// Kind is what a file is, decided by its extension alone. Content is never
// sniffed, so a file cannot pass itself off as another kind.
type Kind string

const (
	KindMarkdown Kind = "markdown"
	KindText     Kind = "text" // plain text, code and data formats
	KindHTML     Kind = "html"
	KindSVG      Kind = "svg"
	KindPDF      Kind = "pdf"
	KindImage    Kind = "image"
	KindAudio    Kind = "audio"
	KindVideo    Kind = "video"
	KindOther    Kind = "other"
)

type kindInfo struct {
	kind        Kind
	contentType string
}

// kindsJSON is the allowlist of known extensions, by kind and content type.
// Anything else is KindOther. The web app reads the same file
// (web/src/lib/paths.ts).
//
//go:embed kinds.json
var kindsJSON []byte

var kinds = func() map[string]kindInfo {
	var byKind map[Kind]map[string][]string
	if err := json.Unmarshal(kindsJSON, &byKind); err != nil {
		panic(err)
	}
	out := map[string]kindInfo{}
	for kind, types := range byKind {
		for contentType, exts := range types {
			for _, e := range exts {
				out["."+e] = kindInfo{kind, contentType}
			}
		}
	}
	return out
}()

// KindOf returns the kind of the file at p.
func KindOf(p string) Kind {
	if k, ok := kinds[strings.ToLower(path.Ext(p))]; ok {
		return k.kind
	}
	return KindOther
}

// ContentType returns the Content-Type to serve p with, from the allowlist.
func ContentType(p string) string {
	if k, ok := kinds[strings.ToLower(path.Ext(p))]; ok {
		return k.contentType
	}
	return "application/octet-stream"
}

// IsText reports whether files of kind k are text that can be edited,
// diffed and searched.
func (k Kind) IsText() bool {
	switch k {
	case KindMarkdown, KindText, KindHTML, KindSVG:
		return true
	}
	return false
}
