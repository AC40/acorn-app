// Package skills keeps the skill library: folders in the Agent Skills format
// (data/skills/<name>/SKILL.md with YAML frontmatter name and description,
// then markdown instructions; more files may sit next to it). Every bot can
// read the folder; the engine lists skills in the system prompt and attaches
// a skill's SKILL.md to a turn when the user invokes it ($name or a mention).
package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/offers"
)

// FileName is the instructions file of a skill.
const FileName = "SKILL.md"

// MaxSize caps a SKILL.md.
const MaxSize = 256 << 10

// MaxNameLen and MaxDescriptionLen follow the Agent Skills format.
const (
	MaxNameLen        = 64
	MaxDescriptionLen = 1024
)

// Sources of a skill.
const (
	SourceUser = "user"
	SourceBot  = "bot"
)

// Errors. ErrInvalid wraps the reason a SKILL.md is refused.
var (
	ErrInvalid  = errors.New("invalid skill")
	ErrNotFound = errors.New("there is no such skill")
	ErrExists   = errors.New("a skill with this name already exists")
	// ErrNoImport: it was installed, or it lay there for too long.
	ErrNoImport = errors.New("this import is no longer open")
)

// Skill is the protocol type.
type Skill struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Path        string    `json:"path"` // absolute folder path on the server
	Source      string    `json:"source"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Origin      *Origin   `json:"origin,omitempty"` // nil: written here
}

// WithContent is a skill and its SKILL.md text.
type WithContent struct {
	Skill
	Content string `json:"content"`
}

// Meta is the frontmatter of a SKILL.md.
type Meta struct {
	Name        string
	Description string
}

var nameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidName reports whether n is a skill name: lowercase letters, digits and
// single hyphens between them, at most 64 characters.
func ValidName(n string) bool { return len(n) <= MaxNameLen && nameRE.MatchString(n) }

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Parse reads and checks the frontmatter of a SKILL.md.
func Parse(content string) (Meta, error) {
	if len(content) > MaxSize {
		return Meta{}, invalid("SKILL.md is larger than %d KB", MaxSize>>10)
	}
	fm, ok := frontmatter(content)
	if !ok {
		return Meta{}, invalid("SKILL.md must start with YAML frontmatter between --- lines (name and description)")
	}
	m := Meta{Name: strings.TrimSpace(fm["name"]), Description: strings.TrimSpace(fm["description"])}
	switch {
	case m.Name == "":
		return m, invalid("the frontmatter has no name")
	case !ValidName(m.Name):
		return m, invalid("the name %q is not valid: use lowercase letters, digits and hyphens, at most %d characters", m.Name, MaxNameLen)
	case m.Description == "":
		return m, invalid("the frontmatter has no description")
	case utf8.RuneCountInString(m.Description) > MaxDescriptionLen:
		return m, invalid("the description is longer than %d characters", MaxDescriptionLen)
	}
	return m, nil
}

// frontmatter returns the top-level scalar keys of the YAML block at the
// start of content. It understands plain, quoted and block (| and >)
// scalars; nested maps and lists are skipped. It is not a full YAML parser,
// only enough for the Agent Skills fields.
func frontmatter(content string) (map[string]string, bool) {
	content = strings.TrimPrefix(content, "\uFEFF")
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil, false
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if t := strings.TrimRight(lines[i], " \t"); t == "---" || t == "..." {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, false
	}
	out := map[string]string{}
	body := lines[1:end]
	for i := 0; i < len(body); i++ {
		line := body[i]
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' || line[0] == '-' {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		// Block scalars and plain scalars continued on indented lines.
		var cont []string
		j := i + 1
		for ; j < len(body); j++ {
			l := body[j]
			if l != "" && l[0] != ' ' && l[0] != '\t' {
				break
			}
			cont = append(cont, l)
		}
		switch {
		case strings.HasPrefix(val, "|") || strings.HasPrefix(val, ">"):
			out[key] = blockScalar(val[0] == '|', cont)
			i = j - 1
		case val == "":
			// A map or list follows (e.g. metadata:); not a scalar.
			i = j - 1
		default:
			if v, ok := unquote(val); ok {
				out[key] = v
			} else {
				parts := []string{stripComment(val)}
				for _, c := range cont {
					if t := strings.TrimSpace(c); t != "" {
						parts = append(parts, t)
					}
				}
				out[key] = strings.Join(parts, " ")
			}
			i = j - 1
		}
	}
	return out, true
}

func blockScalar(literal bool, lines []string) string {
	indent := -1
	var kept []string
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			kept = append(kept, "")
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if indent < 0 || n < indent {
			indent = n
		}
		kept = append(kept, l)
	}
	for i, l := range kept {
		if len(l) >= indent && indent > 0 {
			kept[i] = l[indent:]
		}
	}
	if literal {
		return strings.TrimRight(strings.Join(kept, "\n"), "\n")
	}
	var b strings.Builder
	for i, l := range kept {
		switch {
		case l == "":
			b.WriteString("\n")
		case i > 0 && kept[i-1] != "":
			b.WriteString(" " + l)
		default:
			b.WriteString(l)
		}
	}
	return strings.TrimSpace(b.String())
}

func unquote(v string) (string, bool) {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		var s string
		if json.Unmarshal([]byte(v), &s) == nil {
			return s, true
		}
		return v[1 : len(v)-1], true
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'"), true
	}
	return "", false
}

func stripComment(v string) string {
	if i := strings.Index(v, " #"); i >= 0 {
		return strings.TrimSpace(v[:i])
	}
	return v
}

// Library is the skill folder data/skills.
type Library struct {
	dir string
	bus events.Publisher
	web *http.Client // fetches skills by URL

	mu sync.Mutex

	open *offers.Shelf[*Import]
	held heldImports
}

// New returns the library in dir (created on first write). web fetches the
// skills that the user names by an address.
func New(dir string, bus events.Publisher, web *http.Client) *Library {
	return &Library{dir: dir, bus: bus, web: web, open: offers.New(func(*Import) {}), held: heldImports{by: map[string]*Import{}}}
}

// Dir is the folder that holds every skill.
func (l *Library) Dir() string { return l.dir }

// index keeps what the files cannot tell: who added a skill and when.
type indexEntry struct {
	Source    string    `json:"source"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Origin    *Origin   `json:"origin,omitempty"`
}

