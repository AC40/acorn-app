package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"acorn/internal/domain"
)

// The tables of the chief of staff (package chief).
const chiefMigration = `
CREATE TABLE chiefs (
	bot_id     TEXT PRIMARY KEY REFERENCES bots(id) ON DELETE CASCADE,
	is_on      INTEGER NOT NULL,
	brief_at   TEXT NOT NULL,
	budget     INTEGER NOT NULL,
	quiet_from TEXT NOT NULL,
	quiet_to   TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE work_items (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	what       TEXT NOT NULL,
	who        TEXT NOT NULL,
	owner      TEXT NOT NULL,
	due_at     INTEGER,
	day_only   INTEGER NOT NULL,
	note       TEXT NOT NULL,
	source     TEXT NOT NULL,
	state      TEXT NOT NULL,
	closed     TEXT NOT NULL,
	closed_at  INTEGER,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX work_items_bot ON work_items(bot_id, state, due_at);
CREATE TABLE told (
	id       TEXT PRIMARY KEY,
	bot_id   TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	title    TEXT NOT NULL,
	text     TEXT NOT NULL,
	why_now  TEXT NOT NULL,
	work_id  TEXT NOT NULL,
	act_by   INTEGER,
	state    TEXT NOT NULL,
	reason   TEXT NOT NULL,
	reminder INTEGER NOT NULL,
	feedback TEXT NOT NULL DEFAULT '',
	item_id  TEXT NOT NULL,
	at       INTEGER NOT NULL
);
CREATE INDEX told_bot ON told(bot_id, at);
CREATE TABLE lessons (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	kind       TEXT NOT NULL,
	text       TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX lessons_bot ON lessons(bot_id, created_at);
`

// Chief returns the settings of a bot; false when it never had any.
func (s *Store) Chief(ctx context.Context, botID string) (domain.ChiefSettings, bool, error) {
	l, err := s.chiefs(ctx, `WHERE bot_id = ?`, botID)
	if err != nil || len(l) == 0 {
		return domain.ChiefSettings{BotID: botID}, false, err
	}
	return l[0], true, nil
}

// Chiefs returns the settings of all bots that have some.
func (s *Store) Chiefs(ctx context.Context) ([]domain.ChiefSettings, error) {
	return s.chiefs(ctx, `WHERE bot_id IN (SELECT id FROM bots WHERE deleted_at IS NULL)`)
}

func (s *Store) chiefs(ctx context.Context, where string, args ...any) ([]domain.ChiefSettings, error) {
	return list(ctx, s.db, func(row scanner) (c domain.ChiefSettings, err error) {
		err = row.Scan(&c.BotID, &c.On, &c.WorkList, &c.BriefAt, &c.Budget, &c.QuietFrom, &c.QuietTo)
		return c, err
	}, `SELECT bot_id, is_on, work_list, brief_at, budget, quiet_from, quiet_to FROM chiefs `+where, args...)
}

// PutChief stores the settings of a bot.
func (s *Store) PutChief(ctx context.Context, c domain.ChiefSettings) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO chiefs (bot_id, is_on, work_list, brief_at, budget, quiet_from, quiet_to) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET is_on = excluded.is_on, work_list = excluded.work_list, brief_at = excluded.brief_at, budget = excluded.budget,
			quiet_from = excluded.quiet_from, quiet_to = excluded.quiet_to`, c.BotID, c.On, c.WorkList, c.BriefAt, c.Budget, c.QuietFrom, c.QuietTo)
	return err
}

const workCols = `id, bot_id, what, who, owner, due_at, day_only, note, source, state, closed, closed_at, created_at, updated_at, claim, claim_from, claim_state, changed_by`

// sourceRow is a source as it is stored: its fields, and not the text for the apps.
type sourceRow domain.WorkSource

func scanWork(row scanner) (w domain.WorkItem, err error) {
	err = row.Scan(&w.ID, &w.BotID, &w.What, &w.Who, &w.Owner, asOptionalTime(&w.Due), &w.DayOnly, &w.Note, asJSON((*sourceRow)(&w.Source)), &w.State, &w.Closed,
		asOptionalTime(&w.ClosedAt), asTime(&w.CreatedAt), asTime(&w.UpdatedAt), &w.Claim, asJSON((*sourceRow)(&w.ClaimFrom)), &w.ClaimState, &w.ChangedBy)
	return w, rowErr("work item", w.ID, err)
}

// PutWork stores a new piece of work.
func (s *Store) PutWork(ctx context.Context, w domain.WorkItem) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO work_items (`+workCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.BotID, w.What, w.Who, w.Owner, msPtr(w.Due), w.DayOnly, w.Note, rawJSON(sourceRow(w.Source)), w.State, w.Closed, msPtr(w.ClosedAt), ms(w.CreatedAt), ms(w.UpdatedAt), w.Claim, rawJSON(sourceRow(w.ClaimFrom)), w.ClaimState, w.ChangedBy)
	return err
}

