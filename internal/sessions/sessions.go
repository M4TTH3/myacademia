// Package sessions keeps learning sessions. Each is a folder under Sessions/
// in the vault holding:
//
//   - session.yaml, kept by the server: the title, course, parent, status,
//     times, and the files the session touched with their aliases
//   - Notes.md, every question in full, which the agent writes with the
//     ordinary file tools. Sessions from before it have none
//   - Recap.md, a line or two on each point, written the same way
//   - artifacts/, for demos, pictures and drafts, written the same way
//
// The files are the truth. Parsed files are cached by their hash. Which
// session is open for which caller (an API key or the web app) is server
// state in SQLite.
package sessions

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"myacademia/internal/syntax"
	"myacademia/internal/vault"
)

const (
	// Dir is the vault folder that holds the sessions, one folder each.
	Dir = "Sessions"
	// MetaFile is the file the server keeps in each session's folder.
	MetaFile = "session.yaml"
	// RecapFile is the session's recap note.
	RecapFile = "Recap.md"
	// NotesFile is the session's notes, with its questions in full.
	NotesFile = "Notes.md"

	// IdleTimeout ends a caller's open session after this long unused.
	IdleTimeout = 12 * time.Hour

	StatusOpen   = "open"
	StatusClosed = "closed"

	maxMetaBytes  = 1 << 20
	maxRecapBytes = 4 << 20
	maxTitle      = 120
	maxCourse     = 32
	maxAlias      = 200
	maxFolderName = 80
	// A session records at most this many files, which keeps session.yaml
	// small and cheap to rewrite on each touch.
	maxFiles = 1000
)

// Touch says what was done to a file in a session. A file keeps the
// strongest touch it got: created, then edited, then moved, then read.
type Touch string

const (
	Read    Touch = "read"
	Moved   Touch = "moved"
	Edited  Touch = "edited"
	Created Touch = "created"
)

func (t Touch) rank() int {
	return slices.Index([]Touch{Read, Moved, Edited, Created}, t)
}

// File is a file the session touched.
type File struct {
	Path  string    `yaml:"path" json:"path"`
	Alias string    `yaml:"alias,omitempty" json:"alias"` // a pseudo path, such as Decks/Graphs deck. Never used on disk
	Touch Touch     `yaml:"touch" json:"touch"`
	At    time.Time `yaml:"at" json:"at"` // first touched
}

// Meta is a session.yaml.
type Meta struct {
	Title   string    `yaml:"title"`
	Course  string    `yaml:"course,omitempty"`
	Parent  string    `yaml:"parent,omitempty"` // the parent session's folder name
	Status  string    `yaml:"status"`
	Started time.Time `yaml:"started"`
	Updated time.Time `yaml:"updated"`
	Files   []File    `yaml:"files,omitempty"`
}

// Session is a session as the API shows it.
type Session struct {
	ID         string    `json:"id"` // the folder name under Sessions/
	Title      string    `json:"title"`
	Course     string    `json:"course"`
	Parent     string    `json:"parent"` // "" for none, or when it is missing
	Status     string    `json:"status"`
	Started    time.Time `json:"started"`
	LastActive time.Time `json:"lastActive"` // the last change to session.yaml, the notes or the recap
	Points     int       `json:"points"`     // entries (### headings) in the recap
	FileCount  int       `json:"fileCount"`
	Folder     string    `json:"folder"`
	Recap      string    `json:"recap"`
	Notes      string    `json:"notes"`             // "" when there are none
	Problem    string    `json:"problem,omitempty"` // why session.yaml could not be read

	files     []File
	hash      string
	rawParent string // as written, before a missing parent is cleared
}

// Detail is a session with its files.
type Detail struct {
	Session
	Hash  string     `json:"hash"` // of session.yaml
	Files []FileInfo `json:"files"`
}

// FileInfo is a touched file and whether it is still there.
type FileInfo struct {
	File
	Exists bool `json:"exists"`
}

var (
	ErrNotFound = errors.New("no such session")
	ErrNone     = errors.New("no session is open for this caller")
	ErrExists   = errors.New("a session with that title exists")
	ErrBroken   = errors.New("session.yaml could not be read")
)

// InputError refuses a bad title, course or alias. Msg is a fixed string.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// Store reads sessions from the vault and keeps which one is open for whom.
type Store struct {
	db  *sql.DB
	v   *vault.Vault
	log *slog.Logger
	now func() time.Time

	mu    sync.Mutex // serializes changes to session files and bindings
	cmu   sync.Mutex
	cache map[string]cached // by folder name
}