const indexFile = ".acorn-skills.json"

func (l *Library) readIndex() (map[string]indexEntry, error) {
	m := map[string]indexEntry{}
	b, err := os.ReadFile(filepath.Join(l.dir, indexFile))
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("the list of skills %s is damaged: %w", indexFile, err)
	}
	return m, nil
}

func (l *Library) writeIndex(m map[string]indexEntry) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(l.dir, indexFile), b)
}

func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// List returns the installed skills by name. Folders without a valid
// SKILL.md are left out.
func (l *Library) List(ctx context.Context) ([]Skill, error) {
	des, err := os.ReadDir(l.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Skill{}, nil
	}
	if err != nil {
		return nil, err
	}
	idx, _ := l.readIndex() // without it only the source and the dates are missing
	out := []Skill{}
	for _, de := range des {
		if !ValidName(de.Name()) {
			continue
		}
		s, _, err := l.load(de.Name(), idx)
		if err != nil {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Get returns one skill with its SKILL.md.
func (l *Library) Get(ctx context.Context, name string) (WithContent, error) {
	if !ValidName(name) {
		return WithContent{}, ErrNotFound
	}
	idx, _ := l.readIndex() // see List
	s, content, err := l.load(name, idx)
	if err != nil {
		return WithContent{}, err
	}
	return WithContent{Skill: s, Content: content}, nil
}

func (l *Library) load(name string, idx map[string]indexEntry) (Skill, string, error) {
	folder := filepath.Join(l.dir, name)
	fi, err := os.Stat(folder)
	if err != nil || !fi.IsDir() {
		return Skill{}, "", ErrNotFound
	}
	file := filepath.Join(folder, FileName)
	st, err := os.Stat(file)
	if err != nil || st.IsDir() {
		return Skill{}, "", ErrNotFound
	}
	if st.Size() > MaxSize {
		return Skill{}, "", invalid("SKILL.md is too large")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return Skill{}, "", err
	}
	m, err := Parse(string(b))
	if err != nil {
		return Skill{}, "", err
	}
	s := Skill{Name: name, Description: m.Description, Path: folder, Source: SourceUser,
		CreatedAt: st.ModTime().UTC(), UpdatedAt: st.ModTime().UTC()}
	if e, ok := idx[name]; ok {
		s.Origin = e.Origin
		if e.Source != "" {
			s.Source = e.Source
		}
		if !e.CreatedAt.IsZero() {
			s.CreatedAt = e.CreatedAt
		}
		// A SKILL.md edited by hand later is newer than the index.
		if e.UpdatedAt.After(s.UpdatedAt) {
			s.UpdatedAt = e.UpdatedAt
		}
		if s.CreatedAt.After(s.UpdatedAt) {
			s.CreatedAt = s.UpdatedAt
		}
	}
	return s, string(b), nil
}

// Create adds a new skill from a full SKILL.md. The name comes from the
// frontmatter; ErrExists when it is taken.
func (l *Library) Create(ctx context.Context, content, source string) (Skill, error) {
	m, err := Parse(content)
	if err != nil {
		return Skill{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.exists(m.Name) {
		return Skill{}, ErrExists
	}
	return l.write(m.Name, content, "created", func(e *indexEntry, now time.Time) { *e = indexEntry{Source: source, CreatedAt: now} })
}

// Replace overwrites the SKILL.md of an existing skill. The name in the
// frontmatter must stay the same.
func (l *Library) Replace(ctx context.Context, name, content string) (Skill, error) {
	m, err := Parse(content)
	if err != nil {
		return Skill{}, err
	}
	if m.Name != name {
		return Skill{}, invalid("the name in the frontmatter (%q) must stay %q; to rename a skill, add it under the new name and delete the old one", m.Name, name)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.exists(name) {
		return Skill{}, ErrNotFound
	}
	return l.write(name, content, "updated", func(e *indexEntry, now time.Time) {
		if e.CreatedAt.IsZero() { // a folder that was put there by hand
			*e = indexEntry{Source: SourceUser, CreatedAt: now}
		}
	})
}

func (l *Library) exists(name string) bool {
	_, err := os.Stat(filepath.Join(l.dir, name, FileName))
	return err == nil
}

// write stores a SKILL.md and its place in the index. Callers hold mu.
func (l *Library) write(name, content, action string, entry func(e *indexEntry, now time.Time)) (Skill, error) {
	idx, err := l.readIndex()
	if err != nil {
		return Skill{}, err
	}
	if err := writeAtomic(filepath.Join(l.dir, name, FileName), []byte(content)); err != nil {
		return Skill{}, err
	}
	e, now := idx[name], domain.Now()
	entry(&e, now)
	e.UpdatedAt = now
	idx[name] = e
	if err := l.writeIndex(idx); err != nil {
		return Skill{}, err
	}
	s, _, err := l.load(name, idx)
	if err != nil {
		return Skill{}, err
	}
	l.publish(name, action)
	return s, nil
}

// Delete removes a skill folder with all its files.
func (l *Library) Delete(ctx context.Context, name string) error {
	if !ValidName(name) {
		return ErrNotFound
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	folder := filepath.Join(l.dir, name)
	if fi, err := os.Lstat(folder); err != nil || !fi.IsDir() {
		return ErrNotFound
	}
	idx, err := l.readIndex()
	if err != nil {
		return err
	}
	if err := os.RemoveAll(folder); err != nil {
		return err
	}
	l.publish(name, "deleted")
	delete(idx, name)
	return l.writeIndex(idx)
}

func (l *Library) publish(name, action string) {
	l.bus.Publish(events.TypeSkillsChanged, map[string]string{"name": name, "action": action})
}

// tokenRE finds $name tokens: a $ at the start or after a character that
// cannot be part of a word, then a name, then no more name characters.
var tokenRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9_$])\$([a-z0-9][a-z0-9-]*)`)

// Tokens returns the distinct $names in text that could be skill names, in
// order. A trailing hyphen is not part of a name ("$pdf-" is "pdf"). Tokens
// followed by a letter, digit or underscore ($pdf_x, $5x is "5x") are taken
// whole; callers keep only names of installed skills.
func Tokens(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range tokenRE.FindAllStringSubmatchIndex(text, -1) {
		name := strings.TrimRight(text[m[2]:m[3]], "-")
		if next := m[3]; next < len(text) {
			c := text[next]
			if c == '_' || (c >= 'A' && c <= 'Z') {
				continue // part of a longer word, e.g. $HOME or $pdf_x
			}
		}
		if !ValidName(name) || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
