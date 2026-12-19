// Package skills reads the skills in the vault's Skills folder: one folder
// per skill, each with a SKILL.md. The server offers them to Claude through
// the MCP skills extension and a fallback tool.
//
// A skill that breaks a rule of the extension is still listed, with the
// reason, so the web app can say why Claude does not get it.
package skills

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	mcpskills "github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"go.yaml.in/yaml/v3"

	"myacademia/internal/vault"
)

// Dir is the vault folder that holds the skills.
const Dir = "Skills"

// MainFile is the file every skill folder needs.
const MainFile = "SKILL.md"

// Limits from the skills extension and Claude's connector docs.
const (
	MaxSkills   = 100
	maxFiles    = 512
	maxBytes    = 16 << 20
	maxMainFile = 1 << 20
	maxDescLen  = 1024
)

// ErrNotFound means there is no skill folder with that name.
var ErrNotFound = errors.New("no such skill")

var nameRule = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// File is one file of a skill.
type File struct {
	Path string // vault path
	Rel  string // path inside the skill folder
	Size int64
	Hash string // lower-case hex SHA-256
}

// Skill is one folder in Skills.
type Skill struct {
	Name        string `json:"name"` // the folder name
	Description string `json:"description"`
	Path        string `json:"path"`              // vault path of its SKILL.md
	Problem     string `json:"problem,omitempty"` // why Claude does not get it, "" if served
	BuiltIn     bool   `json:"builtIn,omitempty"` // kept by the server: see EnsureBuiltIn
	Files       []File `json:"-"`                 // SKILL.md first
	Text        string `json:"-"`                 // SKILL.md, when it could be read

	frontmatter map[string]any
}

// Served reports whether Claude gets the skill.
func (s Skill) Served() bool { return s.Problem == "" }

// URI names a file of a skill in the extension's scheme.
func URI(name, rel string) string { return "skill://" + name + "/" + rel }

// ParseURI splits a skill:// URI into the skill name and the file path in it.
func ParseURI(uri string) (name, rel string, ok bool) {
	rest, ok := strings.CutPrefix(uri, "skill://")
	if !ok {
		return "", "", false
	}
	name, rel, ok = strings.Cut(rest, "/")
	return name, rel, ok && nameRule.MatchString(name) && rel != ""
}

// Entry is a served skill in the extension's form.
func (s Skill) Entry() *mcpskills.Skill {
	res := make([]*mcpskills.Resource, len(s.Files))
	for i, f := range s.Files {
		res[i] = &mcpskills.Resource{URI: URI(s.Name, f.Rel), Digest: "sha256:" + f.Hash, Size: f.Size}
	}
	return &mcpskills.Skill{
		URI:         URI(s.Name, MainFile),
		Frontmatter: mcpskills.Frontmatter(s.frontmatter),
		Resources:   mcpskills.StaticResources(res...),
	}
}

// File returns the skill's file at rel, if it has one.
func (s Skill) File(rel string) (File, bool) {
	for _, f := range s.Files {
		if f.Rel == rel {
			return f, true
		}
	}
	return File{}, false
}

