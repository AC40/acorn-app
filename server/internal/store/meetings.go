package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"acorn/internal/domain"
)

// meetingsMigration adds meetings. data is the meeting as clients see it,
// work what only the server needs (the joining bot, the step that failed).
// A line that went away keeps its row (removed), so that a client which was
// away learns of it. meetings_fts holds each line under the rowid of its
// segment, and title and notes under negative rowids.
const meetingsMigration = `
CREATE TABLE meetings (
	n          INTEGER PRIMARY KEY AUTOINCREMENT,
	id         TEXT NOT NULL UNIQUE,
	bot_id     TEXT NOT NULL,
	state      TEXT NOT NULL,
	client_id  TEXT,
	event_id   TEXT NOT NULL DEFAULT '',
	begin_at   INTEGER NOT NULL,
	data       TEXT NOT NULL,
	work       TEXT NOT NULL DEFAULT '{}',
	rev        INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	deleted_at INTEGER
);
CREATE INDEX meetings_begin ON meetings(begin_at);
CREATE INDEX meetings_state ON meetings(state);
CREATE UNIQUE INDEX meetings_client ON meetings(client_id) WHERE client_id IS NOT NULL;
CREATE TABLE meeting_segments (
	n          INTEGER PRIMARY KEY AUTOINCREMENT,
	id         TEXT NOT NULL UNIQUE,
	meeting_id TEXT NOT NULL,
	key        TEXT NOT NULL,
	speaker_id TEXT NOT NULL,
	start_ms   INTEGER NOT NULL,
	end_ms     INTEGER NOT NULL,
	text       TEXT NOT NULL,
	final      INTEGER NOT NULL,
	edited     INTEGER NOT NULL DEFAULT 0,
	removed    INTEGER NOT NULL DEFAULT 0,
	rev        INTEGER NOT NULL,
	UNIQUE (meeting_id, key)
);
CREATE INDEX meeting_segments_time ON meeting_segments(meeting_id, start_ms);
CREATE INDEX meeting_segments_rev ON meeting_segments(meeting_id, rev);
CREATE VIRTUAL TABLE meetings_fts USING fts5(body, tokenize='unicode61 remove_diacritics 2', prefix='2 3');
`

// MeetingWork is what only the server needs to know about a meeting.
type MeetingWork struct {
	// JoinerID is the bot at Attendee; JoinerGone: its data there is deleted.
	JoinerID   string `json:"joinerId,omitempty"`
	JoinerGone bool   `json:"joinerGone,omitempty"`
	// Tries counts how often a bot was sent.
	Tries int `json:"tries,omitempty"`
	// Retry is the step that "Try again" goes on with.
	Retry string `json:"retry,omitempty"`
	// ZeroMs is the time of the joiner's clock at which the audio starts.
	ZeroMs int64 `json:"zeroMs,omitempty"`
	// LastSeenAt is when the joiner last answered about this meeting.
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
	// Parts are the files of a recording and their full sizes.
	Parts map[string]MeetingPart `json:"parts,omitempty"`
	// PausedAt is when the pause that goes on now began.
	PausedAt *time.Time `json:"pausedAt,omitempty"`
	// NotesWish is how the user wants these notes to look.
	NotesWish string `json:"notesWish,omitempty"`
	// EventEnd is when the calendar says the call ends.
	EventEnd *time.Time `json:"eventEnd,omitempty"`
	// People are the invited, for the names in the notes.
	People []string `json:"people,omitempty"`
	// Captions: the speech recognition could not be used, the captions of
	// the call are.
	Captions bool `json:"captions,omitempty"`
	// CalUID is the booking at Cal.com.
	CalUID string `json:"calUid,omitempty"`
	// Told: the user got the news that it is over.
	Told bool `json:"told,omitempty"`
	// Refused is how many tries to write a line down failed, and why.
	Refused   int    `json:"refused,omitempty"`
	RefusedBy string `json:"refusedBy,omitempty"`
}

