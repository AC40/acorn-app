package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"acorn/internal/domain"
)

// What sessions have read from outside, and what Acorn decided by itself.
const safetyMigration = `
CREATE TABLE outside_marks (
	session TEXT NOT NULL,
	bot_id  TEXT NOT NULL,
	turn_id TEXT NOT NULL,
	kind    TEXT NOT NULL,
	label   TEXT NOT NULL,
	at      INTEGER NOT NULL,
	PRIMARY KEY (session, kind, label)
);
CREATE TABLE auto_decisions (
	id         TEXT PRIMARY KEY,
	at         INTEGER NOT NULL,
	bot_id     TEXT NOT NULL,
	thread_id  TEXT NOT NULL,
	turn_id    TEXT NOT NULL,
	kind       TEXT NOT NULL,
	server     TEXT NOT NULL,
	tool       TEXT NOT NULL,
	title      TEXT NOT NULL,
	summary    TEXT NOT NULL,
	preview    TEXT,
	input      TEXT,
	risk       TEXT NOT NULL,
	decision   TEXT NOT NULL,
	decided_by TEXT NOT NULL,
	rule_id    TEXT,
	reason     TEXT NOT NULL,
	outside    TEXT NOT NULL,
	request_id TEXT,
	overruled  INTEGER NOT NULL DEFAULT 0,
	made_rule  TEXT
);
CREATE INDEX auto_decisions_at ON auto_decisions (at DESC, id DESC);
CREATE INDEX auto_decisions_bot ON auto_decisions (bot_id, at DESC);
CREATE INDEX auto_decisions_request ON auto_decisions (request_id);
`

// everMigration notes that the bots of an older server have read text of
// others: from the beginning, because old marks were removed after a while,
// and nobody knows any more when it began.
const everMigration = `INSERT OR IGNORE INTO outside_marks (session, bot_id, turn_id, kind, label, at)
	SELECT DISTINCT 'ever:' || bot_id, bot_id, '', 'ever', '', 0 FROM outside_marks WHERE bot_id <> ''
	UNION SELECT DISTINCT 'ever:' || bot_id, bot_id, '', 'ever', '', 0 FROM auto_decisions WHERE bot_id <> '' AND outside NOT IN ('', '[]', 'null')
	UNION SELECT DISTINCT 'ever:' || bot_id, bot_id, '', 'ever', '', 0 FROM memories WHERE coalesce(bot_id, '') <> '' AND source = 'outside';`

