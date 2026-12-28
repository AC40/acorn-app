package store

import (
	"context"
	"time"

	"acorn/internal/domain"
)

const ofLiveBot = `NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = bot_id AND b.deleted_at IS NOT NULL)`

func (s *Store) EachRequestSince(ctx context.Context, botID string, since time.Time, withoutStore func(domain.ApprovalRequest)) error {
	return each(ctx, s.db, func(row scanner) error {
		r, err := scanRequest(row)
		if err == nil {
			withoutStore(r)
		}
		return err
	}, `SELECT `+requestCols+` FROM approval_requests
		WHERE created_at >= ? AND (? = '' OR bot_id = ?) AND `+ofLiveBot+` ORDER BY created_at DESC, id DESC`, ms(since), botID, botID)
}

func (s *Store) EachDecisionSince(ctx context.Context, botID string, since time.Time, withoutStore func(domain.AutoDecision)) error {
	return each(ctx, s.db, func(row scanner) error {
		d, err := scanAuto(row)
		if err == nil {
			withoutStore(d)
		}
		return err
	}, `SELECT `+autoRead+` FROM auto_decisions
		WHERE at >= ? AND request_id IS NULL AND (? = '' OR bot_id = ?) AND `+ofLiveBot+` ORDER BY at DESC, id DESC`, ms(since), botID, botID)
}