// MeetingPart is a file of a recording.
type MeetingPart struct {
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"contentType"`
}

// MeetingRecord is a meeting as it is stored.
type MeetingRecord struct {
	domain.Meeting
	Work     MeetingWork
	ClientID string
	Rev      int64
	Deleted  bool
}

const meetingCols = `m.data, m.work, COALESCE(m.client_id, ''), m.rev, m.deleted_at IS NOT NULL`

func scanMeeting(sc interface{ Scan(...any) error }) (MeetingRecord, error) {
	var r MeetingRecord
	var data, work string
	if err := sc.Scan(&data, &work, &r.ClientID, &r.Rev, &r.Deleted); err != nil {
		return r, notFound(err)
	}
	if err := json.Unmarshal([]byte(data), &r.Meeting); err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(work), &r.Work)
	r.Speakers = domain.NonNil(r.Speakers)
	r.Notes.Actions, r.Notes.Chapters = domain.NonNil(r.Notes.Actions), domain.NonNil(r.Notes.Chapters)
	return r, nil
}

// CreateMeeting stores a new meeting. ErrConflict: its client id is taken.
func (s *Store) CreateMeeting(ctx context.Context, r MeetingRecord) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO meetings (id, bot_id, state, client_id, event_id, begin_at, data, work, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.ID, r.BotID, r.State, domain.StrPtr(r.ClientID), r.EventID, ms(r.Begin()),
			toJSON(r.Meeting), toJSON(r.Work), ms(r.CreatedAt), ms(r.UpdatedAt))
		if err != nil {
			return err
		}
		n, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return indexMeeting(ctx, tx, n, r.Meeting)
	})
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// indexMeeting puts title and notes into the search.
func indexMeeting(ctx context.Context, tx *sql.Tx, n int64, m domain.Meeting) error {
	var acts strings.Builder
	for _, a := range m.Notes.Actions {
		acts.WriteString("\n" + a.Text + " " + a.Owner)
	}
	for i, body := range []string{m.Title, strings.TrimSpace(m.Notes.Summary + "\n" + m.Notes.Markdown + acts.String())} {
		row := -(2*n + int64(i))
		if _, err := tx.ExecContext(ctx, `DELETE FROM meetings_fts WHERE rowid = ?`, row); err != nil {
			return err
		}
		if body != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO meetings_fts(rowid, body) VALUES (?, ?)`, row, body); err != nil {
				return err
			}
		}
	}
	return nil
}

// SaveMeeting writes a meeting that exists.
func (s *Store) SaveMeeting(ctx context.Context, r MeetingRecord) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT n FROM meetings WHERE id = ?`, r.ID).Scan(&n); err != nil {
			return notFound(err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE meetings SET bot_id = ?, state = ?, event_id = ?, begin_at = ?, data = ?, work = ?, updated_at = ? WHERE n = ?`,
			r.BotID, r.State, r.EventID, ms(r.Begin()), toJSON(r.Meeting), toJSON(r.Work), ms(r.UpdatedAt), n); err != nil {
			return err
		}
		return indexMeeting(ctx, tx, n, r.Meeting)
	})
}

// Meeting returns a meeting that is not deleted.
func (s *Store) Meeting(ctx context.Context, id string) (MeetingRecord, error) {
	return scanMeeting(s.db.QueryRowContext(ctx, `SELECT `+meetingCols+` FROM meetings m WHERE m.id = ? AND m.deleted_at IS NULL`, id))
}

// AnyMeeting returns a meeting, also a deleted one (Deleted).
func (s *Store) AnyMeeting(ctx context.Context, id string) (MeetingRecord, error) {
	return scanMeeting(s.db.QueryRowContext(ctx, `SELECT `+meetingCols+` FROM meetings m WHERE m.id = ?`, id))
}

// MeetingByClient returns the meeting a device made under its own id.
func (s *Store) MeetingByClient(ctx context.Context, clientID string) (MeetingRecord, error) {
	return scanMeeting(s.db.QueryRowContext(ctx, `SELECT `+meetingCols+` FROM meetings m WHERE m.client_id = ?`, clientID))
}

// MeetingFilter narrows a list of meetings.
type MeetingFilter struct {
	BotID   string
	EventID string
	Open    bool // only those that are not over
	Ended   bool // only those that are over
	State   string
	// Unfinished: only those whose notes or transcript are being written.
	Unfinished bool
	Before     time.Time
	After      time.Time
	Limit      int
}

const openStates = `('done', 'failed', 'cancelled')`