type cached struct {
	hash      string
	meta      Meta
	problem   string
	recapHash string
	points    int
}

// NewStore returns the store over the vault, keeping bindings in db.
func NewStore(db *sql.DB, v *vault.Vault, log *slog.Logger) *Store {
	return &Store{db: db, v: v, log: log, now: time.Now, cache: map[string]cached{}}
}

func folderOf(id string) string { return Dir + "/" + id }

// IsMeta reports whether p is a session's session.yaml.
func IsMeta(p string) bool {
	rest, ok := strings.CutPrefix(p, Dir+"/")
	id, name, _ := strings.Cut(rest, "/")
	return ok && id != "" && name == MetaFile
}

// ---- reading ----

// List returns every session, most recently active first.
func (s *Store) List(ctx context.Context) ([]Session, error) {
	entries, err := s.v.List(Dir)
	if errors.Is(err, vault.ErrNotFound) || errors.Is(err, vault.ErrNotFolder) {
		return []Session{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Session{}
	for _, e := range entries {
		if !e.IsFolder() || vault.Hidden(e.Name) {
			continue
		}
		sess, ok, err := s.load(e.Name)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, sess)
		}
	}
	tidyParents(out)
	slices.SortStableFunc(out, func(a, b Session) int {
		if c := b.LastActive.Compare(a.LastActive); c != 0 {
			return c
		}
		return strings.Compare(a.Title, b.Title)
	})
	return out, nil
}

// tidyParents clears a parent that is missing or would make a loop.
func tidyParents(all []Session) {
	byID := map[string]*Session{}
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	for i := range all {
		if _, ok := byID[all[i].Parent]; !ok {
			all[i].Parent = ""
		}
	}
	for i := range all {
		seen := map[string]bool{all[i].ID: true}
		for p := all[i].Parent; p != ""; p = byID[p].Parent {
			if seen[p] {
				all[i].Parent = ""
				break
			}
			seen[p] = true
		}
	}
}

// Get returns one session with its files.
func (s *Store) Get(ctx context.Context, id string) (Detail, error) {
	if !validID(id) {
		return Detail{}, ErrNotFound
	}
	sess, ok, err := s.load(id)
	if err != nil {
		return Detail{}, err
	}
	if !ok {
		return Detail{}, ErrNotFound
	}
	all, err := s.List(ctx)
	if err != nil {
		return Detail{}, err
	}
	for _, o := range all {
		if o.ID == id {
			sess.Parent = o.Parent
		}
	}
	d := Detail{Session: sess, Hash: sess.hash, Files: []FileInfo{}}
	for _, f := range sess.files {
		_, err := s.v.Stat(f.Path)
		d.Files = append(d.Files, FileInfo{File: f, Exists: err == nil})
	}
	return d, nil
}

// Find returns the session whose title or folder name is name, ignoring
// case. Among several, the most recent wins.
func (s *Store) Find(ctx context.Context, name string) (Session, error) {
	all, err := s.List(ctx)
	if err != nil {
		return Session{}, err
	}
	name = strings.Join(strings.Fields(name), " ")
	for _, sess := range all {
		if strings.EqualFold(sess.Title, name) || strings.EqualFold(sess.ID, name) {
			return sess, nil
		}
	}
	return Session{}, ErrNotFound
}

// Touching returns the sessions that touched the file at p.
func (s *Store) Touching(ctx context.Context, p string) ([]Session, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []Session{}
	for _, sess := range all {
		if slices.ContainsFunc(sess.files, func(f File) bool { return f.Path == p }) {
			out = append(out, sess)
		}
	}
	return out, nil
}

// Exists reports whether there is a session with id.
func (s *Store) Exists(id string) bool {
	if !validID(id) {
		return false
	}
	e, err := s.v.Stat(folderOf(id) + "/" + MetaFile)
	return err == nil && !e.IsFolder()
}

