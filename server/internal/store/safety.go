package store

import (
	"context"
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

// classMigration keeps the class of the tool with a request and a decision. The
// user can still make a rule from an old decision, and the preview of a rule
// tries it on the requests of the last weeks, so both get the class that their
// tool has.
const classMigration = `
ALTER TABLE approval_requests ADD COLUMN class TEXT;
ALTER TABLE auto_decisions ADD COLUMN class TEXT;
UPDATE approval_requests SET class = ` + classOfOldTool + `;
UPDATE auto_decisions SET class = ` + classOfOldTool + `;
`

const classOfOldTool = `CASE tool
	WHEN 'computer_shell' THEN '{"effect":"command"}'
	WHEN 'computer_applescript' THEN '{"effect":"script"}'
	WHEN 'bot_delete' THEN '{"effect":"deletes","asks":"always"}'
	WHEN 'email_send' THEN '{"effect":"sends","asks":"always"}'
	WHEN 'email_reply' THEN '{"effect":"sends","asks":"always"}'
	WHEN 'mail_send' THEN '{"effect":"sends","asks":"person"}'
	WHEN 'message_send' THEN '{"effect":"sends","asks":"person"}'
	WHEN 'mailbox_send' THEN '{"effect":"sends","asks":"person"}'
	WHEN 'mailbox_reply' THEN '{"effect":"sends","asks":"person"}'
	WHEN 'calendar_event_delete' THEN '{"effect":"deletes","asks":"person"}'
	WHEN 'reminder_delete' THEN '{"effect":"deletes","asks":"person"}'
END WHERE server = 'acorn'`

// sendersOf is the SQL for the senders in an old label, "Email from a, b".
func sendersOf(label string) string {
	return `json('[' || replace(json_quote(lower(substr(` + label + `, 12))), ', ', '","') || ']')`
}

// sourceOf is the SQL for the fields of an old label of a source.
func sourceOf(label string) string {
	return `CASE
	WHEN ` + label + ` = '' THEN '{}'
	WHEN ` + label + ` IN ('chat', 'user') THEN json_object('by', ` + label + `)
	WHEN ` + label + ` = 'a chat with the user, with details that can be from others' THEN json_object('by', 'chat_facts')
	WHEN substr(` + label + `, 1, 11) = 'Email from ' THEN json_object('by', 'others', 'senders', ` + sendersOf(label) + `)
	ELSE json_object('by', 'others', 'label', ` + label + `) END`
}

// sourcesMigration reads the labels in which the senders of mails were kept into
// fields. The marks get a new table: two mails can differ in their senders alone.
// The senders of a run stood in the fence behind the first line of its context.
var sourcesMigration = `
CREATE TABLE marks (
	session TEXT NOT NULL,
	bot_id  TEXT NOT NULL,
	turn_id TEXT NOT NULL,
	kind    TEXT NOT NULL,
	label   TEXT NOT NULL,
	senders TEXT NOT NULL DEFAULT '[]',
	at      INTEGER NOT NULL,
	PRIMARY KEY (session, kind, label, senders)
);
INSERT OR REPLACE INTO marks (session, bot_id, turn_id, kind, label, senders, at)
	SELECT session, bot_id, turn_id, kind, iif(mail, '', label), iif(mail, ` + sendersOf("label") + `, '[]'), at
	FROM (SELECT *, kind = 'mail' AND substr(label, 1, 11) = 'Email from ' AS mail FROM outside_marks) ORDER BY at;
DROP TABLE outside_marks;
ALTER TABLE marks RENAME TO outside_marks;

UPDATE work_items SET source = ` + sourceOf("source") + `, claim_from = ` + sourceOf("claim_from") + `;

ALTER TABLE routine_runs ADD COLUMN senders TEXT NOT NULL DEFAULT '[]';
UPDATE routine_runs SET senders = ` + sendersOf(`substr(old.fence, 1, instr(old.fence, '"') - 1)`) + ` FROM (
	SELECT id, substr(context, instr(context, char(10)) + 23) AS fence FROM (SELECT id, json_extract(data, '$.context') AS context FROM items WHERE kind = 'routine_run' AND json_valid(data))
	WHERE substr(context, instr(context, char(10)) + 1, 33) = '<outside-data source="Email from ') AS old
	WHERE old.id = routine_runs.item_id AND routine_runs.trigger_type = 'event';
`

// AddOutsideMark notes that a session read a source. Reading it again renews
// the time.
func (s *Store) AddOutsideMark(ctx context.Context, m domain.OutsideMark) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO outside_marks (session, bot_id, turn_id, kind, label, senders, at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(session, kind, label, senders) DO UPDATE SET at = excluded.at, turn_id = excluded.turn_id`,
		m.Session.String(), m.BotID, m.TurnID, m.Kind, m.Label, rawJSON(domain.NonNil(m.Senders)), ms(m.At))
	return err
}

// OutsideMarks lists what a session read after since, the oldest first.
func (s *Store) OutsideMarks(ctx context.Context, session domain.Session, since time.Time) ([]domain.OutsideMark, error) {
	return s.outsideMarks(ctx, `session = ? AND at >= ?`, session.String(), ms(since))
}

// OutsideMarksOfTurns lists what the sessions of a bot read in some turns.
func (s *Store) OutsideMarksOfTurns(ctx context.Context, botID string, turns []string) ([]domain.OutsideMark, error) {
	return s.outsideMarks(ctx, `bot_id = ? AND turn_id`+inList, botID, jsonList(turns))
}

func (s *Store) outsideMarks(ctx context.Context, where string, args ...any) ([]domain.OutsideMark, error) {
	return list(ctx, s.db, func(row scanner) (m domain.OutsideMark, err error) {
		var session string
		err = row.Scan(&session, &m.BotID, &m.TurnID, &m.Kind, &m.Label, asJSON(&m.Senders), asTime(&m.At))
		m.Session = domain.ParseSession(session)
		return m, err
	}, `SELECT session, bot_id, turn_id, kind, label, senders, at FROM outside_marks WHERE `+where+` ORDER BY at, label, senders`, args...)
}

// ClearOutsideMarks forgets the marks of a session that starts anew.
func (s *Store) ClearOutsideMarks(ctx context.Context, session domain.Session) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM outside_marks WHERE session = ?`, session.String())
	return err
}