// AddOutsideMark notes that a session read a source. Reading it again renews
// the time.
func (s *Store) AddOutsideMark(ctx context.Context, m domain.OutsideMark) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO outside_marks (session, bot_id, turn_id, kind, label, at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(session, kind, label) DO UPDATE SET at = excluded.at, turn_id = excluded.turn_id`,
		m.Session, m.BotID, m.TurnID, m.Kind, m.Label, ms(m.At))
	return err
}

// OutsideMarks lists what a session read after since, the oldest first.
func (s *Store) OutsideMarks(ctx context.Context, session string, since time.Time) ([]domain.OutsideMark, error) {
	return s.outsideMarks(ctx, `session = ? AND at >= ?`, session, ms(since))
}

// OutsideMarksOfTurns lists what the sessions of a bot read in some turns.
func (s *Store) OutsideMarksOfTurns(ctx context.Context, botID string, turns []string) ([]domain.OutsideMark, error) {
	if len(turns) == 0 {
		return nil, nil
	}
	args := []any{botID}
	for _, t := range turns {
		args = append(args, t)
	}
	return s.outsideMarks(ctx, `bot_id = ? AND turn_id IN (?`+strings.Repeat(", ?", len(turns)-1)+`)`, args...)
}

func (s *Store) outsideMarks(ctx context.Context, where string, args ...any) ([]domain.OutsideMark, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT session, bot_id, turn_id, kind, label, at FROM outside_marks
		WHERE `+where+` ORDER BY at, label`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.OutsideMark
	for rows.Next() {
		var m domain.OutsideMark
		var at int64
		if err := rows.Scan(&m.Session, &m.BotID, &m.TurnID, &m.Kind, &m.Label, &at); err != nil {
			return nil, err
		}
		m.At = fromMs(at)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ClearOutsideMarks forgets the marks of a session that starts anew.
func (s *Store) ClearOutsideMarks(ctx context.Context, session string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM outside_marks WHERE session = ?`, session)
	return err
}

// autoRead adds the thread item of the card, so that a client can go there.
const autoRead = autoCols + `, (SELECT r.item_id FROM approval_requests r WHERE r.id = auto_decisions.request_id)`

const autoCols = `id, at, bot_id, thread_id, turn_id, kind, server, tool, title, summary, preview, input, risk, decision, decided_by,
	rule_id, reason, outside, request_id, overruled, made_rule`

// AddAutoDecision stores a decision that no person made.
func (s *Store) AddAutoDecision(ctx context.Context, d domain.AutoDecision) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO auto_decisions (`+autoCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, ms(d.At), d.BotID, d.ThreadID, d.TurnID, d.Kind, d.Server, d.Tool, d.Title, d.Summary, nullStr(d.Preview), rawOrNull(d.Input), d.Risk,
		d.Decision, d.By, nullStr(d.RuleID), d.Reason, toJSON(domain.NonNil(d.Outside)), nullStr(d.RequestID), d.Overruled, nullStr(d.MadeRule))
	return err
}

func scanAuto(sc interface{ Scan(...any) error }) (domain.AutoDecision, error) {
	var d domain.AutoDecision
	var at int64
	var preview, input, rule, request, made, item sql.NullString
	var outside string
	if err := sc.Scan(&d.ID, &at, &d.BotID, &d.ThreadID, &d.TurnID, &d.Kind, &d.Server, &d.Tool, &d.Title, &d.Summary, &preview, &input,
		&d.Risk, &d.Decision, &d.By, &rule, &d.Reason, &outside, &request, &d.Overruled, &made, &item); err != nil {
		return d, notFound(err)
	}
	d.At = fromMs(at)
	d.Preview, d.RuleID, d.RequestID, d.MadeRule = strFromNull(preview), strFromNull(rule), strFromNull(request), strFromNull(made)
	if input.Valid && input.String != "" {
		d.Input = []byte(input.String)
	}
	if item.String != "" {
		d.ItemID = &item.String
	}
	d.Outside = []string{}
	_ = fromJSON(outside, &d.Outside)
	return d, nil
}

// AutoDecision returns one decision.
func (s *Store) AutoDecision(ctx context.Context, id string) (domain.AutoDecision, error) {
	return scanAuto(s.db.QueryRowContext(ctx, `SELECT `+autoRead+` FROM auto_decisions WHERE id = ?`, id))
}

// AutoDecisions lists decisions, the newest first. Those of deleted bots
// are left out.
func (s *Store) AutoDecisions(ctx context.Context, f domain.AutoDecisionFilter) ([]domain.AutoDecision, error) {
	where := []string{`NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = auto_decisions.bot_id AND b.deleted_at IS NOT NULL)`}
	var args []any
	add := func(cond string, a ...any) { where, args = append(where, cond), append(args, a...) }
	if f.BotID != "" {
		add(`bot_id = ?`, f.BotID)
	}
	if f.By != "" {
		add(`decided_by = ?`, f.By)
	}
	if f.Decision != "" {
		add(`decision = ?`, f.Decision)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		add(`(title LIKE ? ESCAPE '\' OR summary LIKE ? ESCAPE '\' OR preview LIKE ? ESCAPE '\' OR reason LIKE ? ESCAPE '\' OR server LIKE ? ESCAPE '\')`,
			like, like, like, like, like)
	}
	if f.Before != nil {
		add(`(at < ? OR (at = ? AND id < ?))`, ms(*f.Before), ms(*f.Before), f.BeforeID)
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+autoRead+` FROM auto_decisions WHERE `+strings.Join(where, " AND ")+
		` ORDER BY at DESC, id DESC LIMIT ?`, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AutoDecision{}
	for rows.Next() {
		d, err := scanAuto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetAutoDecisionRule notes the rule the user made from a decision.
func (s *Store) SetAutoDecisionRule(ctx context.Context, id, ruleID string) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE auto_decisions SET made_rule = ? WHERE id = ?`, ruleID, id))
}

// Overrule notes that the user allowed a request the reviewer had blocked.
// It returns ErrNotFound when the request is not such a one, or was allowed
// already.
func (s *Store) Overrule(ctx context.Context, requestID, by string, at time.Time) (domain.ApprovalRequest, error) {
	r, err := s.ApprovalRequest(ctx, requestID)
	if err != nil {
		return r, err
	}
	if r.State != domain.ApprovalDenied || domain.Deref(r.DecidedBy) != domain.DecidedByReviewer || r.OverruledBy != "" {
		return r, ErrNotFound
	}
	was := toJSON(r.ApprovalDetails)
	r.OverruledBy, r.State, r.DecidedAt = by, domain.ApprovalAllowed, &at
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkAffected(tx.ExecContext(ctx, `UPDATE approval_requests SET details = ?, state = ?, decided_at = ? WHERE id = ? AND state = ? AND details = ?`,
			toJSON(r.ApprovalDetails), r.State, ms(at), r.ID, domain.ApprovalDenied, was)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE auto_decisions SET overruled = 1 WHERE request_id = ?`, r.ID)
		return err
	})
	return r, err
}