// load reads a session folder. ok is false when it has no session.yaml.
func (s *Store) load(id string) (Session, bool, error) {
	folder := folderOf(id)
	f, err := s.v.Read(folder + "/" + MetaFile)
	if errors.Is(err, vault.ErrNotFound) || errors.Is(err, vault.ErrIsFolder) {
		return Session{}, false, nil
	}
	if err != nil {
		return Session{}, false, err
	}
	s.cmu.Lock()
	c, hit := s.cache[id]
	s.cmu.Unlock()
	if !hit || c.hash != f.Hash {
		c = cached{hash: f.Hash}
		b, err := io.ReadAll(io.LimitReader(f, maxMetaBytes+1))
		if err != nil {
			f.Close()
			return Session{}, false, err
		}
		if c.meta, err = parse(b); err != nil {
			c.problem = "session.yaml could not be read: fix it or restore an older version from its history."
		}
	}
	f.Close()

	m := c.meta
	sess := Session{
		ID: id, Title: m.Title, Course: m.Course, Parent: m.Parent, Status: m.Status,
		Started: m.Started, LastActive: m.Updated, FileCount: len(m.Files),
		Folder: folder, Recap: folder + "/" + RecapFile, Problem: c.problem, files: m.Files, hash: c.hash, rawParent: m.Parent,
	}
	if sess.Title == "" {
		sess.Title = id
	}
	if rf, err := s.v.Read(sess.Recap); err == nil {
		if rf.Hash != c.recapHash {
			b, _ := io.ReadAll(io.LimitReader(rf, maxRecapBytes))
			c.recapHash, c.points = rf.Hash, countPoints(string(b))
		}
		rf.Close()
		sess.Points = c.points
		if rf.Modified.After(sess.LastActive) {
			sess.LastActive = rf.Modified
		}
	}
	if e, err := s.v.Stat(folder + "/" + NotesFile); err == nil && !e.IsFolder() {
		sess.Notes = e.Path
		if e.Modified.After(sess.LastActive) {
			sess.LastActive = e.Modified
		}
	}
	s.cmu.Lock()
	s.cache[id] = c
	s.cmu.Unlock()
	return sess, true, nil
}

// parse reads a session.yaml and puts what a person may have typed right.
func parse(b []byte) (Meta, error) {
	var m Meta
	if len(b) > maxMetaBytes {
		return Meta{}, ErrBroken
	}
	if err := yaml.Unmarshal(b, &m); err != nil {
		return Meta{}, ErrBroken
	}
	// The title goes into the MCP instructions, so it gets the same limits
	// as one typed into the app.
	m.Title = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.Join(strings.Fields(m.Title), " "))
	if r := []rune(m.Title); len(r) > maxTitle {
		m.Title = strings.TrimSpace(string(r[:maxTitle]))
	}
	if c, err := cleanCourse(m.Course); err == nil {
		m.Course = c
	} else {
		m.Course = ""
	}
	if m.Parent != "" && !validID(m.Parent) {
		m.Parent = ""
	}
	if m.Status != StatusClosed {
		m.Status = StatusOpen
	}
	files := m.Files[:0]
	seen := map[string]bool{}
	for _, f := range m.Files {
		if p, err := vault.Clean(f.Path); err != nil || p == "" || seen[p] {
			continue
		}
		seen[f.Path] = true
		if f.Touch.rank() < 0 {
			f.Touch = Read
		}
		if a, err := CleanAlias(f.Alias); err == nil {
			f.Alias = a
		} else {
			f.Alias = ""
		}
		files = append(files, f)
	}
	m.Files = files
	return m, nil
}

// format writes a session.yaml.
func format(m Meta) []byte {
	var b bytes.Buffer
	b.WriteString("# A learning session. The server keeps this file: what the session touched\n" +
		"# and the names it shows them under. The notes are Notes.md and the\n" +
		"# recap is Recap.md, beside it.\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		panic(err) // Meta always encodes
	}
	enc.Close()
	return b.Bytes()
}

// countPoints counts the recap's entries: ### headings outside code blocks.
func countPoints(text string) int {
	n := 0
	fence := ""
	for line := range strings.Lines(text) {
		t := strings.TrimLeft(line, " ")
		if len(line)-len(t) > 3 {
			continue
		}
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		switch {
		case strings.HasPrefix(t, "```"):
			fence = "```"
		case strings.HasPrefix(t, "~~~"):
			fence = "~~~"
		case strings.HasPrefix(t, "### ") || strings.TrimRight(t, "\r\n") == "###":
			n++
		}
	}
	return n
}

// ---- changing ----

