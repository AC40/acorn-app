package memory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

type Service struct {
	store *store.Store
	bus   events.Publisher
}

func New(s *store.Store, bus events.Publisher) *Service { return &Service{store: s, bus: bus} }

const (
	MaxLine  = 4000
	attempts = 20
)

type File struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Shared    bool      `json:"shared"`
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updatedAt"`
	InPrompt  bool      `json:"inPrompt"`
}

type FoundFile struct {
	File
	BotID *string `json:"botId"`
}

type author bool

const (
	byBot  author = false
	byUser author = true
)

type listFile struct{ name, heading string }

var (
	notes    = listFile{"notes.md", "# Notes"}
	imported = listFile{"imported.md", "# From another assistant"}
)

func pathOf(f domain.MemoryFile) string {
	if f.BotID == nil {
		return SharedRoot + "/" + f.Path
	}
	return Root + "/" + f.Path
}

func place(path, botID string) (owner *string, name string) {
	if name, shared := strings.CutPrefix(path, SharedRoot+"/"); shared {
		return nil, name
	}
	return &botID, strings.TrimPrefix(path, Root+"/")
}

func (s *Service) Run(ctx context.Context, botID string, c Command, check func(*Edit) error) (*Edit, error) {
	var e *Edit
	err := s.retry(func() error {
		list, err := s.store.MemoryFiles(ctx, botID)
		if err != nil {
			return err
		}
		files, contents := map[string]domain.MemoryFile{}, folder{}
		for _, f := range list {
			files[pathOf(f)], contents[pathOf(f)] = f, f.Content
		}
		if e, err = c.run(contents); err != nil || len(e.changes) == 0 {
			return err
		}
		if err := check(e); err != nil {
			return err
		}
		changes := make([]store.MemoryChange, len(e.changes))
		now := domain.Now()
		for i, c := range e.changes {
			next := domain.MemoryFile{ID: domain.NewID(), CreatedAt: now}
			if was, ok := files[c.from]; ok {
				changes[i].Was, next = &was, was
			}
			if c.to != "" {
				next.BotID, next.Path = place(c.to, botID)
				next.Content, next.UpdatedAt = c.now, now
				changes[i].Now = &next
			}
		}
		return s.save(ctx, byBot, changes...)
	})
	if err != nil {
		return nil, err
	}
	return e, nil
}

func (s *Service) retry(try func() error) error {
	for range attempts {
		if err := try(); !errors.Is(err, store.ErrConflict) {
			return err
		}
	}
	return errors.New("the memory changed at the same moment. Try again")
}

