package store

import (
	"context"

	"acorn/internal/domain"
)

// routineOptionsMigration adds the optional settings of routines (one JSON
// value), what the server counts for them, how many runs a run stands for,
// and the reports a routine remembers.
const routineOptionsMigration = `
ALTER TABLE routines ADD COLUMN options TEXT NOT NULL DEFAULT '{}';
ALTER TABLE routines ADD COLUMN progress TEXT NOT NULL DEFAULT '{}';
ALTER TABLE routine_runs ADD COLUMN missed INTEGER NOT NULL DEFAULT 0;
CREATE TABLE routine_reports (
	id         TEXT PRIMARY KEY,
	routine_id TEXT NOT NULL,
	run_id     TEXT NOT NULL,
	text       TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX routine_reports_routine ON routine_reports(routine_id, created_at);
`

// KeepReports is how many reports of a routine are kept.
const KeepReports = 30

// AddRoutineReport stores a report and drops the oldest beyond KeepReports.
func (s *Store) AddRoutineReport(ctx context.Context, r domain.RoutineReport) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO routine_reports (id, routine_id, run_id, text, created_at) VALUES (?, ?, ?, ?, ?)`,
		r.ID, r.RoutineID, r.RunID, r.Text, ms(r.CreatedAt)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM routine_reports WHERE routine_id = ? AND id NOT IN
		(SELECT id FROM routine_reports WHERE routine_id = ? ORDER BY created_at DESC, id DESC LIMIT ?)`, r.RoutineID, r.RoutineID, KeepReports)
	return err
}

// RoutineReports lists the newest reports of a routine, newest first.
func (s *Store) RoutineReports(ctx context.Context, routineID string, limit int) ([]domain.RoutineReport, error) {
	if limit <= 0 {
		limit = KeepReports
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, routine_id, run_id, text, created_at FROM routine_reports
		WHERE routine_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, routineID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RoutineReport{}
	for rows.Next() {
		var r domain.RoutineReport
		var at int64
		if err := rows.Scan(&r.ID, &r.RoutineID, &r.RunID, &r.Text, &at); err != nil {
			return nil, err
		}
		r.CreatedAt = fromMs(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// RoutineReportCounts says how many reports each routine has.
func (s *Store) RoutineReportCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT routine_id, COUNT(*) FROM routine_reports GROUP BY routine_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ClearRoutineReports makes a routine forget what it reported.
func (s *Store) ClearRoutineReports(ctx context.Context, routineID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM routine_reports WHERE routine_id = ?`, routineID)
	return err
}
