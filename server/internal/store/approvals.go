package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

// --- rules ---

func scanRule(sc interface{ Scan(...any) error }) (domain.ApprovalRule, error) {
	var r domain.ApprovalRule
	var bot sql.NullString
	var match string
	var created int64
	if err := sc.Scan(&r.ID, &bot, &match, &r.Action, &r.Description, &created, &r.Hits); err != nil {
		return r, notFound(err)
	}
	r.BotID = strFromNull(bot)
	_ = fromJSON(match, &r.Match)
	r.CreatedAt = fromMs(created)
	return r, nil
}

const ruleCols = `id, bot_id, match, action, description, created_at, hits`

// liveRule leaves out deleted rules and those of deleted bots (trash.go).
const liveRule = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = approval_rules.bot_id AND b.deleted_at IS NOT NULL)`

// CreateRule stores a rule.
func (s *Store) CreateRule(ctx context.Context, r domain.ApprovalRule) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO approval_rules (`+ruleCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.ID, nullStr(r.BotID), toJSON(r.Match), r.Action, r.Description, ms(r.CreatedAt), r.Hits)
	return err
}

// UpdateRule writes bot, match, action and description.
func (s *Store) UpdateRule(ctx context.Context, r domain.ApprovalRule) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE approval_rules SET bot_id = ?, match = ?, action = ?, description = ? WHERE id = ?`,
		nullStr(r.BotID), toJSON(r.Match), r.Action, r.Description, r.ID))
}

// Rule returns one rule.
func (s *Store) Rule(ctx context.Context, id string) (domain.ApprovalRule, error) {
	return scanRule(s.db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM approval_rules WHERE id = ? AND `+liveRule, id))
}

// Rules lists all rules, oldest first.
func (s *Store) Rules(ctx context.Context) ([]domain.ApprovalRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+ruleCols+` FROM approval_rules WHERE `+liveRule+` ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ApprovalRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HitRule increments the hit counter of a rule.
func (s *Store) HitRule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE approval_rules SET hits = hits + 1 WHERE id = ?`, id)
	return err
}

// --- requests ---

const requestCols = `id, bot_id, thread_id, item_id, turn_id, title, kind, server, tool, input, preview, risk,
	options, state, decided_by, rule_id, answer, created_at, decided_at, expires_at, details`

func scanRequest(sc interface{ Scan(...any) error }) (domain.ApprovalRequest, time.Time, error) {
	var r domain.ApprovalRequest
	var input, preview, decidedBy, rule, answer, details sql.NullString
	var options string
	var created, expires int64
	var decided sql.NullInt64
	if err := sc.Scan(&r.ID, &r.BotID, &r.ThreadID, &r.ItemID, &r.TurnID, &r.Title, &r.Kind, &r.Server, &r.Tool,
		&input, &preview, &r.Risk, &options, &r.State, &decidedBy, &rule, &answer, &created, &decided, &expires, &details); err != nil {
		return r, time.Time{}, notFound(err)
	}
	if input.Valid && input.String != "" {
		r.Input = []byte(input.String)
	}
	r.Preview, r.DecidedBy, r.RuleID, r.Answer = strFromNull(preview), strFromNull(decidedBy), strFromNull(rule), strFromNull(answer)
	r.Options = []domain.ApprovalOption{}
	_ = fromJSON(options, &r.Options)
	r.CreatedAt = fromMs(created)
	r.DecidedAt = fromNullMs(decided)
	if details.Valid {
		_ = fromJSON(details.String, &r.ApprovalDetails)
	}
	if expires == 0 {
		return r, time.Time{}, nil // waits until it is answered
	}
	at := fromMs(expires)
	r.ExpiresAt = &at
	return r, at, nil
}

// CreateApprovalRequest stores a request. A zero expiresAt means that it
// waits until it is answered.
func (s *Store) CreateApprovalRequest(ctx context.Context, r domain.ApprovalRequest, expiresAt time.Time) error {
	expires := int64(0)
	if !expiresAt.IsZero() {
		expires = ms(expiresAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO approval_requests (`+requestCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.BotID, r.ThreadID, r.ItemID, r.TurnID, r.Title, r.Kind, r.Server, r.Tool, rawOrNull(r.Input),
		nullStr(r.Preview), r.Risk, toJSON(domain.NonNil(r.Options)), r.State, nullStr(r.DecidedBy), nullStr(r.RuleID),
		nullStr(r.Answer), ms(r.CreatedAt), msPtr(r.DecidedAt), expires, toJSON(r.ApprovalDetails))
	return err
}

// SetApprovalItem links a request to its thread item.
func (s *Store) SetApprovalItem(ctx context.Context, id, itemID string) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE approval_requests SET item_id = ? WHERE id = ?`, itemID, id))
}

// ResolveApprovalRequest moves a pending request to a final state. It
// returns ErrNotFound when the request is not pending anymore.
func (s *Store) ResolveApprovalRequest(ctx context.Context, r domain.ApprovalRequest) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE approval_requests SET state = ?, decided_by = ?, rule_id = ?,
		answer = ?, decided_at = ?, details = ? WHERE id = ? AND state = 'pending'`,
		r.State, nullStr(r.DecidedBy), nullStr(r.RuleID), nullStr(r.Answer), msPtr(r.DecidedAt), toJSON(r.ApprovalDetails), r.ID))
}

// MarkAskedAgain notes that the user gave an ended request back to the bot.
// It returns ErrNotFound when the request is still open, was decided, or
// was given back before.
func (s *Store) MarkAskedAgain(ctx context.Context, id string, at time.Time) (domain.ApprovalRequest, error) {
	r, err := s.ApprovalRequest(ctx, id)
	if err != nil {
		return r, err
	}
	was := toJSON(r.ApprovalDetails)
	if r.AskedAgainAt != nil {
		return r, ErrNotFound
	}
	r.AskedAgainAt = &at
	return r, checkAffected(s.db.ExecContext(ctx, `UPDATE approval_requests SET details = ?
		WHERE id = ? AND state IN ('expired', 'cancelled') AND COALESCE(details, ?) = ?`, toJSON(r.ApprovalDetails), id, was, was))
}

// ApprovalRequest returns one request.
func (s *Store) ApprovalRequest(ctx context.Context, id string) (domain.ApprovalRequest, error) {
	r, _, err := scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM approval_requests WHERE id = ?`, id))
	return r, err
}

// ApprovalRequests lists requests in a state ("" = all), newest first.
func (s *Store) ApprovalRequests(ctx context.Context, state string, limit int) ([]domain.ApprovalRequest, error) {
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
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ApprovalRequest{}
	for rows.Next() {
		r, _, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ExpireStaleApprovals ends pending requests left by a restart (nobody waits
// for them anymore) and returns them.
func (s *Store) ExpireStaleApprovals(ctx context.Context, at time.Time) ([]domain.ApprovalRequest, error) {
	pending, err := s.ApprovalRequests(ctx, domain.ApprovalPending, 1000)
	if err != nil {
		return nil, err
	}
	var out []domain.ApprovalRequest
	for _, r := range pending {
		r.State = domain.ApprovalCancelled
		t := at
		r.DecidedAt = &t
		if err := s.ResolveApprovalRequest(ctx, r); err == nil {
			out = append(out, r)
		}
	}
	return out, nil
}
