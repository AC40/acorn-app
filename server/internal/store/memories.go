package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"acorn/internal/domain"
)

// pastMigration reads the lines in which the past of a memory was kept, "until
// 3 Mar 2027 (says Anna): …", into fields. A line that is not written so stays
// as a text without a day.
const pastMigration = `
UPDATE memories SET past = CASE past WHEN '' THEN '[]' ELSE (
	WITH RECURSIVE lines(n, line, rest) AS (
		SELECT 0, '', past || char(10)
		UNION ALL
		SELECT n + 1, substr(rest, 1, instr(rest, char(10)) - 1), substr(rest, instr(rest, char(10)) + 1) FROM lines WHERE rest <> ''
	), marks AS (
		SELECT n, line, instr(line, ' (says ') AS says, instr(line, ': ') AS colon FROM lines WHERE line <> ''
	), parts AS (
		SELECT n, line, says, colon, substr(line, says + 7) AS said, substr(line, 1, 6) = 'until ' AND colon > 7 AS dated,
			says > 7 AND says < colon AND instr(substr(line, says + 7), '): ') > 0 AS others FROM marks
	)
	SELECT json_group_array(json(CASE
		WHEN dated AND others THEN json_array(substr(line, 7, says - 7), COALESCE(NULLIF(substr(said, 1, instr(said, '): ') - 1), ''), 'somebody'), substr(said, instr(said, '): ') + 3))
		WHEN dated THEN json_array(substr(line, 7, colon - 7), '', substr(line, colon + 2))
		ELSE json_array('', '', line) END) ORDER BY n) FROM parts
) END;
`

const memoryCols = `m.id, m.bot_id, m.kind, m.content, m.pinned, m.source, m.said_by, m.over_id, m.past, m.created_at, m.updated_at`

func scanMemory(row scanner) (m domain.Memory, err error) {
	err = row.Scan(&m.ID, &m.BotID, &m.Kind, &m.Content, &m.Pinned, &m.Source, &m.SaidBy, &m.Over, asPast(&m.Past), asTime(&m.CreatedAt), asTime(&m.UpdatedAt))
	return m, rowErr("memory", m.ID, err)
}

// pastJSON is the column of Memory.Past: [[until, said by, text], …]. The search
// reads the column as text, so it has no names of fields, and the signs of an
// address stay as they are.
func pastJSON(p domain.Past) string {
	rows := make(pastRows, len(p))
	for i, v := range p {
		rows[i] = [3]string{v.Until, v.SaidBy, v.Text}
	}
	return rawJSON(rows)
}

type pastRows [][3]string

// rawJSON is toJSON with <, > and & as they are.
func rawJSON(v any) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(fmt.Sprintf("store: marshal %T: %v", v, err))
	}
	return strings.TrimSpace(b.String())
}

func asPast(p *domain.Past) column {
	return func(raw any) error {
		// The column's default is empty text: a row that was written without
		// a past has none.
		if raw == "" {
			return nil
		}
		var rows pastRows
		if err := asJSON(&rows)(raw); err != nil {
			return err
		}
		for _, r := range rows {
			*p = append(*p, domain.PastValue{Until: r[0], SaidBy: r[1], Text: r[2]})
		}
		return nil
	}
}

// CreateMemory stores a memory.
func (s *Store) CreateMemory(ctx context.Context, m domain.Memory) error {
	return insertMemory(ctx, s.db, m)
}

// CreateMemories adds a list of memories, all of them or none.
func (s *Store) CreateMemories(ctx context.Context, list []domain.Memory) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, m := range list {
			if err := insertMemory(ctx, tx, m); err != nil {
				return err
			}
		}
		return nil
	})
}

func insertMemory(ctx context.Context, q queryer, m domain.Memory) error {
	_, err := q.ExecContext(ctx, `INSERT INTO memories (id, bot_id, kind, content, pinned, source, said_by, over_id, past, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.ID, m.BotID, m.Kind, m.Content, m.Pinned, m.Source, m.SaidBy, m.Over, pastJSON(m.Past),
		ms(m.CreatedAt), ms(m.UpdatedAt))
	return err
}

// Memory returns one memory.
func (s *Store) Memory(ctx context.Context, id string) (domain.Memory, error) {
	return scanMemory(s.db.QueryRowContext(ctx, `SELECT `+memoryCols+` FROM memories m WHERE m.id = ? AND m.deleted_at IS NULL`, id))
}

// UpdateMemory writes content, kind, pinned and who said it, and deletes the
// memories that it takes the place of (they go into the bin).
func (s *Store) UpdateMemory(ctx context.Context, m domain.Memory, instead ...string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkAffected(tx.ExecContext(ctx, `UPDATE memories SET content = ?, kind = ?, pinned = ?, source = ?, said_by = ?, over_id = ?, past = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
			m.Content, m.Kind, m.Pinned, m.Source, m.SaidBy, m.Over, pastJSON(m.Past), ms(m.UpdatedAt), m.ID)); err != nil {
			return err
		}
		return binMemories(ctx, tx, instead)
	})
}