// SetReview puts the reviewer's opinion on a card that still waits.
func (s *Store) SetReview(ctx context.Context, requestID string, rev domain.ApprovalReview) (domain.ApprovalRequest, error) {
	r, err := s.ApprovalRequest(ctx, requestID)
	if err != nil {
		return r, err
	}
	was := toJSON(r.ApprovalDetails)
	r.Review = &rev
	return r, checkAffected(s.db.ExecContext(ctx, `UPDATE approval_requests SET details = ? WHERE id = ? AND state = 'pending' AND details = ?`,
		toJSON(r.ApprovalDetails), r.ID, was))
}

// EverSession starts the session name of the note that a bot has read text of
// others at all (NoteOutside).
const EverSession = "ever:"

// NoteOutside keeps the first time a bot read text of others. It outlives
// the marks of its sessions: what the bot wrote down since then can hold
// such text.
func (s *Store) NoteOutside(ctx context.Context, botID string, at time.Time) error {
	if botID == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO outside_marks (session, bot_id, turn_id, kind, label, at) VALUES (?, ?, '', 'ever', '', ?)`,
		EverSession+botID, botID, ms(at))
	return err
}

// FirstOutside returns when a bot first read text of others ("" = any bot).
func (s *Store) FirstOutside(ctx context.Context, botID string) (time.Time, bool, error) {
	var at sql.NullInt64
	q, args := `SELECT MIN(at) FROM outside_marks WHERE kind = 'ever'`, []any{}
	if botID != "" {
		q, args = q+` AND bot_id = ?`, append(args, botID)
	}
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&at); err != nil || !at.Valid {
		return time.Time{}, false, err
	}
	return fromMs(at.Int64), true, nil
}

// PruneSafety removes decisions older than keep, and the marks of background
// tasks, which nobody goes on with. The marks of a chat and a group stay as
// long as their conversation.
func (s *Store) PruneSafety(ctx context.Context, decisionsBefore, marksBefore time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM auto_decisions WHERE at < ?`, ms(decisionsBefore)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM outside_marks WHERE at < ? AND instr(session, '#') > 0`, ms(marksBefore))
	return err
}