// Open starts a session and makes it the caller's open session.
func (s *Store) Open(ctx context.Context, actor, title, course, parent string) (Session, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return Session{}, err
	}
	if course, err = cleanCourse(course); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.Find(ctx, title); err == nil {
		return Session{}, ErrExists
	} else if !errors.Is(err, ErrNotFound) {
		return Session{}, err
	}
	parentID := ""
	if strings.TrimSpace(parent) != "" {
		p, err := s.Find(ctx, parent)
		if errors.Is(err, ErrNotFound) {
			return Session{}, &InputError{"there is no session with the parent's name"}
		}
		if err != nil {
			return Session{}, err
		}
		parentID = p.ID
	}
	id, err := s.freeID(title)
	if err != nil {
		return Session{}, err
	}
	now := s.now().UTC().Truncate(time.Second)
	m := Meta{Title: title, Course: course, Parent: parentID, Status: StatusOpen, Started: now, Updated: now}
	folder := folderOf(id)
	if _, err := s.v.Write(ctx, actor, folder+"/"+MetaFile, bytes.NewReader(format(m)), ""); err != nil {
		return Session{}, err
	}
	if _, err := s.v.Write(ctx, actor, folder+"/"+RecapFile, strings.NewReader("# "+title+"\n"), ""); err != nil {
		return Session{}, err
	}
	if _, err := s.v.Write(ctx, actor, folder+"/"+NotesFile, strings.NewReader("# "+title+": notes\n"), ""); err != nil {
		return Session{}, err
	}
	if err := s.bind(ctx, actor, id); err != nil {
		return Session{}, err
	}
	sess, _, err := s.load(id)
	return sess, err
}

// Resume reopens a session found by name and makes it the caller's.
func (s *Store) Resume(ctx context.Context, actor, name string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.Find(ctx, name)
	if err != nil {
		return Session{}, err
	}
	if sess.Status != StatusOpen {
		if err := s.update(ctx, actor, sess.ID, func(m *Meta) (bool, error) {
			m.Status = StatusOpen
			return true, nil
		}); err != nil {
			return Session{}, err
		}
	}
	if err := s.bind(ctx, actor, sess.ID); err != nil {
		return Session{}, err
	}
	sess, _, err = s.load(sess.ID)
	return sess, err
}

// Close marks a session closed and ends it for everyone it was open for.
// An empty name closes the caller's open session.
func (s *Store) Close(ctx context.Context, actor, name string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var sess Session
	var err error
	if strings.TrimSpace(name) == "" {
		id, err := s.current(ctx, actor)
		if err != nil {
			return Session{}, err
		}
		if id == "" {
			return Session{}, ErrNone
		}
		sess, _, err = s.load(id)
		if err != nil {
			return Session{}, err
		}
	} else if sess, err = s.Find(ctx, name); err != nil {
		return Session{}, err
	}
	if err := s.update(ctx, actor, sess.ID, func(m *Meta) (bool, error) {
		changed := m.Status != StatusClosed
		m.Status = StatusClosed
		return changed, nil
	}); err != nil {
		return Session{}, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM session_bindings WHERE session = ?`, sess.ID); err != nil {
		return Session{}, err
	}
	sess, _, err = s.load(sess.ID)
	return sess, err
}

// SetAliases gives files of the session names to show them under. An empty
// alias shows the file under its own name again. Every path must be a file
// the session touched.
func (s *Store) SetAliases(ctx context.Context, actor, id string, aliases map[string]string) (Detail, error) {
	if !validID(id) {
		return Detail{}, ErrNotFound
	}
	clean := make(map[string]string, len(aliases))
	for p, a := range aliases {
		a, err := CleanAlias(a)
		if err != nil {
			return Detail{}, err
		}
		clean[p] = a
	}
	s.mu.Lock()
	err := s.update(ctx, actor, id, func(m *Meta) (bool, error) {
		for p := range clean {
			if !slices.ContainsFunc(m.Files, func(f File) bool { return f.Path == p }) {
				return false, &InputError{"every path must be a file the session touched"}
			}
		}
		changed := false
		for i, f := range m.Files {
			if a, ok := clean[f.Path]; ok && a != f.Alias {
				m.Files[i].Alias, changed = a, true
			}
		}
		return changed, nil
	})
	s.mu.Unlock()
	if err != nil {
		return Detail{}, err
	}
	return s.Get(ctx, id)
}

// Touch records that the caller touched the file at p, in the session open
// for it. With none open it does nothing. Failures are logged, never passed
// on, since the caller's own change has already been made.
func (s *Store) Touch(ctx context.Context, actor, p string, kind Touch) {
	if err := s.touch(ctx, actor, p, kind); err != nil {
		s.log.Error("record session touch", "op", string(kind), "err", err.Error())
	}
}

func (s *Store) touch(ctx context.Context, actor, p string, kind Touch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.current(ctx, actor)
	if err != nil || id == "" {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE session_bindings SET used_at = ? WHERE actor = ?`, s.now().UnixMilli(), actor); err != nil {
		return err
	}
	// The session's own record, recap and notes are not among its files.
	if IsMeta(p) || p == folderOf(id)+"/"+RecapFile || p == folderOf(id)+"/"+NotesFile {
		return nil
	}
	now := s.now().UTC().Truncate(time.Second)
	return s.update(ctx, actor, id, func(m *Meta) (bool, error) {
		for i, f := range m.Files {
			if f.Path == p {
				if kind.rank() > f.Touch.rank() {
					m.Files[i].Touch = kind
					return true, nil
				}
				return false, nil
			}
		}
		if len(m.Files) >= maxFiles {
			return false, nil
		}
		m.Files = append(m.Files, File{Path: p, Touch: kind, At: now})
		return true, nil
	})
}

