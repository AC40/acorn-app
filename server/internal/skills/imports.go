package skills

import (
	"context"
	"path"
	"slices"
	"strings"
	"sync"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// An import has two steps: the user looks at what a source holds, then
// installs some of it. The server keeps the files in between, so that exactly
// what was shown is installed.

// heldImports are open for as long as somebody else says.
type heldImports struct {
	mu sync.Mutex
	by map[string]*Import
}

// Import is what a source holds, for the user to look at.
type Import struct {
	ID     string  `json:"id"`
	Origin *Origin `json:"origin,omitempty"` // without a hash; nil for a file
	// Skills that can be installed, by name.
	Skills   []ImportSkill `json:"skills"`
	Problems []Problem     `json:"problems"`

	bundles map[string]Bundle
}

// ImportSkill is one skill of an import.
type ImportSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Folder      string `json:"folder"`
	Files       []File `json:"files"`
	// LeftOut are links that lead out of the folder; they are not installed.
	LeftOut []string `json:"leftOut"`
	// Installed: there is a skill of this name. The files then say what is
	// different, and removed ones are in the list.
	Installed bool `json:"installed"`
	// Same: it is installed exactly like this.
	Same bool `json:"same"`
	// Edited: the installed skill was changed here since it was imported.
	Edited bool `json:"edited"`
}

// Offer keeps what a source holds and compares it with the library.
func (l *Library) Offer(_ context.Context, f Found) (Import, error) {
	in, err := l.look(f)
	if err != nil {
		return Import{}, err
	}
	l.open.Put(in.ID, in)
	return *in, nil
}

// Hold is Offer for skills that came with something else: they stay open
// until Release.
func (l *Library) Hold(f Found) (Import, error) {
	in, err := l.look(f)
	if err != nil {
		return Import{}, err
	}
	l.held.mu.Lock()
	defer l.held.mu.Unlock()
	l.held.by[in.ID] = in
	return *in, nil
}

// Release closes what Hold opened.
func (l *Library) Release(id string) {
	l.held.mu.Lock()
	defer l.held.mu.Unlock()
	delete(l.held.by, id)
}

func (l *Library) look(f Found) (*Import, error) {
	in := &Import{ID: domain.NewID(), Origin: f.Origin, Problems: domain.NonNil(f.Problems), Skills: []ImportSkill{}, bundles: map[string]Bundle{}}
	idx, err := l.readIndex()
	if err != nil {
		return nil, err
	}
	for _, s := range f.Skills {
		o := ImportSkill{Name: s.Name, Description: shown(s.Description), Folder: s.Folder, Files: slices.Clone(s.Files), LeftOut: domain.NonNil(s.LeftOut)}
		old, err := l.installed(s.Name)
		if err != nil {
			return nil, err
		}
		if old != nil {
			o.Installed, o.Same = true, old.Hash() == s.Hash()
			from := idx[s.Name].Origin
			o.Edited = !o.Same && from != nil && from.Hash != old.Hash()
			compare(&o, *old)
		}
		in.Skills = append(in.Skills, o)
		in.bundles[s.Name] = s.Bundle
	}
	return in, nil
}

// compare says what an install changes. What goes with the old folder is in
// the list too, also what no import could bring back.
func compare(o *ImportSkill, old Bundle) {
	for i, f := range o.Files {
		switch was := old.File(f.Path); {
		case was == nil:
			o.Files[i].Change = FileAdded
		case string(was.Data) != string(f.Data) || was.Executable != f.Executable:
			o.Files[i].Change = FileChanged
		}
	}
	for _, f := range slices.Concat(old.Files, old.Skipped) {
		if !slices.ContainsFunc(o.Files, func(n File) bool { return n.Path == f.Path }) {
			f.Change = FileRemoved
			o.Files = append(o.Files, f)
		}
	}
}

func (l *Library) offered(id string) (*Import, error) {
	if in, open := l.open.Get(id); open {
		return in, nil
	}
	l.held.mu.Lock()
	defer l.held.mu.Unlock()
	if in := l.held.by[id]; in != nil {
		return in, nil
	}
	return nil, ErrNoImport
}

// Forget drops an import that the user does not want.
func (l *Library) Forget(id string) { l.open.Drop(id) }

