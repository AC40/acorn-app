package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

func scanRule(row scanner) (r domain.ApprovalRule, err error) {
	err = row.Scan(&r.ID, &r.BotID, asJSON(&r.Match), &r.Action, &r.Description, asTime(&r.CreatedAt), &r.Hits, asJSON(&r.Ends), asOptionalTime(&r.EndedAt))
	return r, rowErr("approval rule", r.ID, err)
}

const ruleCols = `id, bot_id, match, action, description, created_at, hits, ends, ended_at`

const liveRule = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = approval_rules.bot_id AND b.deleted_at IS NOT NULL)`

func (s *Store) CreateRule(ctx context.Context, r domain.ApprovalRule) error {
	return createRule(ctx, s.db, r)
}

func createRule(ctx context.Context, q queryer, r domain.ApprovalRule) error {
	_, err := q.ExecContext(ctx, `INSERT INTO approval_rules (`+ruleCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.BotID, toJSON(r.Match), r.Action, r.Description, ms(r.CreatedAt), r.Hits, jsonOrNull(r.Ends), msPtr(r.EndedAt))
	return err
}

func (s *Store) UpdateRule(ctx context.Context, r domain.ApprovalRule) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE approval_rules SET bot_id = ?, match = ?, action = ?, description = ?, ends = ?, ended_at = ? WHERE id = ?`,
		r.BotID, toJSON(r.Match), r.Action, r.Description, jsonOrNull(r.Ends), msPtr(r.EndedAt), r.ID))
}

func (s *Store) Rule(ctx context.Context, id string) (domain.ApprovalRule, error) {
	return scanRule(s.db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM approval_rules WHERE id = ? AND `+liveRule, id))
}

func (s *Store) Rules(ctx context.Context) ([]domain.ApprovalRule, error) {
	return list(ctx, s.db, scanRule, `SELECT `+ruleCols+` FROM approval_rules WHERE `+liveRule+` ORDER BY created_at, id`)
}

func (s *Store) HitRule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE approval_rules SET hits = hits + 1 WHERE id = ?`, id)
	return err
}

const requestCols = `id, bot_id, thread_id, item_id, turn_id, title, kind, server, tool, input, preview, risk,
	options, state, decided_by, rule_id, answer, created_at, decided_at, expires_at, class, details`

func scanRequest(row scanner) (r domain.ApprovalRequest, err error) {
	var expires time.Time
	r.Options = []domain.ApprovalOption{}
	err = row.Scan(&r.ID, &r.BotID, &r.ThreadID, &r.ItemID, &r.TurnID, &r.Title, &r.Kind, &r.Server, &r.Tool,
		(*[]byte)(&r.Input), &r.Preview, &r.Risk, asJSON(&r.Options), &r.State, &r.DecidedBy, &r.RuleID, &r.Answer,
		asTime(&r.CreatedAt), asOptionalTime(&r.DecidedAt), asTime(&expires), asJSON(&r.Class), asJSON(&r.ApprovalDetails))
	if !expires.IsZero() {
		r.ExpiresAt = &expires
	}
	return r, rowErr("approval request", r.ID, err)
}

func (s *Store) CreateApprovalRequest(ctx context.Context, r domain.ApprovalRequest) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO approval_requests (`+requestCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.BotID, r.ThreadID, r.ItemID, r.TurnID, r.Title, r.Kind, r.Server, r.Tool, rawOrNull(r.Input),
		r.Preview, r.Risk, toJSON(domain.NonNil(r.Options)), r.State, r.DecidedBy, r.RuleID,
		r.Answer, ms(r.CreatedAt), msPtr(r.DecidedAt), ms(domain.Deref(r.ExpiresAt)), toJSON(r.Class), toJSON(r.ApprovalDetails))
	return err
}

func (s *Store) ResolveApprovalRequest(ctx context.Context, r domain.ApprovalRequest, rule *domain.ApprovalRule) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkAffected(tx.ExecContext(ctx, `UPDATE approval_requests SET state = ?, decided_by = ?, rule_id = ?,
			answer = ?, decided_at = ?, details = ? WHERE id = ? AND state = 'pending'`,
			r.State, r.DecidedBy, r.RuleID, r.Answer, msPtr(r.DecidedAt), toJSON(r.ApprovalDetails), r.ID)); err != nil || rule == nil {
			return err
		}
		return createRule(ctx, tx, *rule)
	})
}

func (s *Store) changeRequest(ctx context.Context, id string, fn func(tx *sql.Tx, r *domain.ApprovalRequest) error) (r domain.ApprovalRequest, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if r, err = scanRequest(tx.QueryRowContext(ctx, `SELECT `+requestCols+` FROM approval_requests WHERE id = ?`, id)); err != nil {
			return err
		}
		if err := fn(tx, &r); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE approval_requests SET state = ?, decided_at = ?, details = ? WHERE id = ?`,
			r.State, msPtr(r.DecidedAt), toJSON(r.ApprovalDetails), id)
		return err
	})
	return r, err
}

func (s *Store) MarkAskedAgain(ctx context.Context, id string, at time.Time) (domain.ApprovalRequest, error) {
	return s.changeRequest(ctx, id, func(_ *sql.Tx, r *domain.ApprovalRequest) error {
		if r.State != domain.ApprovalExpired && r.State != domain.ApprovalCancelled || r.AskedAgainAt != nil {
			return ErrNotFound
		}
		r.AskedAgainAt = &at
		return nil
	})
}

func (s *Store) Overrule(ctx context.Context, requestID, by string, at time.Time) (domain.ApprovalRequest, error) {
	return s.changeRequest(ctx, requestID, func(tx *sql.Tx, r *domain.ApprovalRequest) error {
		if r.State != domain.ApprovalDenied || domain.Deref(r.DecidedBy) != domain.DecidedByReviewer || r.OverruledBy != "" {
			return ErrNotFound
		}
		r.OverruledBy, r.State, r.DecidedAt = by, domain.ApprovalAllowed, &at
		_, err := tx.ExecContext(ctx, `UPDATE auto_decisions SET overruled = 1 WHERE request_id = ?`, r.ID)
		return err
	})
}

func (s *Store) SetReview(ctx context.Context, requestID string, rev domain.ApprovalReview) (domain.ApprovalRequest, error) {
	return s.changeRequest(ctx, requestID, func(_ *sql.Tx, r *domain.ApprovalRequest) error {
		if r.State != domain.ApprovalPending {
			return ErrNotFound
		}
		r.Review = &rev
		return nil
	})
}

func (s *Store) ApprovalRequest(ctx context.Context, id string) (domain.ApprovalRequest, error) {
	return scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM approval_requests WHERE id = ?`, id))
}

func (s *Store) ApprovalRequests(ctx context.Context, state domain.ApprovalState, limit int) ([]domain.ApprovalRequest, error) {
	if limit <= 0 {
		limit = 200
	}
	q := `SELECT ` + requestCols + ` FROM approval_requests`
	args := []any{}
	if state != "" {
		q += ` WHERE state = ?`
		args = append(args, state)
	}
	args = append(args, limit)
	return list(ctx, s.db, scanRequest, q+` ORDER BY created_at DESC, id DESC LIMIT ?`, args...)
}

func (s *Store) ExpireStaleApprovals(ctx context.Context, at time.Time) ([]domain.ApprovalRequest, error) {
	return list(ctx, s.db, scanRequest, `UPDATE approval_requests SET state = ?, decided_at = ? WHERE state = ? RETURNING `+requestCols,
		domain.ApprovalCancelled, ms(at), domain.ApprovalPending)
}
