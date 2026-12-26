package store

import (
	"context"
	"time"

	"acorn/internal/domain"
)

// ofLiveBot leaves out what deleted bots did.
const ofLiveBot = `NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = bot_id AND b.deleted_at IS NOT NULL)`

// EachRequestSince walks the approval cards since a time, the newest first.
// botID "" = all bots. fn must not use the store.
func (s *Store) EachRequestSince(ctx context.Context, botID string, since time.Time, fn func(domain.ApprovalRequest)) error {
	return each(ctx, s.db, func(row scanner) error {
		r, err := scanRequest(row)
		if err == nil {
			fn(r)
		}
		return err
	}, `SELECT `+requestCols+` FROM approval_requests
		WHERE created_at >= ? AND (? = '' OR bot_id = ?) AND `+ofLiveBot+` ORDER BY created_at DESC, id DESC`, ms(since), botID, botID)
}

// EachDecisionSince walks what was decided without a card since a time, the
// newest first. What the safety check blocked has a card: EachRequestSince.
func (s *Store) EachDecisionSince(ctx context.Context, botID string, since time.Time, fn func(domain.AutoDecision)) error {
	return each(ctx, s.db, func(row scanner) error {
		d, err := scanAuto(row)
		if err == nil {
			fn(d)
		}
		return err
	}, `SELECT `+autoRead+` FROM auto_decisions
		WHERE at >= ? AND request_id IS NULL AND (? = '' OR bot_id = ?) AND `+ofLiveBot+` ORDER BY at DESC, id DESC`, ms(since), botID, botID)
}
