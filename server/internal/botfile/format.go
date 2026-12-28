// Package botfile writes a bot into a file that can be given away, and reads
// such a file. The file holds what the bot is: its texts, its look, its
// routines, the skills and pages the user chose, and the names of what it
// needs. It never holds chats, memories, sign-ins or the values of secrets.
//
// A file from somebody else is treated as from a stranger: the user sees
// everything in it first, it cannot loosen the approvals, and it gets no
// ability, connection or secret that the user did not turn on.
package botfile

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/pages"
	"acorn/internal/skills"
)

// Ending is the ending of a bot file: a zip with bot.json, the folders of
// skills in skills/, and pages in pages/.
const Ending = ".acornbot"

const (
	formatName   = "acornbot"
	version      = 1
	manifestName = "bot.json"
	skillsFolder = "skills"
	pagesFolder  = "pages/"

	maxManifest = 2 << 20
	maxRoutines = 50
	maxNames    = 100
	maxPages    = 20 << 20 // all pages together
)

// ErrInvalid wraps problems with a file or a choice; the text is for people.
var ErrInvalid = errors.New("invalid bot file")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// manifest is bot.json. Its types are its own, so that a change of the API
// does not change files that are out there.
type manifest struct {
	Format      string       `json:"format"`
	Version     int          `json:"version"`
	Bot         botPart      `json:"bot"`
	Routines    []routine    `json:"routines,omitempty"`
	Connections []string     `json:"connections,omitempty"` // names
	Secrets     []string     `json:"secrets,omitempty"`     // names
	Pages       []pageHeader `json:"pages,omitempty"`
}

