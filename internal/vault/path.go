package vault

import (
	"errors"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	// TrashDir holds deleted items. Deleting inside it is permanent.
	TrashDir = ".trash"

	// jjDir is jj's repository, never listed, read, written, moved or zipped.
	jjDir = ".jj"

	// tmpPrefix starts the temporary files writes stage in the vault root.
	// jj is told not to track them.
	tmpPrefix = ".academia-tmp-"

	maxPathBytes    = 4096
	maxSegmentBytes = 255
)

// ErrBadPath means a path from a request is not an acceptable vault path.
var ErrBadPath = errors.New("invalid path")

// Clean returns p unchanged if it is an acceptable vault path: relative,
// slash-separated, valid UTF-8, with no control characters, backslashes,
// empty, "." or ".." segments, .jj or temporary-file names. "" is the root.
//
// File operations also go through an os.Root, so even a path that slipped
// past Clean could not leave the vault.
func Clean(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if len(p) > maxPathBytes || !utf8.ValidString(p) || strings.HasPrefix(p, "/") {
		return "", ErrBadPath
	}
	for seg := range strings.SplitSeq(p, "/") {
		if !validName(seg) {
			return "", ErrBadPath
		}
	}
	return p, nil
}

// validName reports whether name is acceptable as one path segment. Entries
// on disk that fail it are left out of listings, zips and the index.
func validName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > maxSegmentBytes || !utf8.ValidString(name) {
		return false
	}
	if strings.EqualFold(name, jjDir) || strings.HasPrefix(name, tmpPrefix) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return false
		}
	}
	return true
}

// Hidden reports whether any segment of p starts with a dot. Hidden paths,
// the trash among them, are never indexed.
func Hidden(p string) bool {
	for seg := range strings.SplitSeq(p, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

// InTrash reports whether p is the trash folder or inside it.
func InTrash(p string) bool {
	return p == TrashDir || strings.HasPrefix(p, TrashDir+"/")
}

// Within reports whether p is base or inside it. Every path is within "".
func Within(p, base string) bool {
	return base == "" || p == base || strings.HasPrefix(p, base+"/")
}

// Parent returns the folder holding p ("" for the root).
func Parent(p string) string {
	d := path.Dir(p)
	if d == "." {
		return ""
	}
	return d
}

// rootName is p for os.Root, which names the root ".".
func rootName(p string) string {
	if p == "" {
		return "."
	}
	return p
}
