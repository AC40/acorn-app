package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

const routineCols = `id, bot_id, name, prompt, schedule, enabled, notify, created_by, last_run_at, next_run_at,
	last_status, created_at, updated_at, options, progress`

func scanRoutine(row scanner) (r domain.Routine, err error) {
	err = row.Scan(&r.ID, &r.BotID, &r.Name, &r.Prompt, asJSON(&r.Schedule), &r.Enabled, &r.Notify, &r.CreatedBy,
		asOptionalTime(&r.LastRunAt), asOptionalTime(&r.NextRunAt), &r.LastStatus, asTime(&r.CreatedAt), asTime(&r.UpdatedAt),
		asJSON(&r.RoutineOptions), asJSON(&r.RoutineProgress))
	return r, rowErr("routine", r.ID, err)
}

// liveRoutine leaves out deleted routines and those of deleted bots: they
// are kept for a while (see trash.go) but must neither show nor run.
const liveRoutine = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = routines.bot_id AND b.deleted_at IS NOT NULL)`

// CreateRoutine stores a routine.
func (s *Store) CreateRoutine(ctx context.Context, r domain.Routine) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO routines (`+routineCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.BotID, r.Name, r.Prompt, toJSON(r.Schedule), r.Enabled, r.Notify, r.CreatedBy,
		msPtr(r.LastRunAt), msPtr(r.NextRunAt), r.LastStatus, ms(r.CreatedAt), ms(r.UpdatedAt),
		toJSON(r.RoutineOptions), toJSON(r.RoutineProgress))
	return err
}

// UpdateRoutine writes all fields of r.
func (s *Store) UpdateRoutine(ctx context.Context, r domain.Routine) error {
	return updateRoutine(ctx, s.db, r)
}

func updateRoutine(ctx context.Context, q queryer, r domain.Routine) error {
	return checkAffected(q.ExecContext(ctx, `UPDATE routines SET name = ?, prompt = ?, schedule = ?, enabled = ?,
		notify = ?, last_run_at = ?, next_run_at = ?, last_status = ?, updated_at = ?, options = ?, progress = ? WHERE id = ?`,
		r.Name, r.Prompt, toJSON(r.Schedule), r.Enabled, r.Notify, msPtr(r.LastRunAt), msPtr(r.NextRunAt),
		r.LastStatus, ms(r.UpdatedAt), toJSON(r.RoutineOptions), toJSON(r.RoutineProgress), r.ID))
}

// Routine returns one routine.
func (s *Store) Routine(ctx context.Context, id string) (domain.Routine, error) {
	return scanRoutine(s.db.QueryRowContext(ctx, `SELECT `+routineCols+` FROM routines WHERE id = ? AND `+liveRoutine, id))
}

// Routines lists routines, of one bot when botID is not empty.
func (s *Store) Routines(ctx context.Context, botID string) ([]domain.Routine, error) {
	q := `SELECT ` + routineCols + ` FROM routines WHERE ` + liveRoutine
	var args []any
	if botID != "" {
		q += ` AND bot_id = ?`
		args = append(args, botID)
	}
	return list(ctx, s.db, scanRoutine, q+` ORDER BY created_at`, args...)
}

// KeepRuns is how many runs of a routine are kept.
const KeepRuns = 50

const runCols = `id, routine_id, started_at, finished_at, status, item_id, scheduled_for, trigger_type, trigger_id, detail, reason, missed, senders`

// runSelect adds the seq of the run's item (to open the thread at it).
const runSelect = runCols + `, (SELECT seq FROM items WHERE items.id = routine_runs.item_id)`

// CreateRoutineRun stores a run and drops the oldest finished runs beyond
// KeepRuns.
func (s *Store) CreateRoutineRun(ctx context.Context, r domain.RoutineRun) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return createRun(ctx, tx, r) })
}

// SaveRoutineStep stores a run together with what it changes: the routine, the
// state of its triggers and, when seen is set, what the trigger of the run
// remembers. All of it is written or nothing, so a run never happens twice and
// a cause is never lost.
func (s *Store) SaveRoutineStep(ctx context.Context, run domain.RoutineRun, r domain.Routine, changed []domain.Trigger, seen *string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := createRun(ctx, tx, run); err != nil {
			return err
		}
		for _, t := range changed {
			if err := updateTriggerState(ctx, tx, t.ID, t.Paused, t.State, r.UpdatedAt); err != nil {
				return err
			}
		}
		if seen != nil {
			if err := setBaseline(ctx, tx, *run.TriggerID, *seen); err != nil {
				return err
			}
		}
		return updateRoutine(ctx, tx, r)
	})
}

