package skills

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	if !slices.Equal(Protected(), []string{p}) || !IsBuiltIn("session-recap") || IsBuiltIn("how-i-learn") || IsBuiltIn("../x") {
		t.Fatalf("built-in set: %v", Protected())
	}

	// Created when missing, even with no starter skills, and loadable.
	wrote, err := EnsureBuiltIn(ctx, v, "server")
	if err != nil || !slices.Equal(wrote, []string{"session-recap"}) {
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
