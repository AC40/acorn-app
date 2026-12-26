package store

import (
	"context"
	"time"
)

// EndRule notes that a rule has ended. It stays so, also when the clock is
// set back or its task starts again.
func (s *Store) EndRule(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE approval_rules SET ended_at = ? WHERE id = ? AND ended_at IS NULL`, ms(at), id)
	return err
}

// endTaskRules ends the rules that were made for one task.
func endTaskRules(ctx context.Context, q queryer, taskID string, at time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE approval_rules SET ended_at = ?
		WHERE ended_at IS NULL AND ends IS NOT NULL AND json_extract(ends, '$.taskId') = ?`, ms(at), taskID)
	return err
}

// PruneEndedRules removes rules that ended before a time. They decide
// nothing any more, so they do not go to the deleted things.
func (s *Store) PruneEndedRules(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM approval_rules WHERE ended_at < ?`, ms(before))
	return err
}
