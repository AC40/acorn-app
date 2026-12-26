package store

import (
	"context"
	"time"

	"acorn/internal/domain"
)

const turnCols = `id, thread_id, bot_id, trigger, status, brain, COALESCE(input_item_id, ''), started_at, finished_at, COALESCE(error, '')`

func scanTurn(row scanner) (t domain.Turn, err error) {
	err = row.Scan(&t.ID, &t.ThreadID, &t.BotID, &t.Trigger, &t.Status, asJSON(&t.Brain), &t.InputItemID, asTime(&t.StartedAt), asOptionalTime(&t.FinishedAt), &t.Error)
	return t, rowErr("turn", t.ID, err)
}

// CreateTurn stores a running turn.
func (s *Store) CreateTurn(ctx context.Context, t domain.Turn) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO turns (id, thread_id, bot_id, trigger, status, brain, input_item_id, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.ThreadID, t.BotID, t.Trigger, t.Status, toJSON(t.Brain),
		domain.StrPtr(t.InputItemID), ms(t.StartedAt))
	return err
}

// FinishTurn records the end of a turn.
func (s *Store) FinishTurn(ctx context.Context, id string, status domain.TurnStatus, errText string, at time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE turns SET status = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, domain.StrPtr(errText), ms(at), id))
}

// Turn returns one turn.
func (s *Store) Turn(ctx context.Context, id string) (domain.Turn, error) {
	return scanTurn(s.db.QueryRowContext(ctx, `SELECT `+turnCols+` FROM turns WHERE id = ?`, id))
}

// InterruptRunningTurns marks turns that were running when the server stopped.
func (s *Store) InterruptRunningTurns(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE turns SET status = 'cancelled', error = 'server restarted', finished_at = ?
		WHERE status = 'running'`, ms(at))
	return err
}

// RunningTurns returns the turns that have not ended, oldest first. At the
// start of the server these are the ones its stop cut off.
func (s *Store) RunningTurns(ctx context.Context) ([]domain.Turn, error) {
	return list(ctx, s.db, scanTurn, `SELECT `+turnCols+` FROM turns WHERE status = 'running' ORDER BY started_at, id`)
}

// SetTurnBrain records that another brain went on with a turn.
func (s *Store) SetTurnBrain(ctx context.Context, id string, b domain.Brain) error {
	_, err := s.db.ExecContext(ctx, `UPDATE turns SET brain = ? WHERE id = ?`, toJSON(b), id)
	return err
}

// --- runtime sessions ---

const sessionCols = `bot_id, harness, brain, session_id, cost_usd, updated_at`

func scanSession(row scanner) (r domain.RuntimeSession, err error) {
	err = row.Scan(&r.BotID, &r.Harness, asJSON(&r.Brain), &r.SessionID, &r.CostUSD, asTime(&r.UpdatedAt))
	return r, rowErr("session", r.Harness, err)
}

// RuntimeSession returns the stored session of a bot for a harness.
func (s *Store) RuntimeSession(ctx context.Context, botID, harness string) (domain.RuntimeSession, error) {
	return scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM runtime_sessions WHERE bot_id = ? AND harness = ?`, botID, harness))
}

// PutRuntimeSession stores or replaces a session.
func (s *Store) PutRuntimeSession(ctx context.Context, r domain.RuntimeSession) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO runtime_sessions (`+sessionCols+`)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(bot_id, harness) DO UPDATE SET brain = excluded.brain,
		session_id = excluded.session_id, cost_usd = excluded.cost_usd, updated_at = excluded.updated_at`,
		r.BotID, r.Harness, toJSON(r.Brain), r.SessionID, r.CostUSD, ms(r.UpdatedAt))
	return err
}

// SetSessionCost records what a session has cost so far.
func (s *Store) SetSessionCost(ctx context.Context, botID, harness string, usd float64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runtime_sessions SET cost_usd = ? WHERE bot_id = ? AND harness = ?`, usd, botID, harness)
	return err
}

// DeleteRuntimeSessions forgets all sessions of a bot, or one harness when
// harness is not empty.
func (s *Store) DeleteRuntimeSessions(ctx context.Context, botID, harness string) error {
	if harness == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE bot_id = ?`, botID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE bot_id = ? AND harness = ?`, botID, harness)
	return err
}

// ChatSessions returns the agent sessions of a bot's own chat, one per
// agent (not those of its groups and tasks).
func (s *Store) ChatSessions(ctx context.Context, botID string) ([]domain.RuntimeSession, error) {
	return list(ctx, s.db, scanSession, `SELECT `+sessionCols+` FROM runtime_sessions
		WHERE bot_id = ? AND instr(harness, '@') = 0 AND instr(harness, '#') = 0`, botID)
}