func createRun(ctx context.Context, tx *sql.Tx, r domain.RoutineRun) error {
	if r.Trigger == "" {
		r.Trigger = domain.TriggerSchedule
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO routine_runs (`+runCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.RoutineID, ms(r.StartedAt), msPtr(r.FinishedAt), r.Status, r.ItemID, ms(r.ScheduledFor),
		r.Trigger, r.TriggerID, r.Detail, r.Reason, r.Missed, rawJSON(domain.NonNil(r.Senders))); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM routine_runs WHERE routine_id = ? AND status != 'running' AND id NOT IN
		(SELECT id FROM routine_runs WHERE routine_id = ? ORDER BY started_at DESC, id DESC LIMIT ?)`, r.RoutineID, r.RoutineID, KeepRuns)
	return err
}

// UpdateRoutineRun writes the status, item, reason and end time of a run.
func (s *Store) UpdateRoutineRun(ctx context.Context, r domain.RoutineRun) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE routine_runs SET finished_at = ?, status = ?, item_id = ?, reason = ? WHERE id = ?`,
		msPtr(r.FinishedAt), r.Status, r.ItemID, r.Reason, r.ID))
}

func scanRun(row scanner) (r domain.RoutineRun, err error) {
	err = row.Scan(&r.ID, &r.RoutineID, asTime(&r.StartedAt), asOptionalTime(&r.FinishedAt), &r.Status, &r.ItemID, asTime(&r.ScheduledFor),
		&r.Trigger, &r.TriggerID, &r.Detail, &r.Reason, &r.Missed, asJSON(&r.Senders), &r.ItemSeq)
	return r, rowErr("routine run", r.ID, err)
}

// RoutineRun returns one run.
func (s *Store) RoutineRun(ctx context.Context, id string) (domain.RoutineRun, error) {
	return scanRun(s.db.QueryRowContext(ctx, `SELECT `+runSelect+` FROM routine_runs WHERE id = ?`, id))
}

// RoutineRuns lists the newest runs of a routine, newest first.
func (s *Store) RoutineRuns(ctx context.Context, routineID string, limit int) ([]domain.RoutineRun, error) {
	if limit <= 0 {
		limit = KeepRuns
	}
	return list(ctx, s.db, scanRun, `SELECT `+runSelect+`
		FROM routine_runs WHERE routine_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`, routineID, limit)
}

// RunningRoutineIDs returns the routines with a run that has not ended.
func (s *Store) RunningRoutineIDs(ctx context.Context) (map[string]bool, error) {
	return textSet(ctx, s.db, `SELECT routine_id FROM routine_runs WHERE status = 'running'`)
}

// RunningRoutineRuns returns the runs that have not ended and do not wait
// for background tasks, oldest first.
func (s *Store) RunningRoutineRuns(ctx context.Context) ([]domain.RoutineRun, error) {
	return list(ctx, s.db, scanRun, `SELECT `+runSelect+` FROM routine_runs WHERE status = 'running'
		AND id NOT IN (SELECT run_id FROM tasks WHERE run_id != '' AND delivered_at IS NULL) ORDER BY started_at, id`)
}

// FailRunningRoutineRuns ends runs left running by a restart. A run that
// waits for background tasks goes on: the tasks go on too. A run that
// started after at belongs to this start of the server.
func (s *Store) FailRunningRoutineRuns(ctx context.Context, at time.Time, reason string, keep []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE routine_runs SET status = 'error', finished_at = ?, reason = ? WHERE status = 'running' AND started_at <= ?
		AND id NOT IN (SELECT run_id FROM tasks WHERE run_id != '' AND delivered_at IS NULL)
		AND id NOT`+inList, ms(at), reason, ms(at), jsonList(keep))
	return err
}

// RoutineRunsBetween returns the runs of all routines that started in
// [from, to), the earliest first.
func (s *Store) RoutineRunsBetween(ctx context.Context, from, to time.Time) ([]domain.RoutineRun, error) {
	return list(ctx, s.db, scanRun, `SELECT `+runSelect+` FROM routine_runs WHERE started_at >= ? AND started_at < ? ORDER BY started_at, id`, ms(from), ms(to))
}