// Meetings lists meetings, newest first.
func (s *Store) Meetings(ctx context.Context, f MeetingFilter) ([]MeetingRecord, error) {
	conds, args := []string{"m.deleted_at IS NULL"}, []any{}
	add := func(c string, a ...any) { conds, args = append(conds, c), append(args, a...) }
	if f.BotID != "" {
		add("m.bot_id = ?", f.BotID)
	}
	if f.EventID != "" {
		add("m.event_id = ?", f.EventID)
	}
	if f.Open {
		add("m.state NOT IN " + openStates)
	}
	if f.Ended {
		add("m.state IN " + openStates)
	}
	if f.State != "" {
		add("m.state = ?", f.State)
	}
	if f.Unfinished {
		add("(json_extract(m.data, '$.notes.state') = 'writing' OR json_extract(m.data, '$.transcript.state') = 'working')")
	}
	if !f.Before.IsZero() {
		add("m.begin_at < ?", ms(f.Before))
	}
	if !f.After.IsZero() {
		add("m.begin_at >= ?", ms(f.After))
	}
	q := `SELECT ` + meetingCols + ` FROM meetings m WHERE ` + strings.Join(conds, " AND ") + ` ORDER BY m.begin_at DESC, m.n DESC`
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MeetingRecord{}
	for rows.Next() {
		r, err := scanMeeting(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteMeeting puts a meeting among the deleted things.
func (s *Store) DeleteMeeting(ctx context.Context, id string, at time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE meetings SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`, ms(at), id))
}

// PurgeMeeting removes a deleted meeting for good. Its files are the
// caller's matter.
func (s *Store) PurgeMeeting(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT n FROM meetings WHERE id = ? AND deleted_at IS NOT NULL`, id).Scan(&n); err != nil {
			return notFound(err)
		}
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM meetings_fts WHERE rowid IN (SELECT n FROM meeting_segments WHERE meeting_id = ?)`, []any{id}},
			{`DELETE FROM meetings_fts WHERE rowid IN (?, ?)`, []any{-2 * n, -(2*n + 1)}},
			{`DELETE FROM meeting_segments WHERE meeting_id = ?`, []any{id}},
			{`DELETE FROM meetings WHERE n = ?`, []any{n}},
		} {
			if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// MeetingIDs returns the ids of all meetings, also of deleted ones.
func (s *Store) MeetingIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM meetings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// --- lines ---

const segmentCols = `id, key, speaker_id, start_ms, end_ms, text, final, edited`

func scanSegment(sc interface{ Scan(...any) error }) (domain.MeetingSegment, error) {
	var g domain.MeetingSegment
	err := sc.Scan(&g.ID, &g.Key, &g.SpeakerID, &g.StartMs, &g.EndMs, &g.Text, &g.Final, &g.Edited)
	return g, notFound(err)
}

// SegmentChange is what a write to a transcript did.
type SegmentChange struct {
	Segments []domain.MeetingSegment
	Removed  []string
	Rev      int64
	Count    int // lines of the transcript now
}

// PutSegments adds lines, or changes those with the same key. A line that
// the user has put right stays as it is. With replace, every other line of
// the meeting goes away. Lines with an empty text are removed.
func (s *Store) PutSegments(ctx context.Context, meetingID string, segs []domain.MeetingSegment, replace bool) (SegmentChange, error) {
	var out SegmentChange
	err := s.tx(ctx, func(tx *sql.Tx) error {
		out = SegmentChange{}
		if err := tx.QueryRowContext(ctx, `SELECT rev + 1 FROM meetings WHERE id = ?`, meetingID).Scan(&out.Rev); err != nil {
			return notFound(err)
		}
		type row struct {
			domain.MeetingSegment
			n       int64
			removed bool
		}
		have := map[string]row{}
		rows, err := tx.QueryContext(ctx, `SELECT n, removed, `+segmentCols+` FROM meeting_segments WHERE meeting_id = ?`, meetingID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.n, &r.removed, &r.ID, &r.Key, &r.SpeakerID, &r.StartMs, &r.EndMs, &r.Text, &r.Final, &r.Edited); err != nil {
				rows.Close()
				return err
			}
			have[r.Key] = r
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		drop := func(r row) error {
			if r.removed {
				return nil
			}
			if _, err := tx.ExecContext(ctx, `UPDATE meeting_segments SET removed = 1, rev = ? WHERE n = ?`, out.Rev, r.n); err != nil {
				return err
			}
			out.Removed = append(out.Removed, r.ID)
			_, err := tx.ExecContext(ctx, `DELETE FROM meetings_fts WHERE rowid = ?`, r.n)
			return err
		}
		seen := map[string]bool{}
		for _, g := range segs {
			g.Text = strings.TrimSpace(g.Text)
			seen[g.Key] = true
			old, known := have[g.Key]
			if g.Text == "" {
				if known {
					if err := drop(old); err != nil {
						return err
					}
				}
				continue
			}
			if known && !old.removed && (old.Edited || old.SpeakerID == g.SpeakerID && old.StartMs == g.StartMs && old.EndMs == g.EndMs && old.Text == g.Text && old.Final == g.Final) {
				continue
			}
			n := old.n
			if known {
				g.ID = old.ID
				if _, err := tx.ExecContext(ctx, `UPDATE meeting_segments SET speaker_id = ?, start_ms = ?, end_ms = ?, text = ?, final = ?, edited = 0, removed = 0, rev = ? WHERE n = ?`,
					g.SpeakerID, g.StartMs, g.EndMs, g.Text, g.Final, out.Rev, n); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM meetings_fts WHERE rowid = ?`, n); err != nil {
					return err
				}
			} else {
				g.ID = domain.NewID()
				res, err := tx.ExecContext(ctx, `INSERT INTO meeting_segments (id, meeting_id, key, speaker_id, start_ms, end_ms, text, final, rev) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					g.ID, meetingID, g.Key, g.SpeakerID, g.StartMs, g.EndMs, g.Text, g.Final, out.Rev)
				if err != nil {
					return err
				}
				if n, err = res.LastInsertId(); err != nil {
					return err
				}
				have[g.Key] = row{MeetingSegment: g, n: n}
			}
			if g.Final {
				if _, err := tx.ExecContext(ctx, `INSERT INTO meetings_fts(rowid, body) VALUES (?, ?)`, n, g.Text); err != nil {
					return err
				}
			}
			out.Segments = append(out.Segments, g)
		}
		if replace {
			for k, r := range have {
				if !seen[k] {
					if err := drop(r); err != nil {
						return err
					}
				}
			}
		}
		if len(out.Segments)+len(out.Removed) > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE meetings SET rev = ? WHERE id = ?`, out.Rev, meetingID); err != nil {
				return err
			}
		} else {
			out.Rev--
		}
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM meeting_segments WHERE meeting_id = ? AND removed = 0`, meetingID).Scan(&out.Count)
	})
	return out, err
}

// EditSegment changes a line for the user.
func (s *Store) EditSegment(ctx context.Context, meetingID, id string, text, speakerID *string) (domain.MeetingSegment, int64, error) {
	var g domain.MeetingSegment
	var rev int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if g, err = scanSegment(tx.QueryRowContext(ctx, `SELECT `+segmentCols+` FROM meeting_segments WHERE meeting_id = ? AND id = ? AND removed = 0`, meetingID, id)); err != nil {
			return err
		}
		if text != nil {
			g.Text = strings.TrimSpace(*text)
		}
		if speakerID != nil {
			g.SpeakerID = *speakerID
		}
		g.Edited = true
		if err := tx.QueryRowContext(ctx, `UPDATE meetings SET rev = rev + 1 WHERE id = ? RETURNING rev`, meetingID).Scan(&rev); err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRowContext(ctx, `UPDATE meeting_segments SET text = ?, speaker_id = ?, edited = 1, final = 1, rev = ? WHERE id = ? RETURNING n`, g.Text, g.SpeakerID, rev, id).Scan(&n); err != nil {
			return err
		}
		g.Final = true
		if _, err := tx.ExecContext(ctx, `DELETE FROM meetings_fts WHERE rowid = ?`, n); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO meetings_fts(rowid, body) VALUES (?, ?)`, n, g.Text)
		return err
	})
	return g, rev, err
}

