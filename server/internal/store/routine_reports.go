package store

import (
	"context"

	"acorn/internal/domain"
)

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

const KeepReports = 30

func (s *Store) AddRoutineReport(ctx context.Context, r domain.RoutineReport) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO routine_reports (id, routine_id, run_id, text, created_at) VALUES (?, ?, ?, ?, ?)`,
		r.ID, r.RoutineID, r.RunID, r.Text, ms(r.CreatedAt)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM routine_reports WHERE routine_id = ? AND id NOT IN
		(SELECT id FROM routine_reports WHERE routine_id = ? ORDER BY created_at DESC, id DESC LIMIT ?)`, r.RoutineID, r.RoutineID, KeepReports)
	return err
}

func (s *Store) RoutineReports(ctx context.Context, routineID string, limit int) ([]domain.RoutineReport, error) {
	if limit <= 0 {
		limit = KeepReports
	}
	return list(ctx, s.db, func(row scanner) (r domain.RoutineReport, err error) {
		err = row.Scan(&r.ID, &r.RoutineID, &r.RunID, &r.Text, asTime(&r.CreatedAt))
		return r, err
	}, `SELECT id, routine_id, run_id, text, created_at FROM routine_reports
		WHERE routine_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, routineID, limit)
}

func (s *Store) RoutineReportCounts(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	return out, each(ctx, s.db, func(row scanner) error {
		var id string
		var n int
		err := row.Scan(&id, &n)
		out[id] = n
		return err
	}, `SELECT routine_id, COUNT(*) FROM routine_reports GROUP BY routine_id`)
}

func (s *Store) ClearRoutineReports(ctx context.Context, routineID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM routine_reports WHERE routine_id = ?`, routineID)
	return err
}
