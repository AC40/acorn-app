package store

import (
	"context"
	"time"

	"acorn/internal/runtime"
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
	Source           runtime.UseSource
	BrainKind        runtime.BrainKind
	AgentID          string
	Provider         string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostUSD          *float64
	CostSource       runtime.CostSource // "" without a cost
	AudioSeconds     float64            // heard in a call
	Characters       int64              // spoken in a call
}

const usageCols = `id, at, bot_id, bot_name, turn_id, routine_id, routine_name, source, brain_kind, agent_id, provider,
	model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_source,
	audio_seconds, characters`

func scanUsage(row scanner) (r UsageRecord, err error) {
	err = row.Scan(&r.ID, asTime(&r.At), &r.BotID, &r.BotName, &r.TurnID, &r.RoutineID, &r.RoutineName, &r.Source,
		&r.BrainKind, &r.AgentID, &r.Provider, &r.Model, &r.InputTokens, &r.OutputTokens, &r.CacheReadTokens,
		&r.CacheWriteTokens, &r.CostUSD, &r.CostSource, &r.AudioSeconds, &r.Characters)
	return r, rowErr("usage record", r.ID, err)
}

// InsertUsage stores a usage record.
func (s *Store) InsertUsage(ctx context.Context, r UsageRecord) error {
	return s.putUsage(ctx, "INSERT", r)
}

// PutUsage stores a usage record in place of the one with its id.
func (s *Store) PutUsage(ctx context.Context, r UsageRecord) error {
	return s.putUsage(ctx, "INSERT OR REPLACE", r)
}

func (s *Store) putUsage(ctx context.Context, verb string, r UsageRecord) error {
	_, err := s.db.ExecContext(ctx, verb+` INTO usage_records (`+usageCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, ms(r.At), r.BotID, r.BotName, r.TurnID, r.RoutineID, r.RoutineName, r.Source, r.BrainKind, r.AgentID,
		r.Provider, r.Model, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.CostUSD, r.CostSource,
		r.AudioSeconds, r.Characters)
	return err
}

// UsageFilter selects usage records: from <= at < to; BotID "" = all bots.
type UsageFilter struct {
	From, To time.Time
	BotID    string
}

// UsageRecords returns the records in the filter, oldest first.
func (s *Store) UsageRecords(ctx context.Context, f UsageFilter) ([]UsageRecord, error) {
	q, args := `SELECT `+usageCols+` FROM usage_records WHERE at >= ? AND at < ?`, []any{ms(f.From), ms(f.To)}
	if f.BotID != "" {
		q, args = q+` AND bot_id = ?`, append(args, f.BotID)
	}
	return list(ctx, s.db, scanUsage, q+` ORDER BY at`, args...)
}

// SpentByBot returns what each bot cost on API keys since from, real or
// estimated. What agents say their use of a plan is worth is not in it.
func (s *Store) SpentByBot(ctx context.Context, from time.Time) (map[string]float64, error) {
	out := map[string]float64{}
	return out, each(ctx, s.db, func(row scanner) error {
		var id string
		var usd float64
		err := row.Scan(&id, &usd)
		out[id] = usd
		return err
	}, `SELECT bot_id, SUM(cost_usd) FROM usage_records
		WHERE at >= ? AND cost_usd IS NOT NULL AND cost_source <> ? GROUP BY bot_id`, ms(from), runtime.CostByAgent)
}