// FollowMove keeps sessions pointing at files that moved from one path to
// another, and keeps bindings and children with a session folder that moved.
func (s *Store) FollowMove(ctx context.Context, actor, from, to string) {
	if err := s.followMove(ctx, actor, from, to); err != nil {
		s.log.Error("follow a move in the sessions", "err", err.Error())
	}
}

func (s *Store) followMove(ctx context.Context, actor, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	moved := func(p string) (string, bool) {
		if vault.Within(p, from) {
			return to + p[len(from):], true
		}
		return p, false
	}
	oldID, newID := "", ""
	if vault.Parent(from) == Dir && vault.Parent(to) == Dir {
		oldID, newID = from[len(Dir)+1:], to[len(Dir)+1:]
		if _, err := s.db.ExecContext(ctx, `UPDATE session_bindings SET session = ? WHERE session = ?`, newID, oldID); err != nil {
			return err
		}
	}
	all, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, sess := range all {
		hit := oldID != "" && sess.rawParent == oldID
		for _, f := range sess.files {
			if _, ok := moved(f.Path); ok {
				hit = true
			}
		}
		if !hit {
			continue
		}
		err := s.update(ctx, actor, sess.ID, func(m *Meta) (bool, error) {
			if oldID != "" && m.Parent == oldID {
				m.Parent = newID
			}
			for i := range m.Files {
				m.Files[i].Path, _ = moved(m.Files[i].Path)
			}
			return true, nil
		})
		if err != nil && !errors.Is(err, ErrBroken) {
			return err
		}
	}
	return nil
}

// update rewrites a session.yaml with fn, unless fn reports no change. A
// concurrent edit to the file is retried on its new content.
func (s *Store) update(ctx context.Context, actor, id string, fn func(*Meta) (bool, error)) error {
	p := folderOf(id) + "/" + MetaFile
	for range 3 {
		f, err := s.v.Read(p)
		if errors.Is(err, vault.ErrNotFound) || errors.Is(err, vault.ErrIsFolder) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(f, maxMetaBytes+1))
		f.Close()
		if err != nil {
			return err
		}
		m, err := parse(b)
		if err != nil {
			return err
		}
		if changed, err := fn(&m); err != nil || !changed {
			return err
		}
		m.Updated = s.now().UTC().Truncate(time.Second)
		out := format(m)
		if len(out) > maxMetaBytes {
			return errors.New("session.yaml would pass 1 MiB")
		}
		_, err = s.v.Write(ctx, actor, p, bytes.NewReader(out), f.Hash)
		var conflict *vault.ConflictError
		if !errors.As(err, &conflict) {
			return err
		}
	}
	return errors.New("session.yaml kept changing")
}

// ---- open sessions ----

// Current returns the session open for the caller, or "".
func (s *Store) Current(ctx context.Context, actor string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current(ctx, actor)
}

