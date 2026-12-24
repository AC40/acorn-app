package store

import (
	"context"
	"database/sql"
	"strings"

	"acorn/internal/domain"
)

// tasksMigration adds background tasks. A task's thread has task_id set and
// bot_id ”, like the thread of a group.
const tasksMigration = `
CREATE TABLE tasks (
	id              TEXT PRIMARY KEY,
	batch_id        TEXT NOT NULL,
	owner_id        TEXT NOT NULL,
	worker_id       TEXT NOT NULL,
	group_id        TEXT,
	thread_id       TEXT NOT NULL UNIQUE,
	card_item_id    TEXT NOT NULL DEFAULT '',
	kind            TEXT NOT NULL,
	title           TEXT NOT NULL,
	prompt          TEXT NOT NULL,
	with_chat       INTEGER NOT NULL DEFAULT 0,
	brain           TEXT,
	started_by      TEXT NOT NULL,
	report          TEXT NOT NULL,
	state           TEXT NOT NULL,
	result          TEXT,
	error           TEXT,
	exit_code       INTEGER,
	stopped_by      TEXT NOT NULL DEFAULT '',
	resumes         INTEGER NOT NULL DEFAULT 0,
	timeout_minutes INTEGER NOT NULL DEFAULT 0,
	activity        TEXT NOT NULL DEFAULT '',
	steps           INTEGER NOT NULL DEFAULT 0,
	origin_id       TEXT NOT NULL DEFAULT '',
	run_id          TEXT NOT NULL DEFAULT '',
	origin          TEXT NOT NULL DEFAULT '{}',
	created_at      INTEGER NOT NULL,
	updated_at      INTEGER NOT NULL,
	started_at      INTEGER,
	finished_at     INTEGER,
	delivered_at    INTEGER
);
CREATE INDEX tasks_state ON tasks(state, created_at);
CREATE INDEX tasks_owner ON tasks(owner_id, created_at);
CREATE INDEX tasks_batch ON tasks(batch_id);
CREATE INDEX tasks_origin ON tasks(origin_id) WHERE origin_id != '';
ALTER TABLE threads ADD COLUMN task_id TEXT;
`

const taskCols = `id, batch_id, owner_id, worker_id, group_id, thread_id, card_item_id, kind, title, prompt, with_chat, brain,
	started_by, report, state, result, error, exit_code, stopped_by, resumes, timeout_minutes, activity, steps, origin,
	created_at, updated_at, started_at, finished_at, delivered_at`

func scanTask(sc interface{ Scan(...any) error }) (domain.Task, error) {
	var t domain.Task
	var group, brain, result, errText sql.NullString
	var exit, started, finished, delivered sql.NullInt64
	var origin string
	var created, updated int64
	err := sc.Scan(&t.ID, &t.BatchID, &t.OwnerID, &t.WorkerID, &group, &t.ThreadID, &t.CardItemID, &t.Kind, &t.Title, &t.Prompt,
		&t.WithChat, &brain, &t.StartedBy, &t.Report, &t.State, &result, &errText, &exit, &t.StoppedBy, &t.Resumes,
		&t.TimeoutMinutes, &t.Activity, &t.Steps, &origin, &created, &updated, &started, &finished, &delivered)
	if err != nil {
		return t, notFound(err)
	}
	t.GroupID, t.Result, t.Error = strFromNull(group), strFromNull(result), strFromNull(errText)
	if brain.Valid && brain.String != "" {
		var b domain.Brain
		if fromJSON(brain.String, &b) == nil {
			t.Brain = &b
		}
	}
	if exit.Valid {
		c := int(exit.Int64)
		t.ExitCode = &c
	}
	_ = fromJSON(origin, &t.Origin)
	t.CreatedAt, t.UpdatedAt = fromMs(created), fromMs(updated)
	t.StartedAt, t.FinishedAt, t.DeliveredAt = fromNullMs(started), fromNullMs(finished), fromNullMs(delivered)
	return t, nil
}

func taskBrain(b *domain.Brain) any {
	if b == nil {
		return nil
	}
	return toJSON(b)
}

