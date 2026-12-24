package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"acorn/internal/domain"
)

// SearchFilter narrows a message search.
type SearchFilter struct {
	BotID     string   // "" = all live bots
	GroupID   string   // "" = all; else only this group's thread
	Kinds     []string // empty = every searchable kind
	BeforeSeq int64    // only items with seq < BeforeSeq (with BotID)
	Limit     int      // default 20, at most 200
	// Newest orders by time (newest first) instead of by relevance; find
	// in a thread uses it.
	Newest bool
	Now    time.Time // for the recency boost; zero = now
}

// SearchKinds are the item kinds that message search finds.
func SearchKinds() []string { return append([]string(nil), searchKinds...) }

// Snippet markers inside the FTS5 snippet; they never occur in item text
// that the user can type.
const (
	markOpen  = "\x01"
	markClose = "\x02"
)

// SearchItems runs a full-text search over messages, routine prompts and
// tool-call titles. Results are best first: bm25, made stronger for newer
// items (an item from today counts about twice as much as a very old one)
// and weaker for tool-call titles. It also reports whether there are more.
func (s *Store) SearchItems(ctx context.Context, query string, f SearchFilter) ([]domain.SearchHit, bool, error) {
	q := MessageQuery(query)
	if q == "" {
		return []domain.SearchHit{}, false, nil
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	now := f.Now
	if now.IsZero() {
		now = time.Now()
	}
	conds := []string{"items_fts MATCH ?"}
	args := []any{q}
	switch {
	case f.BotID != "":
		conds = append(conds, "b.id = ?")
		args = append(args, f.BotID)
	case f.GroupID != "":
		conds = append(conds, "g.id = ?")
		args = append(args, f.GroupID)
	default:
		conds = append(conds, "(b.id IS NOT NULL OR g.id IS NOT NULL)")
	}
	if (f.BotID != "" || f.GroupID != "") && f.BeforeSeq > 0 {
		conds = append(conds, "i.seq < ?")
		args = append(args, f.BeforeSeq)
	}
	if len(f.Kinds) > 0 {
		ph := make([]string, len(f.Kinds))
		for i, k := range f.Kinds {
			ph[i] = "?"
			args = append(args, k)
		}
		conds = append(conds, "i.kind IN ("+strings.Join(ph, ",")+")")
	}
	order := `bm25(items_fts) * (1.0 + 1.0 / (1.0 + MAX(0, ? - i.created_at) / 604800000.0))
		* (CASE WHEN i.kind = 'tool_call' THEN 0.6 ELSE 1.0 END), i.created_at DESC, i.seq DESC`
	if f.Newest {
		order = `i.created_at DESC, i.seq DESC`
	} else {
		args = append(args, ms(now))
	}
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(b.id, json_extract(i.author, '$.id'), ''), g.id, g.name,
		i.id, i.thread_id, i.seq, i.kind, i.author, i.created_at,
		snippet(items_fts, 0, char(1), char(2), '…', 24)
		FROM items_fts JOIN items i ON i.rowid = items_fts.rowid
		LEFT JOIN bots b ON b.thread_id = i.thread_id AND b.deleted_at IS NULL
		LEFT JOIN groups g ON g.thread_id = i.thread_id AND g.deleted_at IS NULL
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY `+order+` LIMIT ?`, args...)
	if err != nil {
		if strings.Contains(err.Error(), "fts5") {
			return []domain.SearchHit{}, false, nil // a query FTS5 cannot read finds nothing
		}
		return nil, false, err
	}
	defer rows.Close()
	out := []domain.SearchHit{}
	for rows.Next() {
		var h domain.SearchHit
		var author, snippet string
		var created int64
		var gid, gname sql.NullString
		if err := rows.Scan(&h.BotID, &gid, &gname, &h.ItemID, &h.ThreadID, &h.Seq, &h.Kind, &author, &created, &snippet); err != nil {
			return nil, false, err
		}
		_ = fromJSON(author, &h.Author)
		h.CreatedAt = fromMs(created)
		h.GroupID, h.GroupName = strFromNull(gid), strFromNull(gname)
		h.Snippet, h.Ranges = parseSnippet(snippet)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

// parseSnippet removes the match markers and returns the plain snippet
// (on one line) with the marked ranges in UTF-16 code units, as Swift's
// NSRange and String.Index(utf16Offset:) count them.
func parseSnippet(s string) (string, []domain.TextRange) {
	var b strings.Builder
	var ranges []domain.TextRange
	pos, start := 0, -1
	space := false
	for _, r := range s {
		switch {
		case string(r) == markOpen:
			start = pos
			continue
		case string(r) == markClose:
			if start >= 0 && pos > start {
				ranges = append(ranges, domain.TextRange{Start: start, Length: pos - start})
			}
			start = -1
			continue
		case unicode.IsSpace(r):
			if space || pos == 0 {
				continue
			}
			space = true
			r = ' '
		default:
			space = false
		}
		b.WriteRune(r)
		pos += len(utf16.Encode([]rune{r}))
	}
	text := b.String()
	if trimmed := strings.TrimRight(text, " "); len(trimmed) != len(text) {
		text = trimmed
	}
	if ranges == nil {
		ranges = []domain.TextRange{}
	}
	return text, ranges
}

// MessageQuery turns what the user typed into an FTS5 query: every word
// must occur and matches as a prefix ("deplo" finds "deployment"), text in
// double quotes is an exact phrase, and -word leaves out items with that
// word. Punctuation cannot break the syntax. "" when nothing is left.
func MessageQuery(text string) string {
	var must, not []string
	add := func(chunk string, phrase, neg bool) {
		words := strings.FieldsFunc(strings.ToLower(chunk), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r)
		})
		if len(words) == 0 {
			return
		}
		if !phrase && len(words) == 1 && len([]rune(words[0])) < 2 && !isWide(words[0]) {
			return // a single letter would match half of everything
		}
		term := `"` + strings.Join(words, " ") + `"`
		switch {
		case neg:
			not = append(not, term)
		case phrase:
			must = append(must, term)
		default:
			must = append(must, term+"*")
		}
	}
	rest := text
	for rest != "" {
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		if rest == "" {
			break
		}
		neg := false
		if strings.HasPrefix(rest, "-") && len(rest) > 1 && !unicode.IsSpace([]rune(rest[1:])[0]) {
			neg = true
			rest = rest[1:]
		}
		if strings.HasPrefix(rest, `"`) {
			body, after, ok := strings.Cut(rest[1:], `"`)
			if !ok {
				body, after = rest[1:], ""
			}
			add(body, true, neg)
			rest = after
			continue
		}
		end := strings.IndexFunc(rest, unicode.IsSpace)
		if end < 0 {
			end = len(rest)
		}
		add(rest[:end], false, neg)
		rest = rest[end:]
	}
	if len(must) == 0 {
		return ""
	}
	q := strings.Join(must, " AND ")
	for _, n := range not {
		q += " NOT " + n
	}
	return q
}