// MoveSegments gives all lines of one speaker to another one.
func (s *Store) MoveSegments(ctx context.Context, meetingID, from, to string) (SegmentChange, error) {
	var out SegmentChange
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `UPDATE meetings SET rev = rev + 1 WHERE id = ? RETURNING rev`, meetingID).Scan(&out.Rev); err != nil {
			return notFound(err)
		}
		_, err := tx.ExecContext(ctx, `UPDATE meeting_segments SET speaker_id = ?, rev = ? WHERE meeting_id = ? AND speaker_id = ?`, to, out.Rev, meetingID, from)
		return err
	})
	if err != nil {
		return out, err
	}
	out.Segments, out.Removed, _, err = s.Segments(ctx, meetingID, out.Rev-1)
	return out, err
}

// Segments returns the lines of a transcript in the order of time. With
// after, only what changed since that revision, and what went away.
func (s *Store) Segments(ctx context.Context, meetingID string, after int64) (segs []domain.MeetingSegment, removed []string, rev int64, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT rev FROM meetings WHERE id = ?`, meetingID).Scan(&rev); err != nil {
		return nil, nil, 0, notFound(err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT removed, `+segmentCols+` FROM meeting_segments WHERE meeting_id = ? AND rev > ? ORDER BY start_ms, n`, meetingID, after)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	segs, removed = []domain.MeetingSegment{}, []string{}
	for rows.Next() {
		var g domain.MeetingSegment
		var gone bool
		if err := rows.Scan(&gone, &g.ID, &g.Key, &g.SpeakerID, &g.StartMs, &g.EndMs, &g.Text, &g.Final, &g.Edited); err != nil {
			return nil, nil, 0, err
		}
		switch {
		case !gone:
			segs = append(segs, g)
		case after > 0:
			removed = append(removed, g.ID)
		}
	}
	return segs, removed, rev, rows.Err()
}