// ChangeWork stores a change of work that was read when its UpdatedAt was
// read. ErrConflict: somebody else has changed or deleted it since.
func (s *Store) ChangeWork(ctx context.Context, w domain.WorkItem, read time.Time) error {
	err := checkAffected(s.db.ExecContext(ctx, `UPDATE work_items SET what = ?, who = ?, owner = ?, due_at = ?, day_only = ?, note = ?, source = ?, state = ?, closed = ?, closed_at = ?,
		updated_at = ?, claim = ?, claim_from = ?, claim_state = ?, changed_by = ? WHERE id = ? AND updated_at = ?`,
		w.What, w.Who, w.Owner, msPtr(w.Due), w.DayOnly, w.Note, rawJSON(sourceRow(w.Source)), w.State, w.Closed, msPtr(w.ClosedAt),
		ms(w.UpdatedAt), w.Claim, rawJSON(sourceRow(w.ClaimFrom)), w.ClaimState, w.ChangedBy, w.ID, ms(read)))
	if errors.Is(err, ErrNotFound) {
		return ErrConflict
	}
	return err
}

// WorkAsked notes that the user was asked if work is over. It is no change of
// the work, so it leaves everything else as it is.
func (s *Store) WorkAsked(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE work_items SET claim_state = ? WHERE id = ? AND claim_state = ?`, domain.ClaimAsked, id, domain.ClaimedDone)
	return err
}

// Work returns one piece of work.
func (s *Store) Work(ctx context.Context, id string) (domain.WorkItem, error) {
	return scanWork(s.db.QueryRowContext(ctx, `SELECT `+workCols+` FROM work_items WHERE id = ?`, id))
}

// OpenWork lists what is open, the soonest due first, without a date last.
func (s *Store) OpenWork(ctx context.Context, botID string) ([]domain.WorkItem, error) {
	return s.work(ctx, `WHERE bot_id = ? AND state = 'open' ORDER BY due_at IS NULL, due_at, created_at LIMIT 300`, botID)
}

// ClosedWork lists what ended since a time, the newest first.
func (s *Store) ClosedWork(ctx context.Context, botID string, since time.Time) ([]domain.WorkItem, error) {
	return s.work(ctx, `WHERE bot_id = ? AND state <> 'open' AND closed_at >= ? ORDER BY closed_at DESC LIMIT 100`, botID, ms(since))
}

func (s *Store) work(ctx context.Context, where string, args ...any) ([]domain.WorkItem, error) {
	return list(ctx, s.db, scanWork, `SELECT `+workCols+` FROM work_items `+where, args...)
}

// DeleteWork removes a piece of work for good.
func (s *Store) DeleteWork(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM work_items WHERE id = ?`, id))
}

const toldCols = `id, bot_id, title, text, why_now, work_id, act_by, state, reason, reminder, feedback, item_id, at`

func scanTold(row scanner) (t domain.Told, err error) {
	err = row.Scan(&t.ID, &t.BotID, &t.Title, &t.Text, &t.WhyNow, &t.WorkID, asOptionalTime(&t.ActBy), &t.State, &t.Reason, &t.Reminder, &t.Feedback, &t.ItemID, asTime(&t.At))
	return t, rowErr("told", t.ID, err)
}

// PutTold stores what the user was told or will be.
func (s *Store) PutTold(ctx context.Context, t domain.Told) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO told (`+toldCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET state = excluded.state, feedback = excluded.feedback, item_id = excluded.item_id`,
		t.ID, t.BotID, t.Title, t.Text, t.WhyNow, t.WorkID, msPtr(t.ActBy), t.State, t.Reason, t.Reminder, t.Feedback, t.ItemID, ms(t.At))
	return err
}

// Told returns one of them.
func (s *Store) Told(ctx context.Context, id string) (domain.Told, error) {
	return scanTold(s.db.QueryRowContext(ctx, `SELECT `+toldCols+` FROM told WHERE id = ?`, id))
}

// ToldSince lists what a bot told or held since a time, the oldest first.
func (s *Store) ToldSince(ctx context.Context, botID string, since time.Time) ([]domain.Told, error) {
	return list(ctx, s.db, scanTold, `SELECT `+toldCols+` FROM told WHERE bot_id = ? AND at >= ? ORDER BY at`, botID, ms(since))
}

// AddLesson stores what the user said about being told things.
func (s *Store) AddLesson(ctx context.Context, l domain.Lesson) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO lessons (id, bot_id, kind, text, created_at) VALUES (?, ?, ?, ?, ?)`, l.ID, l.BotID, l.Kind, l.Text, ms(l.CreatedAt))
	return err
}

// SetFeedback stores what the user said about a message, and the lesson from
// it. Without a kind both are taken back.
func (s *Store) SetFeedback(ctx context.Context, toldID string, l domain.Lesson) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE told SET feedback = ? WHERE id = ?`, l.Kind, toldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM lessons WHERE id = ?`, l.ID); err != nil || l.Kind == "" {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO lessons (id, bot_id, kind, text, created_at) VALUES (?, ?, ?, ?, ?)`, l.ID, l.BotID, l.Kind, l.Text, ms(l.CreatedAt))
		return err
	})
}

// Lessons lists them, the newest first.
func (s *Store) Lessons(ctx context.Context, botID string, limit int) ([]domain.Lesson, error) {
	return list(ctx, s.db, func(row scanner) (l domain.Lesson, err error) {
		err = row.Scan(&l.ID, &l.BotID, &l.Kind, &l.Text, asTime(&l.CreatedAt))
		return l, err
	}, `SELECT id, bot_id, kind, text, created_at FROM lessons WHERE bot_id = ? ORDER BY created_at DESC LIMIT ?`, botID, limit)
}

// DeleteLesson removes one.
func (s *Store) DeleteLesson(ctx context.Context, botID, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM lessons WHERE bot_id = ? AND id = ?`, botID, id))
}