func (s *Service) save(ctx context.Context, by author, changes ...store.MemoryChange) error {
	if err := s.store.ChangeMemoryFiles(ctx, changes); err != nil {
		return err
	}
	var owners []string
	for _, c := range changes {
		for _, f := range []*domain.MemoryFile{c.Was, c.Now} {
			if f != nil && !slices.Contains(owners, domain.Deref(f.BotID)) {
				owners = append(owners, domain.Deref(f.BotID))
			}
		}
	}
	for _, owner := range owners {
		s.bus.Publish(events.TypeMemoryChanged, map[string]*string{"botId": domain.StrPtr(owner)})
		if by == byUser {
			if err := s.store.SetSetting(context.WithoutCancel(ctx), revisionKey(owner), domain.NewID()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) Today(ctx context.Context) time.Time {
	return time.Now().In(usertz.Location(ctx, s.store))
}

func oneLine(text string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "", domain.Invalid("there is nothing to remember")
	}
	if n := utf8.RuneCountInString(text); n > MaxLine {
		return "", domain.Invalid(fmt.Sprintf("the text is too long (%d characters, max %d)", n, MaxLine))
	}
	return text, nil
}

func (s *Service) Teach(ctx context.Context, botID string, texts ...string) (File, error) {
	return s.note(ctx, botID, byUser, texts)
}

func (s *Service) Remember(ctx context.Context, botID, text string) (File, error) {
	return s.note(ctx, botID, byBot, []string{text})
}

func (s *Service) note(ctx context.Context, botID string, by author, texts []string) (File, error) {
	lines := make([]string, len(texts))
	for i, t := range texts {
		var err error
		if lines[i], err = oneLine(t); err != nil {
			return File{}, err
		}
	}
	return s.addLines(ctx, botID, notes, by, lines)
}

func (s *Service) addLines(ctx context.Context, botID string, in listFile, by author, lines []string) (File, error) {
	var now domain.MemoryFile
	err := s.retry(func() error {
		list, err := s.store.MemoryFiles(ctx, botID)
		if err != nil {
			return err
		}
		var was *domain.MemoryFile
		now = domain.MemoryFile{ID: domain.NewID(), BotID: domain.StrPtr(botID), Path: in.name, Content: in.heading + "\n\n", CreatedAt: domain.Now()}
		if i := slices.IndexFunc(list, func(f domain.MemoryFile) bool { return domain.Deref(f.BotID) == botID && f.Path == in.name }); i >= 0 {
			was, now = &list[i], list[i]
			if now.Content != "" && !strings.HasSuffix(now.Content, "\n") {
				now.Content += "\n"
			}
		}
		now.Content += "- " + strings.Join(lines, "\n- ") + "\n"
		now.UpdatedAt = domain.Now()
		if err := holds(now); err != nil {
			return err
		}
		return s.save(ctx, by, store.MemoryChange{Was: was, Now: &now})
	})
	if err != nil {
		return File{}, err
	}
	return s.shown(ctx, now)
}

func holds(f domain.MemoryFile) error {
	if n := utf8.RuneCountInString(f.Content); n > MaxFile {
		return domain.Invalid(fmt.Sprintf("%s would hold %d characters, and a memory file holds at most %d", f.Path, n, MaxFile))
	}
	return nil
}

func (s *Service) UserWrites(ctx context.Context, id, content string) (File, error) {
	var now domain.MemoryFile
	err := s.retry(func() error {
		was, err := s.store.MemoryFile(ctx, id)
		if err != nil {
			return err
		}
		if now = was; was.Content == content {
			return nil
		}
		now.Content, now.UpdatedAt = content, domain.Now()
		if utf8.RuneCountInString(content) > utf8.RuneCountInString(was.Content) {
			if err := holds(now); err != nil {
				return err
			}
		}
		return s.save(ctx, byUser, store.MemoryChange{Was: &was, Now: &now})
	})
	if err != nil {
		return File{}, err
	}
	return s.shown(ctx, now)
}

func (s *Service) UserDeletes(ctx context.Context, id string) error {
	return s.retry(func() error {
		was, err := s.store.MemoryFile(ctx, id)
		if err != nil {
			return err
		}
		return s.save(ctx, byUser, store.MemoryChange{Was: &was})
	})
}

func (s *Service) shown(ctx context.Context, f domain.MemoryFile) (File, error) {
	in, err := s.Folder(ctx, domain.Deref(f.BotID))
	if err != nil {
		return File{}, err
	}
	i := slices.IndexFunc(in.Files, func(x File) bool { return x.ID == f.ID })
	if i < 0 {
		return File{}, store.ErrNotFound
	}
	return in.Files[i], nil
}

func (s *Service) Search(ctx context.Context, query string, limit int) (found []FoundFile, more bool, err error) {
	found = []FoundFile{}
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return found, false, nil
	}
	all, err := s.store.MemoryFilesOfAllBots(ctx)
	if err != nil {
		return nil, false, err
	}
	of := map[string][]domain.MemoryFile{}
	for _, f := range all {
		of[domain.Deref(f.BotID)] = append(of[domain.Deref(f.BotID)], f)
	}
	fitting := map[string]map[string]string{}
	for _, f := range all {
		text := strings.ToLower(f.Path + "\n" + f.Content)
		if slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			continue
		}
		if len(found) == limit {
			return found, true, nil
		}
		owner := domain.Deref(f.BotID)
		if fitting[owner] == nil {
			beside := of[""]
			if owner != "" {
				beside = slices.Concat(of[owner], of[""])
			}
			fitting[owner], _ = fit(beside)
		}
		found = append(found, FoundFile{File: fileOf(f, fitting[owner]), BotID: f.BotID})
	}
	return found, false, nil
}

func (s *Service) Lines(ctx context.Context, botID, query string, limit int) ([]string, error) {
	files, err := s.store.MemoryFiles(ctx, botID)
	if err != nil {
		return nil, err
	}
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !wordRune(r) })
	type hit struct {
		line string
		n    int
	}
	var hits []hit
	for _, f := range files {
		for _, line := range strings.Split(f.Content, "\n") {
			low, n := strings.ToLower(line), 0
			for _, w := range words {
				if utf8.RuneCountInString(w) > 2 && strings.Contains(low, w) {
					n++
				}
			}
			if n > 0 && !isHeading(line) {
				hits = append(hits, hit{strings.TrimSpace(line), n})
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(b.n, a.n) })
	out := make([]string, 0, limit)
	for _, h := range hits[:min(limit, len(hits))] {
		out = append(out, h.line)
	}
	return out, nil
}