// SearchMeetings finds words in titles, notes and transcripts, best first.
func (s *Store) SearchMeetings(ctx context.Context, query, botID string, limit int) ([]domain.MeetingHit, bool, error) {
	q := MessageQuery(query)
	if q == "" {
		return []domain.MeetingHit{}, false, nil
	}
	if limit <= 0 {
		limit = 30
	}
	limit = min(limit, 200)
	where, args := "", []any{q}
	if botID != "" {
		where, args = " AND m.bot_id = ?", append(args, botID)
	}
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, `SELECT `+meetingCols+`, f.rowid, g.start_ms, snippet(meetings_fts, 0, '[[', ']]', '…', 18)
		FROM meetings_fts f
		LEFT JOIN meeting_segments g ON f.rowid > 0 AND g.n = f.rowid
		JOIN meetings m ON m.id = g.meeting_id OR (f.rowid < 0 AND m.n = (-f.rowid) / 2)
		WHERE meetings_fts MATCH ? AND m.deleted_at IS NULL`+where+`
		ORDER BY bm25(meetings_fts) * (CASE WHEN f.rowid < 0 THEN 2.0 ELSE 1.0 END), m.begin_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []domain.MeetingHit{}
	for rows.Next() {
		var h domain.MeetingHit
		var data, work, client string
		var rev, row int64
		var deleted bool
		var at sql.NullInt64
		if err := rows.Scan(&data, &work, &client, &rev, &deleted, &row, &at, &h.Snippet); err != nil {
			return nil, false, err
		}
		if err := json.Unmarshal([]byte(data), &h.Meeting); err != nil {
			return nil, false, err
		}
		h.Meeting = h.Meeting.Listed()
		h.Meeting.Speakers = domain.NonNil(h.Meeting.Speakers)
		h.Meeting.Notes.Actions, h.Meeting.Notes.Chapters = domain.NonNil(h.Meeting.Notes.Actions), domain.NonNil(h.Meeting.Notes.Chapters)
		switch {
		case row > 0:
			h.Field = "transcript"
			if at.Valid {
				h.AtMs = &at.Int64
			}
		case row%2 == 0:
			h.Field = "title"
		default:
			h.Field = "notes"
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(out) > limit {
		return out[:limit], true, nil
	}
	return out, false, nil
}

// SealSetting stores a secret of a feature encrypted; "" removes it.
func (s *Store) SealSetting(ctx context.Context, key, value string) error {
	if value == "" {
		return s.SetSetting(ctx, key, "")
	}
	b, err := s.seal([]byte(value))
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, key, toJSON(b))
}

// OpenSetting reads what SealSetting stored ("" when there is nothing).
func (s *Store) OpenSetting(ctx context.Context, key string) (string, error) {
	raw, err := s.Setting(ctx, key)
	if err != nil || raw == "" {
		return "", err
	}
	var b []byte
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return "", err
	}
	v, err := s.open(b)
	return string(v), err
}
