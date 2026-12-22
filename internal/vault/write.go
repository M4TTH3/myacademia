package vault

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
)

// Op names a kind of change.
type Op string

const (
	OpCreate  Op = "create"
	OpWrite   Op = "write"
	OpRestore Op = "restore"
	OpMkdir   Op = "mkdir"
	OpMove    Op = "move"
	OpDelete  Op = "delete"
)

// Change is one change to the vault, as told to observers.
type Change struct {
	Actor  string // who made it: "web" or "key:<name>"
	Op     Op
	Path   string // what changed (for a move or delete, its old path)
	To     string // where a move or delete put it ("" for a permanent delete)
	Folder bool   // the item is a folder
	Hash   string // for create, write and restore: the new content hash
	Note   string // for restore: the version restored
}

// ConflictError refuses a change whose base hash does not match the file.
type ConflictError struct {
	Current string // the file's hash now, "" if it does not exist
	// Reason is "exists" (creating over a file), "changed" (stale base),
	// "missing" (base sent, file gone) or "base_required" (no base sent).
	Reason string
}

func (e *ConflictError) Error() string { return "conflict: " + e.Reason }

// ExistsError refuses to create or move something onto a taken path.
type ExistsError struct{ Path string }

func (e *ExistsError) Error() string { return "already exists" }

// Staged is content in a temporary file next to its target, waiting for
// Commit. Discard it if it is not committed.
type Staged struct {
	v    *Vault
	Path string // the target
	tmp  string
	Hash string
	Size int64
}

// Discard removes the temporary file. It is a no-op after Commit.
func (s *Staged) Discard() {
	if s != nil && s.tmp != "" {
		s.v.root.Remove(s.tmp)
		s.tmp = ""
	}
}

// Stage has fill write up to MaxFileSize bytes to a synced temporary file in
// the vault root. Nothing changes in the vault until Commit, not even folders.
func (v *Vault) Stage(p string, fill func(io.Writer) error) (*Staged, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	if p == "" || p == TrashDir {
		return nil, ErrBadPath
	}
	var rnd [12]byte
	rand.Read(rnd[:])
	tmp := tmpPrefix + hex.EncodeToString(rnd[:])
	f, err := v.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	s := &Staged{v: v, Path: p, tmp: tmp}
	h := sha256.New()
	lw := &limitWriter{w: io.MultiWriter(f, h), left: v.maxFile}
	err = fill(lw)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		s.Discard()
		if lw.over {
			return nil, ErrTooLarge
		}
		return nil, err
	}
	s.Hash, s.Size = hex.EncodeToString(h.Sum(nil)), v.maxFile-lw.left
	return s, nil
}

// mkdirAll creates the folder dir and its parents if missing.
func (v *Vault) mkdirAll(dir string) error {
	if dir == "" {
		return nil
	}
	if v.throughLink(dir + "/") {
		return ErrNotFolder
	}
	if err := v.root.MkdirAll(dir, 0o755); err != nil {
		return folderError(err)
	}
	return nil
}

// folderError maps a failure to use a folder on the way to a file.
func folderError(err error) error {
	if errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "not a directory") {
		return ErrNotFolder
	}
	return err
}

type limitWriter struct {
	w    io.Writer
	left int64
	over bool
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.left {
		l.over = true
		return 0, ErrTooLarge
	}
	n, err := l.w.Write(p)
	l.left -= int64(n)
	return n, err
}

// Put is one staged file to commit.
type Put struct {
	Staged   *Staged
	BaseHash string // the hash the content was based on, "" to create
	Op       Op     // OpWrite (default) or OpRestore. Create is detected.
	Note     string // passed on in the Change
}

// Written is the outcome of one committed Put.
type Written struct {
	Entry
	Hash    string `json:"hash"`
	Created bool   `json:"created"`
}

// BatchError means Commit refused a Put and wrote nothing. Errs has one
// entry per Put, nil for those that would have worked.
type BatchError struct{ Errs []error }

func (e *BatchError) Error() string { return "batch refused" }