// List reads every skill folder, by name. Past MaxSkills served skills, the
// rest are listed with a problem.
func List(v *vault.Vault) ([]Skill, error) {
	entries, err := v.List(Dir)
	if errors.Is(err, vault.ErrNotFound) || errors.Is(err, vault.ErrNotFolder) {
		return []Skill{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Skill{}
	served := 0
	for _, e := range entries {
		if !e.IsFolder() || vault.Hidden(e.Name) {
			continue
		}
		s, err := read(v, e.Name)
		if err != nil {
			return nil, err
		}
		if s.Served() {
			if served == MaxSkills {
				s.Problem = fmt.Sprintf("Claude gets at most %d skills, and this one is past that.", MaxSkills)
			} else {
				served++
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// Get reads the skill folder called name.
func Get(v *vault.Vault, name string) (Skill, error) {
	if name == "" || strings.ContainsAny(name, "/\\") || vault.Hidden(name) {
		return Skill{}, ErrNotFound
	}
	e, err := v.Stat(Dir + "/" + name)
	if err != nil || !e.IsFolder() {
		return Skill{}, ErrNotFound
	}
	return read(v, name)
}

// read loads a skill folder and checks it against the extension's rules.
func read(v *vault.Vault, name string) (Skill, error) {
	dir := Dir + "/" + name
	s := Skill{Name: name, Path: dir + "/" + MainFile, BuiltIn: IsBuiltIn(name)}
	var total int64
	err := v.Walk(dir, func(e vault.Entry) error {
		rel := strings.TrimPrefix(e.Path, dir+"/")
		if vault.Hidden(rel) {
			if e.IsFolder() {
				return vault.SkipFolder
			}
			return nil
		}
		if e.IsFolder() {
			return nil
		}
		total += e.Size
		if len(s.Files) == maxFiles || total > maxBytes {
			return errTooBig
		}
		f, err := v.Read(e.Path)
		if err != nil {
			return nil // removed meanwhile
		}
		f.Close()
		s.Files = append(s.Files, File{Path: e.Path, Rel: rel, Size: f.Size, Hash: f.Hash})
		return nil
	})
	if errors.Is(err, errTooBig) {
		s.Problem = fmt.Sprintf("The folder is too big for Claude: at most %d files and 16 MiB.", maxFiles)
		return s, nil
	}
	if err != nil {
		return Skill{}, err
	}
	main := slices.IndexFunc(s.Files, func(f File) bool { return f.Rel == MainFile })
	if main < 0 {
		s.Problem = "The folder has no " + MainFile + "."
		return s, nil
	}
	// SKILL.md first, as Claude reads it first.
	s.Files[0], s.Files[main] = s.Files[main], s.Files[0]
	if s.Files[0].Size > maxMainFile {
		s.Problem = MainFile + " is over 1 MB."
		return s, nil
	}
	text, err := readText(v, s.Path)
	if err != nil {
		return Skill{}, err
	}
	s.Text = text
	if s.Problem = check(&s); s.Problem != "" {
		return s, nil
	}
	// The SDK parses SKILL.md as a client would and compares it with the entry.
	if err := mcpskills.VerifySkillMD(s.Entry(), []byte(text)); err != nil {
		s.Problem = "Claude would not accept it: " + strings.TrimPrefix(err.Error(), "skills: ")
	}
	return s, nil
}

var errTooBig = errors.New("skill too big")

// check fills in the front matter and returns what is wrong, or "".
func check(s *Skill) string {
	if !nameRule.MatchString(s.Name) || len(s.Name) > 64 {
		return "The folder name must be 1 to 64 lower-case letters, digits and single hyphens, such as slide-notes."
	}
	if s.Name == "anthropic-skills" {
		return "That name is reserved by Claude."
	}
	fm, err := ParseFrontmatter([]byte(s.Text))
	if err != nil {
		return err.Error()
	}
	s.frontmatter = fm
	if name, _ := fm["name"].(string); name != s.Name {
		return "The name in the front matter must be the folder name, " + s.Name + "."
	}
	desc, _ := fm["description"].(string)
	s.Description = strings.TrimSpace(desc)
	if n := utf8.RuneCountInString(desc); s.Description == "" || n > maxDescLen {
		return "The front matter needs a description of 1 to 1024 characters."
	}
	if _, err := json.Marshal(fm); err != nil {
		return "The front matter has values Claude cannot read."
	}
	return ""
}

func readText(v *vault.Vault, p string) (string, error) {
	f, err := v.Read(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxMainFile))
	return string(b), err
}

// ParseFrontmatter returns the YAML front matter of a SKILL.md, read as the
// MCP SDK reads it: dates stay strings and keys must be strings.
func ParseFrontmatter(b []byte) (map[string]any, error) {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(b, []byte("---\n")) {
		return nil, errors.New("SKILL.md must start with front matter: a line ---, then name and description, then ---.")
	}
	end := bytes.Index(b[4:], []byte("\n---\n"))
	if end < 0 && bytes.HasSuffix(b, []byte("\n---")) {
		end = len(b) - 8
	}
	if end < 0 {
		return nil, errors.New("The front matter has no closing --- line.")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b[4:4+end], &doc); err != nil {
		return nil, errors.New("The front matter is not valid YAML.")
	}
	keepTimestamps(&doc)
	var fm map[string]any
	if err := doc.Decode(&fm); err != nil || fm == nil {
		return nil, errors.New("The front matter must be a list of keys and values.")
	}
	for k, val := range fm {
		n, err := stringKeys(val)
		if err != nil {
			return nil, err
		}
		fm[k] = n
	}
	return fm, nil
}

// keepTimestamps leaves dates as written, since JSON has no date type.
func keepTimestamps(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" {
		n.Tag = "!!str"
	}
	for _, c := range n.Content {
		keepTimestamps(c)
	}
}

func stringKeys(v any) (any, error) {
	switch v := v.(type) {
	case map[string]any:
		for k, item := range v {
			n, err := stringKeys(item)
			if err != nil {
				return nil, err
			}
			v[k] = n
		}
		return v, nil
	case map[any]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			ks, ok := k.(string)
			if !ok {
				return nil, errors.New("Every key in the front matter must be text.")
			}
			n, err := stringKeys(item)
			if err != nil {
				return nil, err
			}
			out[ks] = n
		}
		return out, nil
	case []any:
		for i, item := range v {
			n, err := stringKeys(item)
			if err != nil {
				return nil, err
			}
			v[i] = n
		}
		return v, nil
	}
	return v, nil
}

//go:embed starter
var starter embed.FS

// Seed creates the Skills folder with the starter skills when the vault has
// none. A skill deleted later stays deleted while the folder exists.
func Seed(ctx context.Context, v *vault.Vault, actor string) (bool, error) {
	if _, err := v.Stat(Dir); !errors.Is(err, vault.ErrNotFound) {
		return false, err
	}
	err := fs.WalkDir(starter, "starter", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := starter.ReadFile(name)
		if err != nil {
			return err
		}
		p := path.Join(Dir, strings.TrimPrefix(name, "starter/"))
		_, err = v.Write(ctx, actor, p, bytes.NewReader(b), "")
		return err
	})
	return err == nil, err
}

//go:embed builtin
var builtin embed.FS

// IsBuiltIn reports whether name is a skill the server keeps. Its SKILL.md
// is created at startup if missing, cannot be deleted, moved or saved empty,
// and can be reset to its default.
func IsBuiltIn(name string) bool {
	_, ok := Default(name)
	return ok
}

// Default returns a built-in skill's default SKILL.md.
func Default(name string) ([]byte, bool) {
	if !nameRule.MatchString(name) {
		return nil, false
	}
	b, err := builtin.ReadFile("builtin/" + name + "/" + MainFile)
	return b, err == nil
}

// Protected lists the vault paths of the built-in skills' SKILL.md files.
func Protected() []string {
	var out []string
	des, _ := builtin.ReadDir("builtin")
	for _, d := range des {
		out = append(out, Dir+"/"+d.Name()+"/"+MainFile)
	}
	return out
}

// EnsureBuiltIn writes each built-in skill's SKILL.md that is missing or
// blank, and returns the names it wrote. It runs at every start, whether or
// not the starter skills were seeded.
func EnsureBuiltIn(ctx context.Context, v *vault.Vault, actor string) ([]string, error) {
	var wrote []string
	for _, p := range Protected() {
		name := path.Base(path.Dir(p))
		def, _ := Default(name)
		base := ""
		if f, err := v.Read(p); err == nil {
			b, rerr := io.ReadAll(io.LimitReader(f, 4096))
			f.Close()
			if rerr != nil {
				return wrote, rerr
			}
			if len(bytes.TrimSpace(b)) > 0 {
				continue
			}
			base = f.Hash
		} else if !errors.Is(err, vault.ErrNotFound) {
			return wrote, err
		}
		if _, err := v.Write(ctx, actor, p, bytes.NewReader(def), base); err != nil {
			return wrote, err
		}
		wrote = append(wrote, name)
	}
	return wrote, nil
}

// Reset writes a built-in skill's default SKILL.md over the current one.
func Reset(ctx context.Context, v *vault.Vault, actor, name string) (vault.Written, error) {
	def, ok := Default(name)
	if !ok {
		return vault.Written{}, ErrNotFound
	}
	p := Dir + "/" + name + "/" + MainFile
	base := ""
	if f, err := v.Read(p); err == nil {
		f.Close()
		base = f.Hash
	} else if !errors.Is(err, vault.ErrNotFound) {
		return vault.Written{}, err
	}
	return v.Write(ctx, actor, p, bytes.NewReader(def), base)
}
