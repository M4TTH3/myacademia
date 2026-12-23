package skills

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"myacademia/internal/lease"
	"myacademia/internal/syntax"
	"myacademia/internal/vault"
)

func TestParseFrontmatter(t *testing.T) {
	fm, err := ParseFrontmatter([]byte("---\r\nname: a\r\ndescription: Does a.\r\nupdated: 2026-12-19\r\nmetadata:\r\n  v: 2\r\n---\r\n# A\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	// Dates stay as written, as the SDK reads them.
	if fm["name"] != "a" || fm["updated"] != "2026-12-19" || fm["metadata"].(map[string]any)["v"] != 2 {
		t.Fatalf("%#v", fm)
	}
	if _, err := ParseFrontmatter([]byte("---\nname: a\ndescription: b\n---")); err != nil {
		t.Fatalf("closing line at the end: %v", err)
	}
	for _, bad := range []string{"# no front matter", "---\nname: a\n", "---\n: [\n---\n", "---\n- a\n---\n"} {
		if _, err := ParseFrontmatter([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestParseURI(t *testing.T) {
	name, rel, ok := ParseURI("skill://slide-notes/examples/a b.md")
	if !ok || name != "slide-notes" || rel != "examples/a b.md" {
		t.Fatalf("%q %q %v", name, rel, ok)
	}
	for _, bad := range []string{"skill://slide-notes", "skill://Slide/SKILL.md", "file://a/SKILL.md", "skill:///SKILL.md"} {
		if _, _, ok := ParseURI(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Every starter skill must be one Claude accepts.
func TestStarterSkills(t *testing.T) {
	err := fs.WalkDir(starter, "starter", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(name, "/"+MainFile) {
			return err
		}
		b, _ := starter.ReadFile(name)
		s := Skill{Name: strings.Split(name, "/")[1], Text: string(b)}
		if problem := check(&s); problem != "" {
			t.Errorf("%s: %s", name, problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBuiltInSkill(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "vault")
	os.Mkdir(dir, 0o700)
	v, err := vault.Open(vault.Options{Dir: dir, MaxFileSize: 1 << 20, Protected: Protected()})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const p = "Skills/session-recap/SKILL.md"
	if !slices.Equal(Protected(), []string{"Skills/session-notes/SKILL.md", p}) || !IsBuiltIn("session-recap") || IsBuiltIn("how-i-learn") || IsBuiltIn("../x") {
		t.Fatalf("built-in set: %v", Protected())
	}

	// Created when missing, even with no starter skills, and loadable.
	wrote, err := EnsureBuiltIn(ctx, v, "server")
	if err != nil || !slices.Equal(wrote, []string{"session-notes", "session-recap"}) {
		t.Fatalf("ensure: %v %v", wrote, err)
	}
	sk, err := Get(v, "session-recap")
	if err != nil || !sk.Served() || !sk.BuiltIn {
		t.Fatalf("skill: %+v %v", sk, err)
	}

	// An edit is kept at the next start.
	f, _ := v.Read(p)
	f.Close()
	w, err := v.Write(ctx, "web", p, strings.NewReader("---\nname: session-recap\ndescription: Mine.\n---\n# Mine\n"), f.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if wrote, _ := EnsureBuiltIn(ctx, v, "server"); len(wrote) != 0 {
		t.Fatalf("an edited skill was replaced: %v", wrote)
	}

	// Emptied on disk, it comes back.
	os.WriteFile(filepath.Join(dir, filepath.FromSlash(p)), []byte(strings.Repeat(" \n", 5000)), 0o644)
	if wrote, err := EnsureBuiltIn(ctx, v, "server"); err != nil || len(wrote) != 1 {
		t.Fatalf("blank: %v %v", wrote, err)
	}

	// Reset puts the default back over an edit.
	def, _ := Default("session-recap")
	f, _ = v.Read(p)
	f.Close()
	if _, err := v.Write(ctx, "web", p, strings.NewReader("# Edited\n"), f.Hash); err != nil {
		t.Fatal(err)
	}
	if w, err = Reset(ctx, v, "web", "session-recap"); err != nil || w.Hash != vault.HashBytes(def) {
		t.Fatalf("reset: %+v %v", w, err)
	}
	if _, err := Reset(ctx, v, "web", "how-i-learn"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reset of an ordinary skill: %v", err)
	}
	s := Skill{Name: "session-recap", Text: string(def)}
	if problem := check(&s); problem != "" {
		t.Fatal(problem)
	}
}

// Claude copies the examples, so each must pass the check on what it writes.
func TestExamplesParse(t *testing.T) {
	examples := 0
	for _, fsys := range []fs.FS{starter, builtin} {
		fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || path.Base(p) != MainFile {
				return err
			}
			b, _ := fs.ReadFile(fsys, p)
			for _, problem := range syntax.Parse(string(b)).Problems {
				t.Errorf("%s: %+v", p, problem)
			}
			for _, example := range markdownFences(string(b)) {
				examples++
				for _, problem := range syntax.Parse(example).Problems {
					t.Errorf("%s, an example: %+v", p, problem)
				}
			}
			return nil
		})
	}
	if examples < 4 {
		t.Errorf("only %d examples found", examples)
	}
}

// markdownFences are the bodies of the fenced markdown blocks at the start of a line.
func markdownFences(s string) []string {
	var out []string
	fence, body := "", ""
	for line := range strings.Lines(s) {
		line = strings.TrimSuffix(line, "\n")
		switch ticks := strings.TrimSuffix(line, "markdown"); {
		case fence == "" && ticks != line && strings.HasPrefix(ticks, "```") && strings.Trim(ticks, "`") == "":
			fence = ticks
		case fence != "" && line == fence:
			out = append(out, body)
			fence, body = "", ""
		case fence != "":
			body += line + "\n"
		}
	}
	return out
}

// busyLeases is the web editor holding a lease on one path.
type busyLeases string

func (b busyLeases) Check(_ context.Context, actor string, paths ...string) error {
	if actor != "web" && slices.Contains(paths, string(b)) {
		return &lease.BusyError{Path: string(b)}
	}
	return nil
}

func TestUpdateDefaults(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "vault")
	os.Mkdir(dir, 0o700)
	const open = "Skills/slide-notes/SKILL.md"
	v, err := vault.Open(vault.Options{Dir: dir, MaxFileSize: 1 << 20, Leases: busyLeases(open)})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	put := func(p, text string) {
		t.Helper()
		if _, err := v.Write(ctx, "web", p, strings.NewReader(text), ""); err != nil {
			t.Fatal(err)
		}
	}
	get := func(p string) string {
		t.Helper()
		f, err := v.Read(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		return string(b)
	}
	old := func(rel, text string) {
		h := vault.HashBytes([]byte(text))
		oldDefaults[h] = rel
		t.Cleanup(func() { delete(oldDefaults, h) })
	}
	// At an old default: updated. Changed by the user, or open in the
	// editor: left. Missing: not created.
	old("how-i-learn/SKILL.md", "an old default\n")
	old("using-the-vault/SKILL.md", "another old default\n")
	old("slide-notes/SKILL.md", "an open old default\n")
	put("Skills/how-i-learn/SKILL.md", "an old default\n")
	put("Skills/using-the-vault/SKILL.md", "changed by the user\n")
	put(open, "an open old default\n")

	wrote, err := UpdateDefaults(ctx, v, "server")
	if err != nil || !slices.Equal(wrote, []string{"Skills/how-i-learn/SKILL.md"}) {
		t.Fatalf("wrote %v %v", wrote, err)
	}
	def, _ := DefaultFile("Skills/how-i-learn/SKILL.md")
	if get("Skills/how-i-learn/SKILL.md") != string(def) {
		t.Error("not at the new default")
	}
	if get("Skills/using-the-vault/SKILL.md") != "changed by the user\n" || get(open) != "an open old default\n" {
		t.Error("a file was replaced")
	}
	if _, err := v.Stat("Skills/schedule-and-calendar/SKILL.md"); !errors.Is(err, vault.ErrNotFound) {
		t.Errorf("a missing skill was created: %v", err)
	}
	// Once at the new default, nothing more.
	if wrote, err := UpdateDefaults(ctx, v, "server"); err != nil || len(wrote) != 0 {
		t.Fatalf("second run: %v %v", wrote, err)
	}
}

// The defaults now, by hash. Editing one fails this test: add the hash it
// had to oldDefaults, so a vault still at it gets the new default, then
// pin the new hash here.
var currentDefaults = map[string]string{
	"session-notes/SKILL.md":         "ffb87aeca5d2c994a2ae706c67fca725f93fde18342233fd9529130b52e79037",
	"session-recap/SKILL.md":         "2954b023f773748cf6d9fcb3ad497dfc5f3103d27ae4d92204c127701f4deed6",
	"how-i-learn/SKILL.md":           "7973a3a396526dff1d78478449294a85fabf6b47fe649c6a314b2a97a67ac934",
	"schedule-and-calendar/SKILL.md": "e6f6d4c7354d0d5da4c39686ceb6bc3fafb1393fe6c811e8057058303377e3f8",
	"slide-notes/SKILL.md":           "fe0d05d4b8abe9a11497cd0dcc1b8a106e8d40bcb2e256edcde00c250cf43819",
	"using-the-vault/SKILL.md":       "25cb19140780f2dbf88cc8ef21c474900e1414bee380705becc7c01409597519",
	"vault-over-http/SKILL.md":       "e8be0302dd2bad28345e46bcfeebf43568d597abea520dc7a3240b1923ae2a20",
}

func TestCurrentDefaults(t *testing.T) {
	seen := map[string]bool{}
	for _, fsys := range []fs.FS{starter, builtin} {
		fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			_, rel, _ := strings.Cut(p, "/")
			b, _ := fs.ReadFile(fsys, p)
			seen[rel] = true
			h, pinned := vault.HashBytes(b), currentDefaults[rel]
			switch {
			case pinned == "":
				t.Errorf("%s is new: pin %q here", rel, h)
			case h != pinned:
				t.Errorf("%s changed: add %q to oldDefaults, then pin %q here", rel, pinned, h)
			}
			return nil
		})
	}
	for rel := range currentDefaults {
		if !seen[rel] {
			t.Errorf("%s is pinned but is no default", rel)
		}
	}
}

// No file's current default is listed as an earlier one.
func TestOldDefaults(t *testing.T) {
	for h, rel := range oldDefaults {
		if def, ok := DefaultFile(Dir + "/" + rel); !ok {
			t.Errorf("%s is not a skill file", rel)
		} else if vault.HashBytes(def) == h {
			t.Errorf("%s: its current default is listed as old", rel)
		}
	}
}
