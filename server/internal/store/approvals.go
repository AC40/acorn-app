package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

// --- rules ---

func scanRule(row scanner) (r domain.ApprovalRule, err error) {
	// An end that cannot be read is an error: without it the rule would
	// count for good.
	err = row.Scan(&r.ID, &r.BotID, asJSON(&r.Match), &r.Action, &r.Description, asTime(&r.CreatedAt), &r.Hits, asJSON(&r.Ends), asOptionalTime(&r.EndedAt))
	return r, rowErr("approval rule", r.ID, err)
}

const ruleCols = `id, bot_id, match, action, description, created_at, hits, ends, ended_at`

// liveRule leaves out deleted rules and those of deleted bots (trash.go).
const liveRule = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = approval_rules.bot_id AND b.deleted_at IS NOT NULL)`

// CreateRule stores a rule.
func (s *Store) CreateRule(ctx context.Context, r domain.ApprovalRule) error {
	return createRule(ctx, s.db, r)
}

func createRule(ctx context.Context, q queryer, r domain.ApprovalRule) error {
	_, err := q.ExecContext(ctx, `INSERT INTO approval_rules (`+ruleCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.BotID, toJSON(r.Match), r.Action, r.Description, ms(r.CreatedAt), r.Hits, jsonOrNull(r.Ends), msPtr(r.EndedAt))
	return err
}

// UpdateRule writes bot, match, action, description and end.
func (s *Store) UpdateRule(ctx context.Context, r domain.ApprovalRule) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE approval_rules SET bot_id = ?, match = ?, action = ?, description = ?, ends = ?, ended_at = ? WHERE id = ?`,
		r.BotID, toJSON(r.Match), r.Action, r.Description, jsonOrNull(r.Ends), msPtr(r.EndedAt), r.ID))
}

// Rule returns one rule.
func (s *Store) Rule(ctx context.Context, id string) (domain.ApprovalRule, error) {
	return scanRule(s.db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM approval_rules WHERE id = ? AND `+liveRule, id))
}

// Rules lists all rules, oldest first, also those that have ended.
func (s *Store) Rules(ctx context.Context) ([]domain.ApprovalRule, error) {
	return list(ctx, s.db, scanRule, `SELECT `+ruleCols+` FROM approval_rules WHERE `+liveRule+` ORDER BY created_at, id`)
}

// HitRule increments the hit counter of a rule.
func (s *Store) HitRule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE approval_rules SET hits = hits + 1 WHERE id = ?`, id)
	return err
}

// --- requests ---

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

// CreateApprovalRequest stores a request. Without ExpiresAt it waits until it
// is answered.
func (s *Store) CreateApprovalRequest(ctx context.Context, r domain.ApprovalRequest) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO approval_requests (`+requestCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.BotID, r.ThreadID, r.ItemID, r.TurnID, r.Title, r.Kind, r.Server, r.Tool, rawOrNull(r.Input),
		r.Preview, r.Risk, toJSON(domain.NonNil(r.Options)), r.State, r.DecidedBy, r.RuleID,
		r.Answer, ms(r.CreatedAt), msPtr(r.DecidedAt), ms(domain.Deref(r.ExpiresAt)), toJSON(r.Class), toJSON(r.ApprovalDetails))
	return err
}

// ResolveApprovalRequest moves a pending request to a final state and stores
// the rule that the answer makes (nil = none). It returns ErrNotFound, and
// keeps no rule, when the request is not pending anymore.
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

// changeRequest lets fn change the state, the time and the details of a
// request, and stores nothing when fn returns an error. All of it is one write
// transaction: of two changes at the same time the second sees the first.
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

// MarkAskedAgain notes that the user gave an ended request back to the bot.
// It returns ErrNotFound when the request is still open, was decided, or
// was given back before.
func (s *Store) MarkAskedAgain(ctx context.Context, id string, at time.Time) (domain.ApprovalRequest, error) {
	return s.changeRequest(ctx, id, func(_ *sql.Tx, r *domain.ApprovalRequest) error {
		if r.State != domain.ApprovalExpired && r.State != domain.ApprovalCancelled || r.AskedAgainAt != nil {
			return ErrNotFound
		}
		r.AskedAgainAt = &at
		return nil
	})
}

// Overrule notes that the user allowed a request the reviewer had blocked.
// It returns ErrNotFound when the request is not such a one, or was allowed
// already.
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

// SetReview puts the reviewer's opinion on a card that still waits.
func (s *Store) SetReview(ctx context.Context, requestID string, rev domain.ApprovalReview) (domain.ApprovalRequest, error) {
	return s.changeRequest(ctx, requestID, func(_ *sql.Tx, r *domain.ApprovalRequest) error {
		if r.State != domain.ApprovalPending {
			return ErrNotFound
		}
		r.Review = &rev
		return nil
	})
}

// ApprovalRequest returns one request.
func (s *Store) ApprovalRequest(ctx context.Context, id string) (domain.ApprovalRequest, error) {
	return scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM approval_requests WHERE id = ?`, id))
}

// ApprovalRequests lists requests in a state ("" = all), newest first.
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

// ExpireStaleApprovals ends pending requests left by a restart (nobody waits
// for them anymore) and returns them.
func (s *Store) ExpireStaleApprovals(ctx context.Context, at time.Time) ([]domain.ApprovalRequest, error) {
	return list(ctx, s.db, scanRequest, `UPDATE approval_requests SET state = ?, decided_at = ? WHERE state = ? RETURNING `+requestCols,
		domain.ApprovalCancelled, ms(at), domain.ApprovalPending)
}