// Commit puts staged files in place, all or nothing. Under the vault lock it
// checks every lease and base hash before renaming any of them.
func (v *Vault) Commit(ctx context.Context, actor string, puts []Put) ([]Written, error) {
	defer func() {
		for _, p := range puts {
			p.Staged.Discard()
		}
	}()
	v.mu.Lock()
	defer v.mu.Unlock()

	errs := make([]error, len(puts))
	failed := false
	files := make(map[string]bool, len(puts))
	for _, p := range puts {
		files[p.Staged.Path] = true
	}
	current := make([]string, len(puts)) // hash now, "" if missing
	for i, p := range puts {
		current[i], errs[i] = v.checkPut(ctx, actor, p)
		for dir := Parent(p.Staged.Path); dir != "" && errs[i] == nil; dir = Parent(dir) {
			if files[dir] {
				errs[i] = ErrNotFolder // another file of the batch is in its way
			}
		}
		failed = failed || errs[i] != nil
	}
	if failed {
		return nil, &BatchError{errs}
	}

	out := make([]Written, len(puts))
	for i, p := range puts {
		s := p.Staged
		if current[i] == s.Hash {
			// Same content: leave the file and its mtime alone.
			e, err := v.lstatEntry(s.Path)
			if err != nil {
				return out[:i], err
			}
			out[i] = Written{Entry: e, Hash: s.Hash}
			continue
		}
		if err := v.mkdirAll(Parent(s.Path)); err != nil {
			return out[:i], err
		}
		if err := v.root.Rename(s.tmp, s.Path); err != nil {
			return out[:i], err
		}
		s.tmp = ""
		e, err := v.lstatEntry(s.Path)
		if err != nil {
			return out[:i], err
		}
		v.hashes.Store(s.Path, cachedHash{e.Size, e.Modified, s.Hash})
		op := p.Op
		if op == "" {
			op = OpWrite
		}
		created := current[i] == ""
		if created && op == OpWrite {
			op = OpCreate
		}
		out[i] = Written{Entry: e, Hash: s.Hash, Created: created}
		v.notify(ctx, Change{Actor: actor, Op: op, Path: s.Path, Hash: s.Hash, Note: p.Note})
	}
	return out, nil
}

// checkPut decides whether p may be committed and returns the target's
// current hash, "" if it does not exist.
func (v *Vault) checkPut(ctx context.Context, actor string, p Put) (string, error) {
	if err := v.checkLeases(ctx, actor, p.Staged.Path); err != nil {
		return "", err
	}
	if slices.Contains(v.protected, p.Staged.Path) && v.blank(p.Staged) {
		return "", ErrProtected
	}
	if v.throughLink(p.Staged.Path) {
		return "", ErrNotFolder
	}
	fi, err := v.root.Lstat(p.Staged.Path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", ErrNotFolder
		}
		if p.BaseHash != "" {
			return "", &ConflictError{Reason: "missing"}
		}
		return "", nil
	}
	if fi.IsDir() {
		return "", ErrIsFolder
	}
	if !fi.Mode().IsRegular() {
		return "", &ExistsError{Path: p.Staged.Path}
	}
	h, err := v.freshHash(p.Staged.Path)
	if err != nil {
		return "", err
	}
	switch {
	case p.BaseHash == "" && p.Op == OpRestore:
		return h, &ConflictError{Current: h, Reason: "base_required"}
	case p.BaseHash == "":
		return h, &ConflictError{Current: h, Reason: "exists"}
	case p.BaseHash != h:
		return h, &ConflictError{Current: h, Reason: "changed"}
	}
	return h, nil
}

// Write stages body and commits it to p in one step. See Put for baseHash.
func (v *Vault) Write(ctx context.Context, actor, p string, body io.Reader, baseHash string) (Written, error) {
	return v.WriteFunc(ctx, actor, p, baseHash, OpWrite, "", func(w io.Writer) error {
		_, err := io.Copy(w, body)
		return err
	})
}

// WriteFunc is Write with the content from fill and an explicit op and note.
func (v *Vault) WriteFunc(ctx context.Context, actor, p, baseHash string, op Op, note string, fill func(io.Writer) error) (Written, error) {
	p, err := Clean(p)
	if err != nil {
		return Written{}, err
	}
	// Fail before staging if someone else holds a lease.
	if err := v.checkLeases(ctx, actor, p); err != nil {
		return Written{}, err
	}
	s, err := v.Stage(p, fill)
	if err != nil {
		return Written{}, err
	}
	out, err := v.Commit(ctx, actor, []Put{{Staged: s, BaseHash: baseHash, Op: op, Note: note}})
	var be *BatchError
	if errors.As(err, &be) {
		return Written{}, be.Errs[0]
	}
	if err != nil {
		return Written{}, err
	}
	return out[0], nil
}

// Mkdir creates the folder p and any missing parents. It fails with an
// *ExistsError if p is already there.
func (v *Vault) Mkdir(ctx context.Context, actor, p string) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	if p == "" {
		return Entry{}, &ExistsError{Path: p}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, err := v.root.Lstat(p); err == nil {
		return Entry{}, &ExistsError{Path: p}
	}
	if err := v.mkdirAll(p); err != nil {
		return Entry{}, err
	}
	v.notify(ctx, Change{Actor: actor, Op: OpMkdir, Path: p, Folder: true})
	return v.Stat(p)
}