// FileText is the text of a file, and of the installed one it would replace.
// nil: there is none, or it is no text.
type FileText struct {
	Text   *string `json:"text"`
	Before *string `json:"before"`
}

func text(f *File) *string {
	if f == nil || !f.Text {
		return nil
	}
	return domain.Ptr(shown(string(f.Data)))
}

// shown is a text as a person must see it before they say yes to it: with
// what hides in it written out. The file itself stays as it is.
func shown(text string) string { return approvals.Visible(plain(text)) }

// plain is a text without the marks of Windows, which mean nothing.
func plain(text string) string {
	return strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
}

// Hides says whether a text has characters in it that do not show.
func (f File) Hides() bool { return f.IsText() && shown(string(f.Data)) != plain(string(f.Data)) }

// ImportFile returns one file of an import.
func (l *Library) ImportFile(_ context.Context, id, skill, name string) (FileText, error) {
	in, err := l.offered(id)
	if err != nil {
		return FileText{}, err
	}
	b, ok := in.bundles[skill]
	if !ok {
		return FileText{}, ErrNotFound
	}
	now, was := b.File(name), (*File)(nil)
	old, err := l.installed(skill)
	if err != nil {
		return FileText{}, err
	}
	if old != nil {
		was = old.File(name)
	}
	// What was left out of old has no text to show, but it is there.
	named := old != nil && slices.ContainsFunc(old.Skipped, func(f File) bool { return f.Path == name })
	if now == nil && was == nil && !named {
		return FileText{}, ErrNotFound
	}
	return FileText{Text: text(now), Before: text(was)}, nil
}

// ReadFile returns one file of an installed skill.
func (l *Library) ReadFile(ctx context.Context, skill, name string) (FileText, error) {
	b, err := l.Bundle(ctx, skill)
	if err != nil {
		return FileText{}, err
	}
	f := b.File(name)
	if f == nil {
		return FileText{}, ErrNotFound
	}
	return FileText{Text: text(f)}, nil
}

// CanInstall says why InstallImport would refuse; nil when it would not.
func (l *Library) CanInstall(id string, names, replace []string) error {
	in, err := l.offered(id)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return invalid("choose a skill")
	}
	for _, n := range names {
		if _, ok := in.bundles[n]; !ok {
			return ErrNotFound
		}
		taken, err := l.taken(n)
		if err != nil {
			return err
		}
		if taken && !slices.Contains(replace, n) {
			return ErrExists
		}
	}
	return nil
}

// InstallImport installs skills of an import. Those that are installed
// already must be named in replace too; nothing is written when one is not.
func (l *Library) InstallImport(_ context.Context, id string, names, replace []string) ([]Skill, error) {
	in, err := l.offered(id)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.CanInstall(id, names, replace); err != nil {
		return nil, err
	}
	out := []Skill{}
	for i, n := range names {
		if slices.Contains(names[:i], n) {
			continue
		}
		s, err := l.install(in.bundles[n], in.Origin)
		if err != nil {
			return out, err
		}
		out = append(out, s)
	}
	l.Forget(id)
	return out, nil
}

// CheckUpdate fetches a skill again from where it came from. The import holds
// this skill alone; Same says that nothing is new.
func (l *Library) CheckUpdate(ctx context.Context, name string) (Import, error) {
	s, err := l.Get(ctx, name)
	if err != nil {
		return Import{}, err
	}
	if s.Origin == nil || s.Origin.URL == "" {
		return Import{}, invalid("this skill did not come from an address, so there is nothing to compare it with")
	}
	f, err := l.FromAddress(ctx, s.Origin.URL)
	if err != nil {
		return Import{}, err
	}
	i := slices.IndexFunc(f.Skills, func(x FoundSkill) bool { return x.Name == name })
	if i < 0 {
		// Most folders have the name of their skill.
		if n := slices.IndexFunc(f.Problems, func(p Problem) bool { return path.Base(p.Folder) == name }); n >= 0 {
			return Import{}, invalid("the skill at its address cannot be installed: %s", f.Problems[n].Reason)
		}
		return Import{}, invalid("the skill is no longer at its address")
	}
	f.Skills, f.Problems = f.Skills[i:i+1], nil
	return l.Offer(ctx, f)
}
