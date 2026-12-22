// Package vault is the user's files under <data>/vault.
//
// Every path is resolved through an os.Root on the vault, so nothing outside
// it can be reached, symlinks included. Symlinks inside are never followed.
//
// Every change goes through this package under one lock. It checks edit
// leases and the caller's base hash, then tells the observers.
package vault

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// Entry describes a file or folder in the vault.
type Entry struct {
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	Type     string    `json:"type"` // "file" or "folder"
	Size     int64     `json:"size"` // 0 for folders
	Modified time.Time `json:"modified"`
}

const (
	TypeFile   = "file"
	TypeFolder = "folder"
)

// IsFolder reports whether e is a folder.
func (e Entry) IsFolder() bool { return e.Type == TypeFolder }

var (
	ErrNotFound  = errors.New("not found")
	ErrIsFolder  = errors.New("is a folder")
	ErrNotFolder = errors.New("not a folder")
	ErrTooLarge  = errors.New("file too large")
	ErrForbidden = errors.New("not allowed")
	// ErrProtected refuses to delete, move or empty a protected file.
	ErrProtected = errors.New("protected file")
)

// Leases refuses changes to files another actor holds an edit lease on.
type Leases interface {
	// Check fails if any of paths, or anything under them, is leased by
	// another actor.
	Check(ctx context.Context, actor string, paths ...string) error
}

// Observer is told about every change, in order, while the vault lock is
// held. It must not call back into the vault's mutating methods.
type Observer func(ctx context.Context, c Change)

// Options configures a Vault.
type Options struct {
	Dir         string
	MaxFileSize int64  // largest file a write or upload may create
	Leases      Leases // may be nil in tests

	// Protected files cannot be deleted, moved or written empty, nor can a
	// folder holding one. Writing them otherwise works as for any file.
	Protected []string
}

// Vault is an opened vault directory.
type Vault struct {
	root      *os.Root
	maxFile   int64
	leases    Leases
	protected []string

	mu        sync.Mutex // serializes every change
	observers []Observer

	hashes sync.Map // path -> cachedHash
}

type cachedHash struct {
	size  int64
	mtime time.Time
	hash  string
}

// Open opens the vault directory, which must exist, and removes temporary
// files left behind by an interrupted write.
func Open(o Options) (*Vault, error) {
	if o.MaxFileSize <= 0 {
		return nil, errors.New("vault: MaxFileSize must be positive")
	}
	root, err := os.OpenRoot(o.Dir)
	if err != nil {
		return nil, fmt.Errorf("open vault: %w", err)
	}
	v := &Vault{root: root, maxFile: o.MaxFileSize, leases: o.Leases, protected: o.Protected}
	if err := v.removeStaleTemps(); err != nil {
		root.Close()
		return nil, err
	}
	return v, nil
}

// Close releases the vault directory.
func (v *Vault) Close() error { return v.root.Close() }

// MaxFileSize is the largest file a write or upload may create.
func (v *Vault) MaxFileSize() int64 { return v.maxFile }

// Observe registers an observer. Call it before the vault is used.
func (v *Vault) Observe(o Observer) { v.observers = append(v.observers, o) }

// Exclusive runs fn under the lock every change takes.
func (v *Vault) Exclusive(fn func() error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return fn()
}

func (v *Vault) notify(ctx context.Context, c Change) {
	// The change is made, so observers must record it even if the request is gone.
	ctx = context.WithoutCancel(ctx)
	for _, o := range v.observers {
		o(ctx, c)
	}
}

// Stat describes the file or folder at p. Symlinks and special files are
// reported as not found.
func (v *Vault) Stat(p string) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	return v.lstatEntry(p)
}

// lstatEntry is Stat for a clean path.
func (v *Vault) lstatEntry(p string) (Entry, error) {
	if v.throughLink(p) {
		return Entry{}, ErrNotFound
	}
	fi, err := v.root.Lstat(rootName(p))
	if err != nil {
		// Missing, a file on the way, or escaping through a symlink: all look the same.
		return Entry{}, ErrNotFound
	}
	e, ok := entryOf(p, fi)
	if !ok {
		return Entry{}, ErrNotFound
	}
	return e, nil
}

