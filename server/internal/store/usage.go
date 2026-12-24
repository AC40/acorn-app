package store

import (
	"context"
	"database/sql"
	"time"
)

// usageMigration makes the usage table and fills it from the turn_summary
// items of earlier turns (tokens only: they carry no cache or cost data).
const usageMigration = `
CREATE TABLE usage_records (
	id                 TEXT PRIMARY KEY,
	at                 INTEGER NOT NULL,
	bot_id             TEXT NOT NULL DEFAULT '',
	bot_name           TEXT NOT NULL DEFAULT '',
	turn_id            TEXT NOT NULL DEFAULT '',
	routine_id         TEXT NOT NULL DEFAULT '',
	routine_name       TEXT NOT NULL DEFAULT '',
	source             TEXT NOT NULL DEFAULT 'turn',
	brain_kind         TEXT NOT NULL DEFAULT '',
	agent_id           TEXT NOT NULL DEFAULT '',
	provider           TEXT NOT NULL DEFAULT '',
	model              TEXT NOT NULL DEFAULT '',
	input_tokens       INTEGER NOT NULL DEFAULT 0,
	output_tokens      INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	cost_usd           REAL,
	cost_source        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX usage_records_at ON usage_records(at);
CREATE INDEX usage_records_bot ON usage_records(bot_id, at);

INSERT INTO usage_records (id, at, bot_id, bot_name, turn_id, routine_id, routine_name, source,
	brain_kind, agent_id, provider, model, input_tokens, output_tokens)
SELECT s.id, s.created_at, t.bot_id, COALESCE(b.name, ''), COALESCE(s.turn_id, ''),
	COALESCE(json_extract(r.data, '$.routineId'), ''), COALESCE(ro.name, ''), 'turn',
	COALESCE(json_extract(s.data, '$.brain.kind'), ''), COALESCE(json_extract(s.data, '$.brain.agentId'), ''),
	COALESCE(json_extract(s.data, '$.brain.provider'), ''), COALESCE(json_extract(s.data, '$.brain.model'), ''),
	COALESCE(json_extract(s.data, '$.usage.inputTokens'), 0), COALESCE(json_extract(s.data, '$.usage.outputTokens'), 0)
FROM items s
JOIN threads t ON t.id = s.thread_id
LEFT JOIN bots b ON b.id = t.bot_id
LEFT JOIN items r ON r.thread_id = s.thread_id AND r.turn_id = s.turn_id AND r.kind = 'routine_run' AND s.turn_id IS NOT NULL
LEFT JOIN routines ro ON ro.id = json_extract(r.data, '$.routineId')
WHERE s.kind = 'turn_summary' AND json_type(s.data, '$.usage') = 'object';
`

// UsageRecord is the token use (and cost, when known) of one model call
// or one turn. InputTokens excludes cache reads and writes, which have
// their own fields.
type UsageRecord struct {
	ID               string
	At               time.Time
	BotID            string
	BotName          string
	TurnID           string
	RoutineID        string
	RoutineName      string
	Source           string // turn | summary
	BrainKind        string // acp | api
	AgentID          string
	Provider         string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostUSD          *float64
	CostSource       string // provider | estimate | agent | ""
}

// InsertUsage stores a usage record.
func (s *Store) InsertUsage(ctx context.Context, r UsageRecord) error {
	var cost any
	if r.CostUSD != nil {
		cost = *r.CostUSD
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO usage_records (id, at, bot_id, bot_name, turn_id, routine_id, routine_name,
		source, brain_kind, agent_id, provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
		cost_usd, cost_source) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, ms(r.At), r.BotID, r.BotName, r.TurnID, r.RoutineID, r.RoutineName, r.Source, r.BrainKind, r.AgentID,
		r.Provider, r.Model, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, cost, r.CostSource)
	return err
}

// UsageFilter selects usage records: from <= at < to; BotID "" = all bots.
type UsageFilter struct {
	From, To time.Time
	BotID    string
}

// UsageRecords returns the records in the filter, oldest first.
func (s *Store) UsageRecords(ctx context.Context, f UsageFilter) ([]UsageRecord, error) {
	q := `SELECT id, at, bot_id, bot_name, turn_id, routine_id, routine_name, source, brain_kind, agent_id, provider,
		model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_source
		FROM usage_records WHERE at >= ? AND at < ?`
	args := []any{ms(f.From), ms(f.To)}
	if f.BotID != "" {
		q += ` AND bot_id = ?`
		args = append(args, f.BotID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageRecord
	for rows.Next() {
		var r UsageRecord
		var at int64
		var cost sql.NullFloat64
		if err := rows.Scan(&r.ID, &at, &r.BotID, &r.BotName, &r.TurnID, &r.RoutineID, &r.RoutineName, &r.Source,
			&r.BrainKind, &r.AgentID, &r.Provider, &r.Model, &r.InputTokens, &r.OutputTokens, &r.CacheReadTokens,
			&r.CacheWriteTokens, &cost, &r.CostSource); err != nil {
			return nil, err
		}
		r.At = fromMs(at)
		if cost.Valid {
			v := cost.Float64
			r.CostUSD = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
