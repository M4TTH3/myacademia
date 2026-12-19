package vault

import (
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

// kinds is the allowlist of known extensions. Anything else is KindOther.
var kinds = map[string]kindInfo{
	".md":       {KindMarkdown, "text/markdown; charset=utf-8"},
	".markdown": {KindMarkdown, "text/markdown; charset=utf-8"},
	".html":     {KindHTML, "text/html; charset=utf-8"},
	".htm":      {KindHTML, "text/html; charset=utf-8"},
	".svg":      {KindSVG, "image/svg+xml"},
	".pdf":      {KindPDF, "application/pdf"},
	".png":      {KindImage, "image/png"},
	".jpg":      {KindImage, "image/jpeg"},
	".jpeg":     {KindImage, "image/jpeg"},
	".gif":      {KindImage, "image/gif"},
	".webp":     {KindImage, "image/webp"},
	".avif":     {KindImage, "image/avif"},
	".mp3":      {KindAudio, "audio/mpeg"},
	".m4a":      {KindAudio, "audio/mp4"},
	".wav":      {KindAudio, "audio/wav"},
	".ogg":      {KindAudio, "audio/ogg"},
	".mp4":      {KindVideo, "video/mp4"},
	".webm":     {KindVideo, "video/webm"},
	".csv":      {KindText, "text/csv; charset=utf-8"},
	".json":     {KindText, "application/json"},
}

// textExts are served as text/plain and indexed for search.
var textExts = []string{
	".txt", ".tsv", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".log",
	".tex", ".bib", ".sty", ".cls", ".xml", ".css",
	".py", ".go", ".js", ".ts", ".java", ".c", ".h", ".cc", ".cpp", ".hpp",
	".rs", ".sh", ".sql", ".r", ".m", ".jl", ".hs", ".ml", ".scala", ".kt", ".swift",
	".canvas",
}

func init() {
	for _, e := range textExts {
		kinds[e] = kindInfo{KindText, "text/plain; charset=utf-8"}
	}
}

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