// Move moves the file or folder at from to the free path to, creating its
// parents. A file needs its base hash, a folder none. The trash folder
// itself cannot move.
func (v *Vault) Move(ctx context.Context, actor, from, to, baseHash string) (Entry, error) {
	from, err := Clean(from)
	if err != nil {
		return Entry{}, err
	}
	to, err = Clean(to)
	if err != nil {
		return Entry{}, err
	}
	if from == "" || to == "" || from == TrashDir || to == TrashDir || Within(to, from) {
		return Entry{}, ErrBadPath
	}
	if v.holdsProtected(from) {
		return Entry{}, ErrProtected
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.checkLeases(ctx, actor, from, to); err != nil {
		return Entry{}, err
	}
	src, err := v.lstatEntry(from)
	if err != nil {
		return Entry{}, err
	}
	if !src.IsFolder() {
		if err := v.checkBase(from, baseHash); err != nil {
			return Entry{}, err
		}
	}
	if _, err := v.root.Lstat(to); err == nil {
		return Entry{}, &ExistsError{Path: to}
	}
	if err := v.mkdirAll(Parent(to)); err != nil {
		return Entry{}, err
	}
	if err := v.root.Rename(from, to); err != nil {
		return Entry{}, folderError(err)
	}
	v.forgetHashes(from, to)
	v.notify(ctx, Change{Actor: actor, Op: OpMove, Path: from, To: to, Folder: src.IsFolder()})
	return v.Stat(to)
}

// Delete moves the file or folder at p to its path under the trash, with a
// " (trash 2)" mark if taken, and returns where it went. Inside the trash it
// deletes for good and returns "". A file needs its base hash.
func (v *Vault) Delete(ctx context.Context, actor, p, baseHash string) (string, error) {
	p, err := Clean(p)
	if err != nil {
		return "", err
	}
	if p == "" {
		return "", ErrForbidden
	}
	if v.holdsProtected(p) {
		return "", ErrProtected
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.checkLeases(ctx, actor, p); err != nil {
		return "", err
	}
	e, err := v.lstatEntry(p)
	if err != nil {
		return "", err
	}
	if !e.IsFolder() {
		if err := v.checkBase(p, baseHash); err != nil {
			return "", err
		}
	}

	if InTrash(p) {
		if err := v.root.RemoveAll(p); err != nil {
			return "", err
		}
		v.forgetHashes(p)
		v.notify(ctx, Change{Actor: actor, Op: OpDelete, Path: p, Folder: e.IsFolder()})
		return "", nil
	}

	dest, err := v.trashPath(p, e.IsFolder())
	if err != nil {
		return "", err
	}
	if err := v.mkdirAll(Parent(dest)); err != nil {
		return "", err
	}
	if err := v.root.Rename(p, dest); err != nil {
		return "", err
	}
	v.forgetHashes(p, dest)
	v.notify(ctx, Change{Actor: actor, Op: OpDelete, Path: p, To: dest, Folder: e.IsFolder()})
	return dest, nil
}

// trashPath is where p goes in the trash. A file in the way of one of its
// folders gets that folder marked instead.
func (v *Vault) trashPath(p string, folder bool) (string, error) {
	segs := strings.Split(p, "/")
	dir := TrashDir
	for i, s := range segs[:len(segs)-1] {
		dir += "/" + s
		if fi, err := v.root.Lstat(dir); err == nil && !fi.IsDir() {
			free, err := v.freeName(dir, true)
			return free + "/" + strings.Join(segs[i+1:], "/"), err
		}
	}
	return v.freeName(dir+"/"+segs[len(segs)-1], folder)
}

// freeName returns want, or want with " (trash 2)", " (trash 3)" and so on
// before the extension, whichever is free first. The app restores an item to
// its path less the marks, so a name of its own, such as "Reading (2)", stays.
func (v *Vault) freeName(want string, folder bool) (string, error) {
	if _, err := v.root.Lstat(want); err != nil {
		return want, nil
	}
	base, ext := want, ""
	if !folder {
		ext = path.Ext(path.Base(want))
		base = strings.TrimSuffix(want, ext)
	}
	for i := 2; i < 10000; i++ {
		c := fmt.Sprintf("%s (trash %d)%s", base, i, ext)
		if _, err := v.root.Lstat(c); err != nil {
			return c, nil
		}
	}
	return "", errors.New("no free name in the trash")
}

// checkBase compares the hash a change was based on with the file now.
func (v *Vault) checkBase(p, baseHash string) error {
	h, err := v.freshHash(p)
	if err != nil {
		return err
	}
	if baseHash == "" {
		return &ConflictError{Current: h, Reason: "base_required"}
	}
	if baseHash != h {
		return &ConflictError{Current: h, Reason: "changed"}
	}
	return nil
}

// holdsProtected reports whether p is a protected file or a folder holding one.
func (v *Vault) holdsProtected(p string) bool {
	return slices.ContainsFunc(v.protected, func(q string) bool { return Within(q, p) })
}

// blank reports whether staged content is empty or only white space.
func (v *Vault) blank(s *Staged) bool {
	f, err := v.root.Open(s.tmp)
	if err != nil {
		return false
	}
	defer f.Close()
	ok, err := Blank(f)
	return err == nil && ok
}

// Blank reports whether r holds only white space. It stops at the first
// other character, so a long file costs little.
func Blank(r io.Reader) (bool, error) {
	br := bufio.NewReader(r)
	for {
		c, _, err := br.ReadRune()
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if !unicode.IsSpace(c) {
			return false, nil
		}
	}
}

func (v *Vault) checkLeases(ctx context.Context, actor string, paths ...string) error {
	if v.leases == nil {
		return nil
	}
	return v.leases.Check(ctx, actor, paths...)
}
