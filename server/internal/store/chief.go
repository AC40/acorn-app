package store

import (
	"context"
	"database/sql"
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

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ms(*t)
}

func timeOf(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromMs(v.Int64)
	return &t
}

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
	rows, err := s.db.QueryContext(ctx, `SELECT bot_id, is_on, work_list, brief_at, budget, quiet_from, quiet_to FROM chiefs `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ChiefSettings{}
	for rows.Next() {
		var c domain.ChiefSettings
		if err := rows.Scan(&c.BotID, &c.On, &c.WorkList, &c.BriefAt, &c.Budget, &c.QuietFrom, &c.QuietTo); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PutChief stores the settings of a bot.
func (s *Store) PutChief(ctx context.Context, c domain.ChiefSettings) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO chiefs (bot_id, is_on, work_list, brief_at, budget, quiet_from, quiet_to) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET is_on = excluded.is_on, work_list = excluded.work_list, brief_at = excluded.brief_at, budget = excluded.budget,
			quiet_from = excluded.quiet_from, quiet_to = excluded.quiet_to`, c.BotID, boolInt(c.On), boolInt(c.WorkList), c.BriefAt, c.Budget, c.QuietFrom, c.QuietTo)
	return err
}

const workCols = `id, bot_id, what, who, owner, due_at, day_only, note, source, state, closed, closed_at, created_at, updated_at, claim, claim_from, claim_state`

func scanWork(sc interface{ Scan(...any) error }) (w domain.WorkItem, err error) {
	var due, closed sql.NullInt64
	var created, updated int64
	err = sc.Scan(&w.ID, &w.BotID, &w.What, &w.Who, &w.Owner, &due, &w.DayOnly, &w.Note, &w.Source, &w.State, &w.Closed, &closed, &created, &updated, &w.Claim, &w.ClaimFrom, &w.ClaimState)
	w.Due, w.ClosedAt, w.CreatedAt, w.UpdatedAt = timeOf(due), timeOf(closed), fromMs(created), fromMs(updated)
	return w, notFound(err)
}

// PutWork stores a piece of work, new or changed.
func (s *Store) PutWork(ctx context.Context, w domain.WorkItem) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO work_items (`+workCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET what = excluded.what, who = excluded.who, owner = excluded.owner, due_at = excluded.due_at, day_only = excluded.day_only,
			note = excluded.note, source = excluded.source, state = excluded.state, closed = excluded.closed, closed_at = excluded.closed_at, updated_at = excluded.updated_at,
			claim = excluded.claim, claim_from = excluded.claim_from, claim_state = excluded.claim_state`,
		w.ID, w.BotID, w.What, w.Who, w.Owner, nullTime(w.Due), boolInt(w.DayOnly), w.Note, w.Source, w.State, w.Closed, nullTime(w.ClosedAt), ms(w.CreatedAt), ms(w.UpdatedAt), w.Claim, w.ClaimFrom, w.ClaimState)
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
	rows, err := s.db.QueryContext(ctx, `SELECT `+workCols+` FROM work_items `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.WorkItem{}
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// DeleteWork removes a piece of work for good.
func (s *Store) DeleteWork(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM work_items WHERE id = ?`, id))
}

const toldCols = `id, bot_id, title, text, why_now, work_id, act_by, state, reason, reminder, feedback, item_id, at`

func scanTold(sc interface{ Scan(...any) error }) (t domain.Told, err error) {
	var by sql.NullInt64
	var at int64
	err = sc.Scan(&t.ID, &t.BotID, &t.Title, &t.Text, &t.WhyNow, &t.WorkID, &by, &t.State, &t.Reason, &t.Reminder, &t.Feedback, &t.ItemID, &at)
	t.ActBy, t.At = timeOf(by), fromMs(at)
	return t, notFound(err)
}

// PutTold stores what the user was told or will be.
func (s *Store) PutTold(ctx context.Context, t domain.Told) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO told (`+toldCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET state = excluded.state, feedback = excluded.feedback, item_id = excluded.item_id`,
		t.ID, t.BotID, t.Title, t.Text, t.WhyNow, t.WorkID, nullTime(t.ActBy), t.State, t.Reason, boolInt(t.Reminder), t.Feedback, t.ItemID, ms(t.At))
	return err
}

// Told returns one of them.
func (s *Store) Told(ctx context.Context, id string) (domain.Told, error) {
	return scanTold(s.db.QueryRowContext(ctx, `SELECT `+toldCols+` FROM told WHERE id = ?`, id))
}

// ToldSince lists what a bot told or held since a time, the oldest first.
func (s *Store) ToldSince(ctx context.Context, botID string, since time.Time) ([]domain.Told, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+toldCols+` FROM told WHERE bot_id = ? AND at >= ? ORDER BY at`, botID, ms(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Told{}
	for rows.Next() {
		t, err := scanTold(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AddLesson stores what the user said about being told things.
func (s *Store) AddLesson(ctx context.Context, l domain.Lesson) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO lessons (id, bot_id, kind, text, created_at) VALUES (?, ?, ?, ?, ?)`, l.ID, l.BotID, l.Kind, l.Text, ms(l.CreatedAt))
	return err
}

// Lessons lists them, the newest first.
func (s *Store) Lessons(ctx context.Context, botID string, limit int) ([]domain.Lesson, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, bot_id, kind, text, created_at FROM lessons WHERE bot_id = ? ORDER BY created_at DESC LIMIT ?`, botID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Lesson{}
	for rows.Next() {
		var l domain.Lesson
		var at int64
		if err := rows.Scan(&l.ID, &l.BotID, &l.Kind, &l.Text, &at); err != nil {
			return nil, err
		}
		l.CreatedAt = fromMs(at)
		out = append(out, l)
	}
	return out, rows.Err()
}

// DeleteLesson removes one.
func (s *Store) DeleteLesson(ctx context.Context, botID, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM lessons WHERE bot_id = ? AND id = ?`, botID, id))
}