func intPtr(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

// CreateTasks stores the tasks of a batch and their threads, all or none.
func (s *Store) CreateTasks(ctx context.Context, ts []domain.Task) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, t := range ts {
			if _, err := tx.ExecContext(ctx, `INSERT INTO threads (id, bot_id, task_id, created_at) VALUES (?, '', ?, ?)`,
				t.ThreadID, t.ID, ms(t.CreatedAt)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO tasks (`+taskCols+`, origin_id, run_id)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				t.ID, t.BatchID, t.OwnerID, t.WorkerID, nullStr(t.GroupID), t.ThreadID, t.CardItemID, t.Kind, t.Title, t.Prompt,
				t.WithChat, taskBrain(t.Brain), t.StartedBy, t.Report, t.State, nullStr(t.Result), nullStr(t.Error), intPtr(t.ExitCode),
				t.StoppedBy, t.Resumes, t.TimeoutMinutes, t.Activity, t.Steps, toJSON(t.Origin), ms(t.CreatedAt), ms(t.UpdatedAt),
				msPtr(t.StartedAt), msPtr(t.FinishedAt), msPtr(t.DeliveredAt), t.Origin.ID, t.Origin.RunID); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateTask writes what changes while a task lives.
func (s *Store) UpdateTask(ctx context.Context, t domain.Task) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE tasks SET title = ?, report = ?, state = ?, result = ?, error = ?, exit_code = ?,
		stopped_by = ?, resumes = ?, activity = ?, steps = ?, updated_at = ?, started_at = ?, finished_at = ?, delivered_at = ? WHERE id = ?`,
		t.Title, t.Report, t.State, nullStr(t.Result), nullStr(t.Error), intPtr(t.ExitCode), t.StoppedBy, t.Resumes,
		t.Activity, t.Steps, ms(t.UpdatedAt), msPtr(t.StartedAt), msPtr(t.FinishedAt), msPtr(t.DeliveredAt), t.ID))
}

// Task returns one task.
func (s *Store) Task(ctx context.Context, id string) (domain.Task, error) {
	return scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
}

// TaskByThread returns the task that owns a thread.
func (s *Store) TaskByThread(ctx context.Context, threadID string) (domain.Task, error) {
	return scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE thread_id = ?`, threadID))
}

// TaskFilter selects tasks. Empty fields match everything.
type TaskFilter struct {
	BotID       string // owner or worker
	OwnerID     string
	WorkerID    string
	BatchID     string
	OriginID    string
	States      []string
	Undelivered bool // the owner has not read the result
	Live        bool // not the tasks of bots and groups that are deleted
	Limit       int
	OldestFirst bool
}

// Tasks lists tasks, newest first unless the filter says otherwise.
func (s *Store) Tasks(ctx context.Context, f TaskFilter) ([]domain.Task, error) {
	var conds []string
	var args []any
	add := func(c string, v ...any) { conds, args = append(conds, c), append(args, v...) }
	if f.BotID != "" {
		add(`(owner_id = ? OR worker_id = ?)`, f.BotID, f.BotID)
	}
	if f.OwnerID != "" {
		add(`owner_id = ?`, f.OwnerID)
	}
	if f.WorkerID != "" {
		add(`worker_id = ?`, f.WorkerID)
	}
	if f.BatchID != "" {
		add(`batch_id = ?`, f.BatchID)
	}
	if f.OriginID != "" {
		add(`origin_id = ?`, f.OriginID)
	}
	if f.Undelivered {
		add(`delivered_at IS NULL`)
	}
	if f.Live {
		add(`NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = owner_id AND b.deleted_at IS NOT NULL)`)
		add(`NOT EXISTS (SELECT 1 FROM groups g WHERE g.id = group_id AND g.deleted_at IS NOT NULL)`)
	}
	if len(f.States) > 0 {
		add(`state IN (?`+strings.Repeat(`,?`, len(f.States)-1)+`)`, anys(f.States)...)
	}
	q := `SELECT ` + taskCols + ` FROM tasks`
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	if f.OldestFirst {
		q += ` ORDER BY created_at, rowid`
	} else {
		q += ` ORDER BY created_at DESC, rowid DESC`
	}
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// DeleteTask removes a task with its thread and its agent sessions.
func (s *Store) DeleteTask(ctx context.Context, t domain.Task) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []struct {
			sql string
			arg any
		}{
			{`DELETE FROM items WHERE thread_id = ?`, t.ThreadID},
			{`DELETE FROM threads WHERE id = ?`, t.ThreadID},
			{`DELETE FROM runtime_sessions WHERE harness LIKE ?`, "%#" + t.ID},
			{`DELETE FROM tasks WHERE id = ?`, t.ID},
		} {
			if _, err := tx.ExecContext(ctx, q.sql, q.arg); err != nil {
				return err
			}
		}
		return nil
	})
}

// TaskUsage is the token use and cost of all turns of a task.
func (s *Store) TaskUsage(ctx context.Context, threadID string) (in, out int64, cost float64, err error) {
	var i, o sql.NullInt64
	var c sql.NullFloat64
	err = s.db.QueryRowContext(ctx, `SELECT SUM(input_tokens + cache_read_tokens + cache_write_tokens), SUM(output_tokens), SUM(cost_usd)
		FROM usage_records WHERE turn_id IN (SELECT id FROM turns WHERE thread_id = ?)`, threadID).Scan(&i, &o, &c)
	return i.Int64, o.Int64, c.Float64, err
}
