package store

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"acorn/internal/domain"
)

type SearchFilter struct {
	BotID          string
	GroupID        string
	ChatsOfBotsBut string
	Kinds          []domain.ItemKind
	BeforeSeq      int64
	Since          time.Time
	Limit          int
	Newest         bool
	Now            time.Time
}

func SearchKinds() []string { return append([]string(nil), searchKinds...) }

const (
	markOpen  = "\x01"
	markClose = "\x02"
)

func (s *Store) SearchItems(ctx context.Context, query string, f SearchFilter) ([]domain.SearchHit, bool, error) {
	q := MessageQuery(query)
	if q == "" {
		return []domain.SearchHit{}, false, nil
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 200)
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
	case f.ChatsOfBotsBut != "":
		conds = append(conds, "b.id IS NOT NULL AND b.id <> ?")
		args = append(args, f.ChatsOfBotsBut)
	default:
		conds = append(conds, "(b.id IS NOT NULL OR g.id IS NOT NULL)")
	}
	if !f.Since.IsZero() {
		conds = append(conds, "i.created_at >= ?")
		args = append(args, ms(f.Since))
	}
	if (f.BotID != "" || f.GroupID != "") && f.BeforeSeq > 0 {
		conds = append(conds, "i.seq < ?")
		args = append(args, f.BeforeSeq)
	}
	if len(f.Kinds) > 0 {
		conds, args = append(conds, "i.kind"+inList), append(args, jsonList(f.Kinds))
	}
	rank := `bm25(items_fts) * (1.0 + 1.0 / (1.0 + MAX(0, ? - i.created_at) / 604800000.0))
		* (CASE WHEN i.kind = 'tool_call' THEN 0.6 ELSE 1.0 END)`
	if f.Newest {
		rank = `0`
	} else {
		args = append([]any{ms(now)}, args...)
	}
	args = append(args, limit+1, q)
	// The first step only finds the best rows: a common word matches thousands
	// of items, and the snippets of all of them would take most of the time.
	out, err := list(ctx, s.db, scanHit, `WITH best AS MATERIALIZED (
		SELECT i.rowid AS item, `+rank+` AS rank
		FROM items_fts JOIN items i ON i.rowid = items_fts.rowid
		LEFT JOIN bots b ON b.thread_id = i.thread_id AND b.deleted_at IS NULL
		LEFT JOIN groups g ON g.thread_id = i.thread_id AND g.deleted_at IS NULL
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY 2, i.created_at DESC, i.seq DESC LIMIT ?)
		SELECT COALESCE(b.id, json_extract(i.author, '$.id'), ''), g.id, g.name,
		i.id, i.thread_id, i.seq, i.kind, i.author, i.created_at,
		snippet(items_fts, 0, char(1), char(2), '…', 24)
		FROM best CROSS JOIN items_fts ON items_fts.rowid = best.item
		JOIN items i ON i.rowid = best.item
		LEFT JOIN bots b ON b.thread_id = i.thread_id AND b.deleted_at IS NULL
		LEFT JOIN groups g ON g.thread_id = i.thread_id AND g.deleted_at IS NULL
		WHERE items_fts MATCH ?
		ORDER BY best.rank, i.created_at DESC, i.seq DESC`, args...)
	if err != nil {
		return nil, false, err
	}
	return out[:min(len(out), limit)], len(out) > limit, nil
}

func scanHit(row scanner) (h domain.SearchHit, err error) {
	var snippet string
	err = row.Scan(&h.BotID, &h.GroupID, &h.GroupName, &h.ItemID, &h.ThreadID, &h.Seq, &h.Kind, asJSON(&h.Author), asTime(&h.CreatedAt), &snippet)
	h.Snippet, h.Ranges = parseSnippet(snippet)
	return h, rowErr("item", h.ItemID, err)
}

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
			return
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

func isWide(w string) bool {
	for _, r := range w {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}