// DeleteMemory marks a memory deleted, and the reports about it.
func (s *Store) DeleteMemory(ctx context.Context, id string, reports ...string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkAffected(tx.ExecContext(ctx, `UPDATE memories SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`, ms(domain.Now()), id)); err != nil {
			return err
		}
		return binMemories(ctx, tx, reports)
	})
}

func binMemories(ctx context.Context, tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE memories SET deleted_at = ? WHERE id`+inList+` AND deleted_at IS NULL`,
		ms(domain.Now()), jsonList(ids))
	return err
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
		conds, args = append(conds, "m.kind"+inList), append(args, jsonList(f.Kinds))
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
	return list(ctx, s.db, scanMemory, `SELECT `+memoryCols+` FROM memories m WHERE `+where+`
		ORDER BY m.pinned DESC, m.updated_at DESC LIMIT ?`, args...)
}

// MemoriesSince returns what was learned or changed since a time, by a bot
// or by all ("") and not by the user's own hand, the newest first.
func (s *Store) MemoriesSince(ctx context.Context, botID string, since time.Time, limit int) ([]domain.Memory, error) {
	return list(ctx, s.db, scanMemory, `SELECT `+memoryCols+` FROM memories m
		WHERE m.deleted_at IS NULL AND (?1 = '' OR m.bot_id = ?1 OR m.bot_id IS NULL) AND m.updated_at >= ?2 AND m.source NOT IN (?3, ?5)
		ORDER BY m.updated_at DESC, m.id DESC LIMIT ?4`, botID, ms(since), domain.SourceUser, limit, domain.SourceImported)
}

// AlwaysMemories returns every core and pinned memory of a bot and every
// shared one, in the order in which they get room in its prompt: pinned
// first, then newest first.
func (s *Store) AlwaysMemories(ctx context.Context, botID string) ([]domain.Memory, error) {
	return list(ctx, s.db, scanMemory, `SELECT `+memoryCols+` FROM memories m
		WHERE m.deleted_at IS NULL AND (m.bot_id = ? OR m.bot_id IS NULL) AND (m.pinned != 0 OR m.kind = ?)
		ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC`, botID, domain.MemoryCore)
}

// MemoriesOver returns the newer reports of others about these memories.
func (s *Store) MemoriesOver(ctx context.Context, ids []string) ([]domain.Memory, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return list(ctx, s.db, scanMemory, `SELECT `+memoryCols+` FROM memories m
		WHERE m.deleted_at IS NULL AND m.over_id`+inList+` ORDER BY m.updated_at DESC`, jsonList(ids))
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
	return list(ctx, s.db, scanMemory, `SELECT `+memoryCols+` FROM memories_fts
		JOIN memories m ON m.rowid = memories_fts.rowid
		WHERE memories_fts MATCH ? AND `+where+`
		ORDER BY bm25(memories_fts, 1.0, 0.5), m.updated_at DESC LIMIT ?`, args...)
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

// FindMemories looks in the memories of all bots, best first: every word must
// be there, as in the search of messages. A bot's own search is wider (any
// word, SearchMemories), because it asks with whole sentences.
func (s *Store) FindMemories(ctx context.Context, query string, limit int) ([]domain.Memory, error) {
	q := MessageQuery(query)
	if q == "" {
		return []domain.Memory{}, nil
	}
	return list(ctx, s.db, scanMemory, `SELECT `+memoryCols+` FROM memories_fts
		JOIN memories m ON m.rowid = memories_fts.rowid
		WHERE memories_fts MATCH ? AND m.deleted_at IS NULL
			AND (m.bot_id IS NULL OR m.bot_id IN (SELECT id FROM bots WHERE deleted_at IS NULL))
		ORDER BY bm25(memories_fts, 1.0, 0.5), m.updated_at DESC LIMIT ?`, q, limit)
}
