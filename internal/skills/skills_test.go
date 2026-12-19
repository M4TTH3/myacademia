package skills

import (
	"io/fs"
	"strings"
	"testing"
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
