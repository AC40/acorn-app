package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode"

	"acorn/internal/domain"
)

const memoryCols = `m.id, m.bot_id, m.kind, m.content, m.pinned, m.source, m.said_by, m.over_id, m.past, m.created_at, m.updated_at`

func scanMemory(sc interface{ Scan(...any) error }) (domain.Memory, error) {
	var m domain.Memory
	var bot sql.NullString
	var pinned int
	var created, updated int64
	if err := sc.Scan(&m.ID, &bot, &m.Kind, &m.Content, &pinned, &m.Source, &m.SaidBy, &m.Over, &m.Past, &created, &updated); err != nil {
		return m, notFound(err)
	}
	m.BotID = strFromNull(bot)
	m.Pinned = pinned != 0
	m.CreatedAt, m.UpdatedAt = fromMs(created), fromMs(updated)
	return m, nil
}

func scanMemories(rows *sql.Rows) ([]domain.Memory, error) {
	defer rows.Close()
	out := []domain.Memory{}
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateMemory stores a memory.
func (s *Store) CreateMemory(ctx context.Context, m domain.Memory) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO memories (id, bot_id, kind, content, pinned, source, said_by, over_id, past, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.ID, nullStr(m.BotID), m.Kind, m.Content, boolInt(m.Pinned), m.Source, m.SaidBy, m.Over, m.Past,
		ms(m.CreatedAt), ms(m.UpdatedAt))
	return err
}

// Memory returns one memory.
func (s *Store) Memory(ctx context.Context, id string) (domain.Memory, error) {
	return scanMemory(s.db.QueryRowContext(ctx, `SELECT `+memoryCols+` FROM memories m WHERE m.id = ? AND m.deleted_at IS NULL`, id))
}

// UpdateMemory writes content, kind, pinned and who said it.
func (s *Store) UpdateMemory(ctx context.Context, m domain.Memory) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE memories SET content = ?, kind = ?, pinned = ?, source = ?, said_by = ?, over_id = ?, past = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		m.Content, m.Kind, boolInt(m.Pinned), m.Source, m.SaidBy, m.Over, m.Past, ms(m.UpdatedAt), m.ID))
}

// MemoryFilter selects memories. BotID "" means all bots; IncludeShared adds
// memories with no bot.
type MemoryFilter struct {
	BotID         string
	IncludeShared bool
	Kinds         []string
	Limit         int
	Words         []string // exact words that count besides the query
}

func (f MemoryFilter) where() (string, []any) {
	conds := []string{"m.deleted_at IS NULL"}
	var args []any
	if f.BotID != "" {
		if f.IncludeShared {
			conds = append(conds, "(m.bot_id = ? OR m.bot_id IS NULL)")
		} else {
			conds = append(conds, "m.bot_id = ?")
		}
		args = append(args, f.BotID)
	}
	if len(f.Kinds) > 0 {
		ph := make([]string, len(f.Kinds))
		for i, k := range f.Kinds {
			ph[i] = "?"
			args = append(args, k)
		}
		conds = append(conds, "m.kind IN ("+strings.Join(ph, ",")+")")
	}
	return strings.Join(conds, " AND "), args
}

// Memories lists memories, pinned first then newest first.
func (s *Store) Memories(ctx context.Context, f MemoryFilter) ([]domain.Memory, error) {
	where, args := f.where()
	limit := f.Limit
	if limit <= 0 {
		limit = 500
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+memoryCols+` FROM memories m WHERE `+where+`
		ORDER BY m.pinned DESC, m.updated_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanMemories(rows)
}

// MemoriesSince returns what was learned or changed since a time, by a bot
// or by all ("") and not by the user's own hand, the newest first.
func (s *Store) MemoriesSince(ctx context.Context, botID string, since time.Time, limit int) ([]domain.Memory, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+memoryCols+` FROM memories m
		WHERE m.deleted_at IS NULL AND (?1 = '' OR m.bot_id = ?1 OR m.bot_id IS NULL) AND m.updated_at >= ?2 AND m.source <> ?3
		ORDER BY m.updated_at DESC, m.id DESC LIMIT ?4`, botID, ms(since), domain.SourceUser, limit)
	if err != nil {
		return nil, err
	}
	return scanMemories(rows)
}

// AlwaysMemories returns every core and pinned memory of a bot and every
// shared one, in the order in which they get room in its prompt: pinned
// first, then newest first.
func (s *Store) AlwaysMemories(ctx context.Context, botID string) ([]domain.Memory, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+memoryCols+` FROM memories m
		WHERE m.deleted_at IS NULL AND (m.bot_id = ? OR m.bot_id IS NULL) AND (m.pinned != 0 OR m.kind = ?)
		ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC`, botID, domain.MemoryCore)
	if err != nil {
		return nil, err
	}
	return scanMemories(rows)
}

// MemoriesOver returns the newer reports of others about these memories.
func (s *Store) MemoriesOver(ctx context.Context, ids []string) ([]domain.Memory, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+memoryCols+` FROM memories m
		WHERE m.deleted_at IS NULL AND m.over_id IN (SELECT value FROM json_each(?)) ORDER BY m.updated_at DESC`, string(domain.MustJSON(ids)))
	if err != nil {
		return nil, err
	}
	return scanMemories(rows)
}

// CountMemories counts the memories a bot can use (its own and shared ones).
func (s *Store) CountMemories(ctx context.Context, botID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memories WHERE deleted_at IS NULL AND (bot_id = ? OR bot_id IS NULL)`, botID).Scan(&n)
	return n, err
}

// SearchMemories runs a full-text search, best matches first.
func (s *Store) SearchMemories(ctx context.Context, query string, f MemoryFilter) ([]domain.Memory, error) {
	q := ftsQuery(query)
	for _, w := range f.Words {
		if q != "" {
			q += " OR "
		}
		q += `"` + strings.ReplaceAll(w, `"`, "") + `"`
	}
	if q == "" {
		return s.Memories(ctx, f)
	}
	where, args := f.where()
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	args = append([]any{q}, args...)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+memoryCols+` FROM memories_fts
		JOIN memories m ON m.rowid = memories_fts.rowid
		WHERE memories_fts MATCH ? AND `+where+`
		ORDER BY bm25(memories_fts, 1.0, 0.5), m.updated_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanMemories(rows)
}

// ftsQuery turns free text into an FTS5 query: every word as a prefix
// term, joined with OR, so punctuation cannot break the syntax.
func ftsQuery(text string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var terms []string
	for _, w := range words {
		if len(w) < 2 {
			continue
		}
		terms = append(terms, `"`+w+`"*`)
	}
	return strings.Join(terms, " OR ")
}