func (s *Store) current(ctx context.Context, actor string) (string, error) {
	var id string
	var used int64
	err := s.db.QueryRowContext(ctx, `SELECT session, used_at FROM session_bindings WHERE actor = ?`, actor).Scan(&id, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if s.now().Sub(time.UnixMilli(used)) <= IdleTimeout {
		if _, ok, err := s.load(id); err != nil || ok {
			return id, err
		}
	}
	// Idle too long, or the session is gone.
	_, err = s.db.ExecContext(ctx, `DELETE FROM session_bindings WHERE actor = ?`, actor)
	return "", err
}

// OpenFor names the session open for actor, or "". It reads only the
// database, so a vault observer may call it.
func (s *Store) OpenFor(ctx context.Context, actor string) string {
	var id string
	since := s.now().Add(-IdleTimeout).UnixMilli()
	err := s.db.QueryRowContext(ctx, `SELECT session FROM session_bindings WHERE actor = ? AND used_at >= ?`, actor, since).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.log.Error("open session", "err", err.Error())
	}
	return id
}

// Attach makes a session the caller's open one, so its changes are
// recorded there. An empty id ends it.
func (s *Store) Attach(ctx context.Context, actor, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM session_bindings WHERE actor = ?`, actor)
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	if _, ok, err := s.load(id); err != nil || !ok {
		if err == nil {
			err = ErrNotFound
		}
		return err
	}
	return s.bind(ctx, actor, id)
}

func (s *Store) bind(ctx context.Context, actor, id string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO session_bindings (actor, session, used_at) VALUES (?, ?, ?)
		 ON CONFLICT (actor) DO UPDATE SET session = excluded.session, used_at = excluded.used_at`,
		actor, id, s.now().UnixMilli())
	return err
}

// ---- names ----

func validID(id string) bool {
	if id == "" || strings.Contains(id, "/") || vault.Hidden(id) {
		return false
	}
	_, err := vault.Clean(folderOf(id))
	return err == nil
}

// freeID turns a title into a free folder name: characters some systems
// refuse become hyphens, and a taken name gets " (2)" and so on.
func (s *Store) freeID(title string) (string, error) {
	var b strings.Builder
	for _, r := range title {
		switch {
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('-')
		case unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	base := strings.TrimLeft(strings.TrimSpace(b.String()), ". ")
	for len(base) > maxFolderName {
		_, size := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-size]
	}
	base = strings.TrimRight(base, ". ")
	if base == "" {
		base = "Session"
	}
	for i := 1; i < 1000; i++ {
		id := base
		if i > 1 {
			id = fmt.Sprintf("%s (%d)", base, i)
		}
		if !validID(id) {
			return "", &InputError{"the title cannot be made into a folder name"}
		}
		if _, err := s.v.Stat(folderOf(id)); errors.Is(err, vault.ErrNotFound) {
			return id, nil
		}
	}
	return "", errors.New("no free folder name")
}

func plainText(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return utf8.ValidString(s)
}

// cleanTitle checks a session's title. It heads the recap note, so a call
// or Obsidian syntax in it would read as one or be a problem there.
func cleanTitle(t string) (string, error) {
	t = strings.Join(strings.Fields(t), " ")
	if t == "" || utf8.RuneCountInString(t) > maxTitle || !plainText(t) {
		return "", &InputError{"the title must be 1 to 120 characters of text"}
	}
	if doc := syntax.Parse("# " + t); len(doc.Nodes) > 0 || len(doc.Problems) > 0 {
		return "", &InputError{"the title must be plain text, without plugin calls or Obsidian syntax"}
	}
	return t, nil
}

func cleanCourse(c string) (string, error) {
	c = strings.TrimSpace(c)
	if utf8.RuneCountInString(c) > maxCourse || !plainText(c) {
		return "", &InputError{"the course must be a course code of at most 32 characters, such as CS451"}
	}
	return c, nil
}

// CleanAlias checks a pseudo path such as "Decks/Graphs deck" and trims
// each part. "" is no alias.
func CleanAlias(a string) (string, error) {
	if strings.TrimSpace(a) == "" {
		return "", nil
	}
	bad := &InputError{"an alias must be 1 to 200 characters of text, with folders split by /, such as Decks/Graphs deck"}
	if utf8.RuneCountInString(a) > maxAlias || !plainText(a) {
		return "", bad
	}
	parts := strings.Split(a, "/")
	for i, p := range parts {
		p = strings.Join(strings.Fields(p), " ")
		if p == "" || p == "." || p == ".." {
			return "", bad
		}
		parts[i] = p
	}
	return strings.Join(parts, "/"), nil
}