// isWide reports whether a word is in a script without spaces between
// words (one character can be a word there).
func isWide(w string) bool {
	for _, r := range w {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

// --- reactions ---

// MaxReactionsPerAuthor bounds the different emoji one author puts on an item.
const MaxReactionsPerAuthor = 8

// ErrTooManyReactions is returned when an author has too many reactions on an item.
var ErrTooManyReactions = errors.New("too many reactions on this message")

// ReactionChange is one add or remove.
type ReactionChange struct {
	ItemID string
	Emoji  string
	Author domain.Author
	Add    bool
	// Replace removes the author's other reactions on the item first (a
	// bot has one reaction per message, which it can change).
	Replace bool
	At      time.Time
}

func sameAuthor(a, b domain.Author) bool {
	return a.Type == b.Type && domain.Deref(a.ID) == domain.Deref(b.ID)
}

// ChangeReaction adds or removes a reaction and returns the item. changed
// is false when nothing had to change (adding one that is there, removing
// one that is not).
func (s *Store) ChangeReaction(ctx context.Context, c ReactionChange) (it domain.Item, changed bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		it, err = scanItem(tx.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE id = ?`, c.ItemID))
		if err != nil {
			return err
		}
		var out []domain.Reaction
		has, own := false, 0
		for _, r := range it.Reactions {
			mine := sameAuthor(r.Author, c.Author)
			if mine && r.Emoji == c.Emoji {
				has = true
				if !c.Add {
					changed = true
					continue
				}
			} else if mine && c.Add && c.Replace {
				changed = true
				continue
			}
			if mine {
				own++
			}
			out = append(out, r)
		}
		if c.Add && !has {
			if own >= MaxReactionsPerAuthor {
				return ErrTooManyReactions
			}
			at := c.At
			if at.IsZero() {
				at = domain.Now()
			}
			out = append(out, domain.Reaction{Emoji: c.Emoji, Author: c.Author, CreatedAt: at})
			changed = true
		}
		if !changed {
			return nil
		}
		it.Reactions = out
		var userAt any
		for _, r := range out {
			if r.Author.Type == domain.AuthorUser {
				if v := ms(r.CreatedAt); userAt == nil || v > userAt.(int64) {
					userAt = v
				}
			}
		}
		var raw any
		if len(out) > 0 {
			raw = toJSON(out)
		}
		_, err = tx.ExecContext(ctx, `UPDATE items SET reactions = ?, reacted_at = ? WHERE id = ?`, raw, userAt, c.ItemID)
		return err
	})
	return it, changed, err
}

// ItemsReactedSince returns the items of a thread with a user reaction
// newer than since, oldest first.
func (s *Store) ItemsReactedSince(ctx context.Context, threadID string, since time.Time, limit int) ([]domain.Item, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND reacted_at > ?
		ORDER BY seq DESC LIMIT ?`, threadID, ms(since), limit)
	if err != nil {
		return nil, err
	}
	items, err := scanItems(rows)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return items, nil
}

// ItemBySeq returns the item of a thread with a seq.
func (s *Store) ItemBySeq(ctx context.Context, threadID string, seq int64) (domain.Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq = ?`, threadID, seq))
}

// ItemsBetween returns the items of a thread with from <= seq <= to,
// oldest first (at most 200).
func (s *Store) ItemsBetween(ctx context.Context, threadID string, from, to int64) ([]domain.Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq BETWEEN ? AND ?
		ORDER BY seq LIMIT 200`, threadID, from, to)
	if err != nil {
		return nil, err
	}
	return scanItems(rows)
}