// autoRead adds the thread item of the card, so that a client can go there.
const autoRead = autoCols + `, (SELECT NULLIF(r.item_id, '') FROM approval_requests r WHERE r.id = auto_decisions.request_id)`

const autoCols = `id, at, bot_id, thread_id, turn_id, kind, server, tool, title, summary, preview, input, risk, decision, decided_by,
	rule_id, reason, outside, request_id, overruled, made_rule, class`

// AddAutoDecision stores a decision that no person made.
func (s *Store) AddAutoDecision(ctx context.Context, d domain.AutoDecision) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO auto_decisions (`+autoCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, ms(d.At), d.BotID, d.ThreadID, d.TurnID, d.Kind, d.Server, d.Tool, d.Title, d.Summary, d.Preview, rawOrNull(d.Input), d.Risk,
		d.Decision, d.By, d.RuleID, d.Reason, toJSON(domain.NonNil(d.Outside)), d.RequestID, d.Overruled, d.MadeRule, toJSON(d.Class))
	return err
}

func scanAuto(row scanner) (d domain.AutoDecision, err error) {
	d.Outside = []string{}
	err = row.Scan(&d.ID, asTime(&d.At), &d.BotID, &d.ThreadID, &d.TurnID, &d.Kind, &d.Server, &d.Tool, &d.Title, &d.Summary, &d.Preview,
		(*[]byte)(&d.Input), &d.Risk, &d.Decision, &d.By, &d.RuleID, &d.Reason, asJSON(&d.Outside), &d.RequestID, &d.Overruled, &d.MadeRule, asJSON(&d.Class), &d.ItemID)
	return d, rowErr("decision", d.ID, err)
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
	return list(ctx, s.db, scanAuto, `SELECT `+autoRead+` FROM auto_decisions WHERE `+strings.Join(where, " AND ")+
		` ORDER BY at DESC, id DESC LIMIT ?`, append(args, f.Limit)...)
}

// SetAutoDecisionRule notes the rule the user made from a decision.
func (s *Store) SetAutoDecisionRule(ctx context.Context, id, ruleID string) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE auto_decisions SET made_rule = ? WHERE id = ?`, ruleID, id))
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
	var at *time.Time
	err := s.db.QueryRowContext(ctx, `SELECT MIN(at) FROM outside_marks WHERE kind = 'ever' AND ?1 IN ('', bot_id)`, botID).Scan(asOptionalTime(&at))
	return domain.Deref(at), at != nil, err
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