type botPart struct {
	Name         string `json:"name"`
	Role         string `json:"role,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	Avatar       avatar `json:"avatar"`
	// Brain is a wish: whoever imports the bot chooses with their own sign-ins.
	Brain       *domain.Brain `json:"brain,omitempty"`
	Approvals   domain.Preset `json:"approvals"`
	Permissions permissions   `json:"permissions"`
}

type avatar struct {
	Emoji  string   `json:"emoji,omitempty"`
	Colors []string `json:"colors,omitempty"`
	Seed   int64    `json:"seed,omitempty"`
	Shape  string   `json:"shape,omitempty"`
	// The user's own shape, and a picture.
	Figure  *domain.AvatarFigure `json:"figure,omitempty"`
	Picture string               `json:"picture,omitempty"`
}

type permissions struct {
	ManageBots  bool `json:"manageBots,omitempty"`
	UseComputer bool `json:"useComputer,omitempty"`
	Shell       bool `json:"shell,omitempty"`
	Network     bool `json:"network,omitempty"`
	MessageBots bool `json:"messageBots,omitempty"`
	// Sites are the only websites the bot opens; missing = it has no list.
	Sites []string `json:"sites,omitzero"`
}

type routine struct {
	Name     string    `json:"name"`
	Prompt   string    `json:"prompt"`
	Triggers []trigger `json:"triggers,omitempty"`
	Notify   string    `json:"notify,omitempty"`
	Missed   string    `json:"missed,omitempty"`
	Beside   bool      `json:"beside,omitempty"`
	MaxRuns  int       `json:"maxRuns,omitempty"`
	Remember *bool     `json:"remember,omitempty"`
}

// trigger holds only what means something on another server: no accounts,
// no connections, no keys.
type trigger struct {
	Type     domain.TriggerType `json:"type"`
	Schedule *domain.Schedule   `json:"schedule,omitempty"`
	Watch    *watch             `json:"watch,omitempty"`
}

type watch struct {
	Kind         string `json:"kind"` // url | command | file
	URL          string `json:"url,omitempty"`
	Selector     string `json:"selector,omitempty"`
	Contains     string `json:"contains,omitempty"`
	Command      string `json:"command,omitempty"`
	Path         string `json:"path,omitempty"`
	EverySeconds int64  `json:"everySeconds,omitempty"`
}

type pageHeader struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Format string `json:"format"`
}

func (p pageHeader) file() string {
	if p.Format == domain.PageHTML {
		return pagesFolder + p.Name + ".html"
	}
	return pagesFolder + p.Name + ".md"
}

// contents is a whole file.
type contents struct {
	manifest
	texts  map[string]string // page name → content
	skills []skills.Bundle   // to write
	found  *skills.Found     // as read

	// What only a bot from elsewhere brings (sources.go).
	from     Source
	memories []string // what it knew there
	notes    []string // sentences about what could not come along
}

// encode writes the file.
func encode(c contents) ([]byte, error) {
	c.Format, c.Version = formatName, version
	head, err := json.MarshalIndent(c.manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name string, data []byte, mode fs.FileMode) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, werr := z.CreateHeader(h)
		if werr == nil {
			_, werr = w.Write(data)
		}
		err = errors.Join(err, werr)
	}
	add(manifestName, head, 0o644)
	for _, p := range c.Pages {
		add(p.file(), []byte(c.texts[p.Name]), 0o644)
	}
	for _, s := range c.skills {
		for _, f := range s.Files {
			mode := fs.FileMode(0o644)
			if f.Executable {
				mode = 0o755
			}
			add(skillsFolder+"/"+s.Name+"/"+f.Path, f.Data, mode)
		}
	}
	if err = errors.Join(err, z.Close()); err != nil {
		return nil, err
	}
	if buf.Len() > skills.MaxArchive {
		return nil, invalid("the file would be larger than %d MB: choose fewer skills or pages", skills.MaxArchive>>20)
	}
	return buf.Bytes(), nil
}

// decode reads a file of somebody else. Nothing is written to the disk, only
// the names it knows are read, and none further than its limit.
func decode(ctx context.Context, data []byte) (contents, error) {
	var c contents
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return c, invalid("this is not a bot file")
	}
	// Not z.Open: a second file of the same name must not hide the first.
	at := func(name string) int {
		return slices.IndexFunc(z.File, func(f *zip.File) bool { return f.Name == name })
	}
	read := func(name string, most int64) ([]byte, error) {
		i := at(name)
		if i < 0 {
			return nil, invalid("%s is missing in the file", name)
		}
		r, err := z.File[i].Open()
		if err != nil {
			return nil, invalid("%s in the file cannot be read", name)
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, most+1))
		if err != nil {
			return nil, invalid("%s in the file is damaged", name)
		}
		if int64(len(b)) > most {
			return nil, invalid("%s in the file is too large", name)
		}
		return b, nil
	}
	if at(manifestName) < 0 {
		return c, invalid("this is not a bot file")
	}
	head, err := read(manifestName, maxManifest)
	if err != nil {
		return c, err
	}
	var kind struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(head, &kind) != nil || kind.Format != formatName || kind.Version < 1 {
		return c, invalid("this is not a bot file")
	}
	if kind.Version > version {
		return c, invalid("this file was made by a newer Acorn: update the server first")
	}
	if err := json.Unmarshal(head, &c.manifest); err != nil {
		return c, invalid("%s in the file is damaged", manifestName)
	}
	if len(c.Routines) > maxRoutines || len(c.Pages) > pages.MaxPerBot || len(c.Connections) > maxNames || len(c.Secrets) > maxNames {
		return c, invalid("there is too much in this file")
	}
	c.texts = map[string]string{}
	total := 0
	for _, p := range c.Pages {
		if !pages.ValidName(p.Name) {
			return c, invalid("a page in the file has a name that is not valid")
		}
		b, err := read(p.file(), pages.MaxContent)
		if err != nil {
			return c, err
		}
		if total += len(b); total > maxPages {
			return c, invalid("the pages in the file are too large")
		}
		if !utf8.Valid(b) {
			return c, invalid("the page %q is not text", p.Name)
		}
		c.texts[p.Name] = string(b)
	}
	if slices.ContainsFunc(z.File, func(f *zip.File) bool { return strings.HasPrefix(f.Name, skillsFolder+"/") }) {
		found, err := skills.FromZipFolder(ctx, data, skillsFolder)
		if err != nil {
			return c, invalid("%s", skills.Reason(err))
		}
		c.found = &found
	}
	return c, nil
}
