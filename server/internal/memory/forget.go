package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/store"
)

const (
	maxForgetWords = 20
	commonMessages = 40
	commonNotes    = 12
)

type Forget struct {
	BotID  string
	Words  []string
	Items  []string
	TurnID string
	Sure   bool
}

type Forgot struct {
	Notes    []domain.Memory
	Work     int
	Summary  int
	Messages int
	Others   []string
	Near     []domain.Item
	clean    words
	whole    []string
}

func (f Forgot) Clean(s string) (string, bool) {
	s, ok := f.clean.clean(s)
	for _, x := range f.whole {
		for _, form := range []string{x, jsonForm(x)} {
			if strings.Contains(s, form) {
				s, ok = strings.ReplaceAll(s, form, Gone), true
			}
		}
	}
	return s, ok
}

func jsonForm(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	q := strings.TrimSpace(b.String())
	return q[1 : len(q)-1]
}

const wholeSentence = 20

var ErrTooCommon = errors.New("too common")

var ErrWords = errors.New("say what to forget")

func (s *Service) ForgetEverywhere(ctx context.Context, in Forget) (Forgot, error) {
	var list []string
	for _, w := range in.Words {
		w = strings.TrimFunc(w, func(r rune) bool { return !wordRune(r) })
		n := 0
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				n++
			}
		}
		if n < 3 {
			return Forgot{}, fmt.Errorf("%w: %q is too short; give the whole value, or a few words around it", ErrWords, w)
		}
		list = append(list, w)
	}
	if len(list) == 0 && len(in.Items) == 0 {
		return Forgot{}, fmt.Errorf("%w: words, or the messages that are only about it", ErrWords)
	}
	if len(list) > maxForgetWords {
		return Forgot{}, fmt.Errorf("%w: at most %d at a time", ErrWords, maxForgetWords)
	}
	bot, err := s.store.Bot(ctx, in.BotID)
	if err != nil {
		return Forgot{}, err
	}
	w := newWords(list)
	out := Forgot{clean: w}
	rule := store.Forgotten{ID: domain.NewID(), BotID: in.BotID, Words: list, Items: in.Items, TurnID: in.TurnID, At: domain.Now()}
	h := hiddenOf([]store.Forgotten{rule})
	if err := s.store.EachMessage(ctx, bot.ThreadID, func(it domain.Item) bool {
		if _, ok := h.Look(it); ok && it.Kind != domain.KindToolCall && (in.TurnID == "" || domain.Deref(it.TurnID) != in.TurnID) {
			out.Messages++
		}
		return true
	}); err != nil {
		return out, err
	}
	if !in.Sure {
		notes := 0
		all, err := s.store.Memories(ctx, store.MemoryFilter{BotID: in.BotID, IncludeShared: true, Limit: 5000})
		if err != nil {
			return out, err
		}
		for _, m := range all {
			if w.has(m.Content) {
				notes++
			}
		}
		if out.Messages > commonMessages || notes > commonNotes {
			return out, fmt.Errorf("%w: these words are in %d messages and %d notes, so they would take much else along", ErrTooCommon, out.Messages, notes)
		}
	}
	for _, id := range in.Items {
		it, err := s.store.Item(ctx, id)
		if err != nil {
			return out, err
		}
		for _, x := range sentences(domain.Deref(it.Text)) {
			if x = strings.TrimSpace(x); len([]rune(x)) >= wholeSentence {
				out.whole = append(out.whole, x)
			}
		}
	}
	slices.SortFunc(out.whole, func(a, b string) int { return len(b) - len(a) })
	if err := s.store.AddForgotten(ctx, rule); err != nil {
		return out, err
	}
	changed, err := s.store.Wipe(ctx, in.BotID, out.Clean)
	if err != nil {
		return out, err
	}
	out.Work, out.Summary = len(changed["work"]), len(changed["summary"])
	for _, id := range changed["memory"] {
		m, err := s.store.Memory(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return out, err
		}
		out.Notes = append(out.Notes, m)
	}
	for _, id := range changed["summary"] {
		it, err := s.store.Item(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return out, err
		}
		_ = s.writer.Update(ctx, &it)
	}
	if out.Near, err = s.near(ctx, bot, list, in.TurnID); err != nil {
		return out, err
	}
	out.Others, err = s.store.OthersRemember(ctx, in.BotID, w.has)
	return out, err
}

func (s *Service) near(ctx context.Context, bot domain.Bot, list []string, turnID string) ([]domain.Item, error) {
	single := map[string]words{}
	for _, phrase := range list {
		parts := strings.Fields(phrase)
		for _, p := range parts {
			p = strings.ToLower(strings.TrimFunc(p, func(r rune) bool { return !wordRune(r) }))
			if len(parts) > 1 && len([]rune(p)) >= 4 {
				single[p] = newWords([]string{p})
			}
		}
	}
	if len(single) == 0 {
		return nil, nil
	}
	h, err := s.Hidden(ctx, bot.ID)
	if err != nil {
		return nil, err
	}
	found := map[string][]domain.Item{}
	err = s.store.EachMessage(ctx, bot.ThreadID, func(it domain.Item) bool {
		if it.Kind == domain.KindToolCall || turnID != "" && domain.Deref(it.TurnID) == turnID {
			return true
		}
		it = h.Item(it)
		for p, w := range single {
			if len(found[p]) <= nearMost && w.has(domain.Deref(it.Text)) {
				found[p] = append(found[p], it)
			}
		}
		return true
	})
	var out []domain.Item
	for _, l := range found {
		for _, it := range l {
			if len(l) <= nearMost && !slices.ContainsFunc(out, func(o domain.Item) bool { return o.ID == it.ID }) {
				out = append(out, it)
			}
		}
	}
	slices.SortFunc(out, func(a, b domain.Item) int { return int(b.Seq - a.Seq) })
	return out[:min(len(out), 2*nearMost)], err
}

const nearMost = 4

func (s *Service) Has(list []string, text string) bool { return newWords(list).has(text) }

func (s *Service) Hidden(ctx context.Context, botID string) (Hidden, error) {
	l, err := s.store.ForgottenBy(ctx, botID)
	if err != nil {
		return Hidden{hideAll: true}, err
	}
	return hiddenOf(l), nil
}

func UserWrote(it domain.Item) bool {
	var d domain.UserMessageData
	if len(it.Data) > 0 && json.Unmarshal(it.Data, &d) != nil {
		return false
	}
	return it.Kind == domain.KindUserMessage && it.Author.Type == domain.AuthorUser &&
		!d.Prepared && d.Others == "" && (d.Source == nil || d.Source.Kind != domain.SourceEmail)
}

func (s *Service) StillForgotten(ctx context.Context, botID, text string) (string, error) {
	h, err := s.Hidden(ctx, botID)
	if err != nil {
		return "", err
	}
	h.rules = slices.DeleteFunc(h.rules, func(r hiddenRule) bool { return !r.has(text) })
	if len(h.rules) == 0 {
		return text, nil
	}
	bot, err := s.store.Bot(ctx, botID)
	if err != nil {
		return "", err
	}
	said, err := s.store.ItemsByKind(ctx, bot.ThreadID, []domain.ItemKind{domain.KindUserMessage}, 0, 50)
	if err != nil {
		return "", err
	}
	for _, r := range h.rules {
		again := slices.ContainsFunc(said, func(it domain.Item) bool {
			return it.CreatedAt.After(r.at) && UserWrote(it) && r.has(domain.Deref(it.Text))
		})
		if !again {
			text, _ = r.clean(text)
		}
	}
	return text, nil
}
