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

// "Forget this": the user wants something to be gone, and not only the note
// that says it. What Acorn and the bot wrote for the bot (memory, open work,
// summaries, reports) loses the words for good. The messages of the chat are
// the user's: they stay, and the bot no longer sees the words in them
// (words.go). Files and the running session are the work of the caller.

// Limits of one "forget this".
const (
	maxForgetWords = 20
	// A word in more places than this is too common to be the thing.
	commonMessages = 40
	commonNotes    = 12
)

// Forget is what the user wants to be gone.
type Forget struct {
	BotID  string
	Words  []string
	Items  []string // messages (ids) of the bot's chat to hide as a whole
	TurnID string
	Sure   bool // the user means it, however many places there are
}

// Forgot says what has happened, without the words.
type Forgot struct {
	Notes    []domain.Memory // the memories that were changed, as they are now
	Work     int
	Summary  int
	Messages int      // in the chat, for the user alone from now on
	Others   []string // handles of bots whose own memory has it too
	// Near are messages in which a rare word of a phrase still stands by itself.
	Near  []domain.Item
	clean words
	whole []string // the sentences of the messages that are hidden as a whole
}

// Clean takes the words out of a text that somebody else keeps, a file.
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

// jsonForm is a text as it stands inside a JSON string.
func jsonForm(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	q := strings.TrimSpace(b.String())
	return q[1 : len(q)-1]
}

// wholeSentence is how long a sentence must be to be taken out wherever it
// stands: "Yes, please." is not it.
const wholeSentence = 20

// ErrTooCommon: the words are in so many places that they cannot be meant.
var ErrTooCommon = errors.New("too common")

// ErrWords: what to forget is not said in a way that can be used.
var ErrWords = errors.New("say what to forget")

// ForgetEverywhere removes something from all that a bot can read.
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
	// The rule first: when something below fails, the bot does not see it all the same.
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
			continue // in the bin
		}
		if err != nil {
			return out, err
		}
		out.Notes = append(out.Notes, m)
	}
	for _, id := range changed["summary"] {
		it, err := s.store.Item(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted since then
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

// A phrase can miss other words for the same thing: "it is a girl" leaves "the
// secret: girl, and the name". near finds the words of the phrases that are
// rare in the chat and still in it, newest first.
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

// nearMost: a word in more messages than this is an ordinary one.
const nearMost = 4

// Has says whether a text holds one of the words.
func (s *Service) Has(list []string, text string) bool { return newWords(list).has(text) }

// Hidden returns what a bot was told to forget. When that cannot be read, the
// caller gets the error and must show nothing.
func (s *Service) Hidden(ctx context.Context, botID string) (Hidden, error) {
	l, err := s.store.ForgottenBy(ctx, botID)
	return hiddenOf(l), err
}

// UserWrote says whether a message holds the user's own words. A mail that came
// into the chat is not that, and neither is a text that they passed on with a
// button.
func UserWrote(it domain.Item) bool {
	var d domain.UserMessageData
	if len(it.Data) > 0 && json.Unmarshal(it.Data, &d) != nil {
		return false
	}
	return it.Kind == domain.KindUserMessage && it.Author.Type == domain.AuthorUser &&
		!d.Prepared && d.Others == "" && (d.Source == nil || d.Source.Kind != domain.SourceEmail)
}

// StillForgotten takes out of a new note what the user wanted forgotten:
// an old mail must not bring it back. What the user has written again since
// then stays.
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
