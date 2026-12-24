package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"acorn/internal/domain"
)

const routineCols = `id, bot_id, name, prompt, schedule, enabled, notify, created_by, last_run_at, next_run_at,
	last_status, created_at, updated_at, options, progress`

func scanRoutine(sc interface{ Scan(...any) error }) (domain.Routine, error) {
	var r domain.Routine
	var sched string
	var enabled int
	var last, next sql.NullInt64
	var status sql.NullString
	var created, updated int64
	var options, progress string
	if err := sc.Scan(&r.ID, &r.BotID, &r.Name, &r.Prompt, &sched, &enabled, &r.Notify, &r.CreatedBy,
		&last, &next, &status, &created, &updated, &options, &progress); err != nil {
		return r, notFound(err)
	}
	_ = fromJSON(sched, &r.Schedule)
	_ = fromJSON(options, &r.RoutineOptions)
	_ = fromJSON(progress, &r.RoutineProgress)
	r.Enabled = enabled != 0
	r.LastRunAt, r.NextRunAt = fromNullMs(last), fromNullMs(next)
	r.LastStatus = strFromNull(status)
	r.CreatedAt, r.UpdatedAt = fromMs(created), fromMs(updated)
	return r, nil
}

// liveRoutine leaves out deleted routines and those of deleted bots: they
// are kept for a while (see trash.go) but must neither show nor run.
const liveRoutine = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = routines.bot_id AND b.deleted_at IS NOT NULL)`

// CreateRoutine stores a routine.
func (s *Store) CreateRoutine(ctx context.Context, r domain.Routine) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO routines (`+routineCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.BotID, r.Name, r.Prompt, toJSON(r.Schedule), boolInt(r.Enabled), r.Notify, r.CreatedBy,
		msPtr(r.LastRunAt), msPtr(r.NextRunAt), nullStr(r.LastStatus), ms(r.CreatedAt), ms(r.UpdatedAt),
		toJSON(r.RoutineOptions), toJSON(r.RoutineProgress))
	return err
}

// UpdateRoutine writes all fields of r.
func (s *Store) UpdateRoutine(ctx context.Context, r domain.Routine) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE routines SET name = ?, prompt = ?, schedule = ?, enabled = ?,
		notify = ?, last_run_at = ?, next_run_at = ?, last_status = ?, updated_at = ?, options = ?, progress = ? WHERE id = ?`,
		r.Name, r.Prompt, toJSON(r.Schedule), boolInt(r.Enabled), r.Notify, msPtr(r.LastRunAt), msPtr(r.NextRunAt),
		nullStr(r.LastStatus), ms(r.UpdatedAt), toJSON(r.RoutineOptions), toJSON(r.RoutineProgress), r.ID))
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
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Routine{}
	for rows.Next() {
		r, err := scanRoutine(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// KeepRuns is how many runs of a routine are kept.
const KeepRuns = 50

const runCols = `id, routine_id, started_at, finished_at, status, item_id, scheduled_for, trigger_type, trigger_id, detail, reason, missed`

// runSelect adds the seq of the run's item (to open the thread at it).
const runSelect = runCols + `, (SELECT seq FROM items WHERE items.id = routine_runs.item_id)`

// CreateRoutineRun stores a run and drops the oldest finished runs beyond
// KeepRuns.
func (s *Store) CreateRoutineRun(ctx context.Context, r domain.RoutineRun) error {
	if r.Trigger == "" {
		r.Trigger = domain.TriggerSchedule
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO routine_runs (`+runCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.RoutineID, ms(r.StartedAt), msPtr(r.FinishedAt), r.Status, nullStr(r.ItemID), ms(r.ScheduledFor),
			r.Trigger, nullStr(r.TriggerID), nullStr(r.Detail), nullStr(r.Reason), r.Missed); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM routine_runs WHERE routine_id = ? AND status != 'running' AND id NOT IN
			(SELECT id FROM routine_runs WHERE routine_id = ? ORDER BY started_at DESC, id DESC LIMIT ?)`, r.RoutineID, r.RoutineID, KeepRuns)
		return err
	})
}

// UpdateRoutineRun writes the status, item, reason and end time of a run.
func (s *Store) UpdateRoutineRun(ctx context.Context, r domain.RoutineRun) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE routine_runs SET finished_at = ?, status = ?, item_id = ?, reason = ? WHERE id = ?`,
		msPtr(r.FinishedAt), r.Status, nullStr(r.ItemID), nullStr(r.Reason), r.ID))
}

func scanRun(sc interface{ Scan(...any) error }) (domain.RoutineRun, error) {
	var r domain.RoutineRun
	var started, sched int64
	var finished sql.NullInt64
	var item, trigID, detail, reason sql.NullString
	var seq sql.NullInt64
	if err := sc.Scan(&r.ID, &r.RoutineID, &started, &finished, &r.Status, &item, &sched, &r.Trigger, &trigID, &detail, &reason, &r.Missed, &seq); err != nil {
		return r, notFound(err)
	}
	r.StartedAt, r.ScheduledFor = fromMs(started), fromMs(sched)
	r.FinishedAt = fromNullMs(finished)
	r.ItemID = strFromNull(item)
	r.TriggerID, r.Detail, r.Reason = strFromNull(trigID), strFromNull(detail), strFromNull(reason)
	if seq.Valid {
		r.ItemSeq = &seq.Int64
	}
	return r, nil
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
	rows, err := s.db.QueryContext(ctx, `SELECT `+runSelect+`
		FROM routine_runs WHERE routine_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`, routineID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RoutineRun{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RunningRoutineIDs returns the routines with a run that has not ended.
func (s *Store) RunningRoutineIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT routine_id FROM routine_runs WHERE status = 'running'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// RunningRoutineRuns returns the runs that have not ended and do not wait
// for background tasks, oldest first.
func (s *Store) RunningRoutineRuns(ctx context.Context) ([]domain.RoutineRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+runSelect+` FROM routine_runs WHERE status = 'running'
		AND id NOT IN (SELECT run_id FROM tasks WHERE run_id != '' AND delivered_at IS NULL) ORDER BY started_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RoutineRun
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FailRunningRoutineRuns ends runs left running by a restart. A run that
// waits for background tasks goes on: the tasks go on too. A run that
// started after at belongs to this start of the server.
func (s *Store) FailRunningRoutineRuns(ctx context.Context, at time.Time, reason string, keep []string) error {
	raw, _ := json.Marshal(append([]string{}, keep...))
	_, err := s.db.ExecContext(ctx, `UPDATE routine_runs SET status = 'error', finished_at = ?, reason = ? WHERE status = 'running' AND started_at <= ?
		AND id NOT IN (SELECT run_id FROM tasks WHERE run_id != '' AND delivered_at IS NULL)
		AND id NOT IN (SELECT value FROM json_each(?))`, ms(at), reason, ms(at), string(raw))
	return err
}