// throughLink reports whether a folder on the way to p is a symlink.
// os.Root follows links that stay inside the vault, and one could reach .jj.
func (v *Vault) throughLink(p string) bool {
	for i := range len(p) {
		if p[i] != '/' {
			continue
		}
		fi, err := v.root.Lstat(p[:i])
		if err != nil {
			return false
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// entryOf reports false for anything but a regular file or a folder.
func entryOf(p string, fi fs.FileInfo) (Entry, bool) {
	e := Entry{Path: p, Name: path.Base(p), Modified: fi.ModTime().UTC()}
	if p == "" {
		e.Name = ""
	}
	switch {
	case fi.Mode().IsRegular():
		e.Type, e.Size = TypeFile, fi.Size()
	case fi.IsDir():
		e.Type = TypeFolder
	default:
		return Entry{}, false
	}
	return e, true
}

// List returns the entries of the folder at p, folders first, then by name.
// .jj, temporary files, symlinks and names the vault would refuse are left out.
func (v *Vault) List(p string) ([]Entry, error) {
	e, err := v.Stat(p)
	if err != nil {
		return nil, err
	}
	if !e.IsFolder() {
		return nil, ErrNotFolder
	}
	f, err := v.root.Open(rootName(e.Path))
	if err != nil {
		return nil, ErrNotFound
	}
	defer f.Close()
	des, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, de := range des {
		if !validName(de.Name()) {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue // removed meanwhile
		}
		if ce, ok := entryOf(join(e.Path, de.Name()), fi); ok {
			out = append(out, ce)
		}
	}
	sortEntries(out)
	return out, nil
}

func sortEntries(es []Entry) {
	slices.SortFunc(es, func(a, b Entry) int {
		if a.IsFolder() != b.IsFolder() {
			if a.IsFolder() {
				return -1
			}
			return 1
		}
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
}

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// SkipFolder, returned by a Walk callback for a folder, skips its contents.
var SkipFolder = fs.SkipDir

// Walk calls fn for every file and folder under p, excluding p, parents
// first. It leaves out what List does and never follows symlinks. If fn
// returns SkipFolder for a folder, its contents are skipped. What cannot be
// read is left out too.
func (v *Vault) Walk(p string, fn func(Entry) error) error { return v.walk(p, false, fn) }

// WalkAll is Walk, but fails on what cannot be read.
func (v *Vault) WalkAll(p string, fn func(Entry) error) error { return v.walk(p, true, fn) }

func (v *Vault) walk(p string, all bool, fn func(Entry) error) error {
	e, err := v.Stat(p)
	if err != nil {
		return err
	}
	if !e.IsFolder() {
		return ErrNotFolder
	}
	start := rootName(e.Path)
	return fs.WalkDir(v.root.FS(), start, func(name string, de fs.DirEntry, err error) error {
		if name == start {
			return err
		}
		if err != nil {
			if all && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil // vanished or unreadable: leave it out
		}
		if !validName(de.Name()) {
			if de.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		fi, err := de.Info()
		if err != nil {
			if all && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
		ce, ok := entryOf(name, fi)
		if !ok {
			return nil
		}
		return fn(ce)
	})
}

// File is an open vault file with its content hash.
type File struct {
	*os.File
	Entry
	Hash string
}

// Open opens the file at p for reading, without hashing it.
func (v *Vault) Open(p string) (*os.File, Entry, error) {
	e, err := v.Stat(p)
	if err != nil {
		return nil, Entry{}, err
	}
	if e.IsFolder() {
		return nil, Entry{}, ErrIsFolder
	}
	f, err := v.root.Open(e.Path)
	if err != nil {
		return nil, Entry{}, ErrNotFound
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, Entry{}, ErrNotFound
	}
	e, _ = entryOf(e.Path, fi)
	return f, e, nil
}

// Read opens the file at p for reading and returns it with its hash.
func (v *Vault) Read(p string) (*File, error) {
	f, e, err := v.Open(p)
	if err != nil {
		return nil, err
	}
	h, err := v.cachedHash(f, e)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &File{File: f, Entry: e, Hash: h}, nil
}

// cachedHash returns the hash of f, opened as e, from the cache while its
// size and mtime are unchanged. Only reads use the cache, never the checks
// before a change.
func (v *Vault) cachedHash(f *os.File, e Entry) (string, error) {
	if c, ok := v.hashes.Load(e.Path); ok {
		c := c.(cachedHash)
		if c.size == e.Size && c.mtime.Equal(e.Modified) {
			return c.hash, nil
		}
	}
	h, err := hashReader(f)
	if err != nil {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	v.hashes.Store(e.Path, cachedHash{e.Size, e.Modified, h})
	return h, nil
}

// freshHash hashes the file at p from disk and refreshes the cache.
func (v *Vault) freshHash(p string) (string, error) {
	f, err := v.root.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	h, err := hashReader(f)
	if err != nil {
		return "", err
	}
	v.hashes.Store(p, cachedHash{fi.Size(), fi.ModTime(), h})
	return h, nil
}

// forgetHashes drops cached hashes at and under paths. A rename keeps the
// mtime, so a stale entry at the destination could otherwise still match.
func (v *Vault) forgetHashes(paths ...string) {
	v.hashes.Range(func(k, _ any) bool {
		for _, p := range paths {
			if Within(k.(string), p) {
				v.hashes.Delete(k)
				break
			}
		}
		return true
	})
}

func hashReader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashBytes returns the content hash of b, as the vault computes it.
func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// shortHash is enough of a hash to tell the versions of a file apart.
const shortHash = 16

// ShortHash is the start of a hash, for Claude, who copies it by hand.
func ShortHash(h string) string { return h[:min(len(h), shortHash)] }

// SameHash reports whether base, a hash or its start as ShortHash gives it,
// names the content whose hash is h.
func SameHash(base, h string) bool {
	return len(base) >= shortHash && strings.HasPrefix(h, base)
}

// removeStaleTemps deletes temporary files left by interrupted writes. It
// runs before any write can be in flight.
func (v *Vault) removeStaleTemps() error {
	return fs.WalkDir(v.root.FS(), ".", func(name string, de fs.DirEntry, err error) error {
		if err != nil {
			if name == "." {
				return err
			}
			return nil
		}
		if de.IsDir() && name != "." && strings.EqualFold(de.Name(), jjDir) {
			return fs.SkipDir
		}
		if !de.IsDir() && strings.HasPrefix(de.Name(), tmpPrefix) {
			v.root.Remove(name)
		}
		return nil
	})
}
