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

type heldImports struct {
	mu sync.Mutex
	by map[string]*Import
}

type Import struct {
	ID       string        `json:"id"`
	Origin   *Origin       `json:"origin,omitempty"`
	Skills   []ImportSkill `json:"skills"`
	Problems []Problem     `json:"problems"`

	bundles map[string]Bundle
}

type ImportSkill struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Folder      string   `json:"folder"`
	Files       []File   `json:"files"`
	LeftOut     []string `json:"leftOut"`
	Installed   bool     `json:"installed"`
	Same        bool     `json:"same"`
	Edited      bool     `json:"edited"`
}

func (l *Library) Offer(_ context.Context, f Found) (Import, error) {
	in, err := l.look(f)
	if err != nil {
		return Import{}, err
	}
	l.open.Put(in.ID, in)
	return *in, nil
}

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

func (l *Library) Forget(id string) { l.open.Drop(id) }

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

func shown(text string) string { return approvals.Visible(plain(text)) }

func plain(text string) string {
	return strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
}

func (f File) Hides() bool { return f.IsText() && shown(string(f.Data)) != plain(string(f.Data)) }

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
	named := old != nil && slices.ContainsFunc(old.Skipped, func(f File) bool { return f.Path == name })
	if now == nil && was == nil && !named {
		return FileText{}, ErrNotFound
	}
	return FileText{Text: text(now), Before: text(was)}, nil
}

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
		s, err := l.installLocked(in.bundles[n], in.Origin)
		if err != nil {
			return out, err
		}
		out = append(out, s)
	}
	l.Forget(id)
	return out, nil
}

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
		if n := slices.IndexFunc(f.Problems, func(p Problem) bool { return path.Base(p.Folder) == name }); n >= 0 {
			return Import{}, invalid("the skill at its address cannot be installed: %s", f.Problems[n].Reason)
		}
		return Import{}, invalid("the skill is no longer at its address")
	}
	f.Skills, f.Problems = f.Skills[i:i+1], nil
	return l.Offer(ctx, f)
}
