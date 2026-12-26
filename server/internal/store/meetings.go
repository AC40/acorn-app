package store

import (
	"context"
	"database/sql"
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
	// Refused is how many tries to write a line down failed.
	Refused int `json:"refused,omitempty"`
	// AutoTitle: the title is Acorn's own and says nothing about the call.
	AutoTitle bool `json:"autoTitle,omitempty"`
	// Merged are speakers that the user put into another one: their label at
	// the source, and the id of the speaker who has their lines.
	Merged map[string]string `json:"merged,omitempty"`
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

func scanMeeting(row scanner) (r MeetingRecord, err error) {
	err = row.Scan(asMeeting(&r.Meeting), asJSON(&r.Work), &r.ClientID, &r.Rev, &r.Deleted)
	return r, rowErr("meeting", r.ID, err)
}

// asMeeting reads the column data. Its lists are never nil: clients get [].
func asMeeting(m *domain.Meeting) column {
	return func(raw any) error {
		err := asJSON(m)(raw)
		m.Speakers = domain.NonNil(m.Speakers)
		m.Notes.Actions, m.Notes.Chapters = domain.NonNil(m.Notes.Actions), domain.NonNil(m.Notes.Chapters)
		return err
	}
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
	return conflict(err)
}

// indexMeeting puts title and notes into the search.
func indexMeeting(ctx context.Context, tx *sql.Tx, n int64, m domain.Meeting) error {
	var acts strings.Builder
	for _, a := range m.Notes.Actions {
		acts.WriteString("\n" + a.Text + " " + a.Owner)
	}
	for i, body := range []string{m.Title, strings.TrimSpace(m.Notes.Summary + "\n" + m.Notes.Markdown + acts.String())} {
		if err := setMeetingText(ctx, tx, -(2*n + int64(i)), body); err != nil {
			return err
		}
	}
	return nil
}

// setMeetingText sets what the search finds under a row; an empty text is
// not found.
func setMeetingText(ctx context.Context, tx *sql.Tx, row int64, text string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM meetings_fts WHERE rowid = ?`, row); err != nil || text == "" {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO meetings_fts(rowid, body) VALUES (?, ?)`, row, text)
	return err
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

// MeetingPhase says which meetings a list holds; the zero value is all.
type MeetingPhase int

const (
	AnyPhase      MeetingPhase = iota
	OpenMeetings               // they are not over
	EndedMeetings              // they are over
)

// MeetingFilter narrows a list of meetings.
type MeetingFilter struct {
	BotID   string
	EventID string
	Phase   MeetingPhase
	State   domain.MeetingState
	// Unfinished: only those whose notes or transcript are being written.
	Unfinished bool
	Before     time.Time
	After      time.Time
	Limit      int
}

const endedStates = `('done', 'failed', 'cancelled')`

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
	switch f.Phase {
	case OpenMeetings:
		add("m.state NOT IN " + endedStates)
	case EndedMeetings:
		add("m.state IN " + endedStates)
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
	return list(ctx, s.db, scanMeeting, q, args...)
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
	return textSet(ctx, s.db, `SELECT id FROM meetings`)
}

// --- lines ---

const lineCols = `n, removed, id, key, speaker_id, start_ms, end_ms, text, final, edited`

// line is a line of a transcript as it is stored.
type line struct {
	domain.MeetingSegment
	n       int64
	removed bool
}

func scanLine(row scanner) (l line, err error) {
	err = row.Scan(&l.n, &l.removed, &l.ID, &l.Key, &l.SpeakerID, &l.StartMs, &l.EndMs, &l.Text, &l.Final, &l.Edited)
	return l, rowErr("line", l.ID, err)
}

// keeps reports that l stays as it is when g comes in for it: the user has
// put it right, or g says the same.
func (l line) keeps(g domain.MeetingSegment) bool {
	g.ID, g.Edited = l.ID, l.Edited
	return !l.removed && (l.Edited || l.MeetingSegment == g)
}

// writeLine stores l under its key, and gives it the id it has there.
func writeLine(ctx context.Context, tx *sql.Tx, meetingID string, l *line, rev int64) error {
	if err := tx.QueryRowContext(ctx, `INSERT INTO meeting_segments (id, meeting_id, key, speaker_id, start_ms, end_ms, text, final, edited, rev)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (meeting_id, key) DO UPDATE SET speaker_id = excluded.speaker_id, start_ms = excluded.start_ms, end_ms = excluded.end_ms,
			text = excluded.text, final = excluded.final, edited = excluded.edited, removed = 0, rev = excluded.rev
		RETURNING n, id`, domain.NewID(), meetingID, l.Key, l.SpeakerID, l.StartMs, l.EndMs, l.Text, l.Final, l.Edited, rev).Scan(&l.n, &l.ID); err != nil {
		return err
	}
	text := l.Text
	if !l.Final {
		text = ""
	}
	return setMeetingText(ctx, tx, l.n, text)
}

func dropLine(ctx context.Context, tx *sql.Tx, l line, rev int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE meeting_segments SET removed = 1, rev = ? WHERE n = ?`, rev, l.n); err != nil {
		return err
	}
	return setMeetingText(ctx, tx, l.n, "")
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
		if err := tx.QueryRowContext(ctx, `SELECT rev FROM meetings WHERE id = ?`, meetingID).Scan(&out.Rev); err != nil {
			return notFound(err)
		}
		next := out.Rev + 1
		stored, err := list(ctx, tx, scanLine, `SELECT `+lineCols+` FROM meeting_segments WHERE meeting_id = ?`, meetingID)
		if err != nil {
			return err
		}
		lines, gone := map[string]line{}, map[string]bool{}
		for _, l := range stored {
			lines[l.Key], gone[l.Key] = l, replace
		}
		for _, g := range segs {
			g.Text = strings.TrimSpace(g.Text)
			gone[g.Key] = g.Text == ""
			if g.Text == "" || lines[g.Key].keeps(g) {
				continue
			}
			l := line{MeetingSegment: g}
			if err := writeLine(ctx, tx, meetingID, &l, next); err != nil {
				return err
			}
			lines[g.Key] = l
			out.Segments = append(out.Segments, l.MeetingSegment)
		}
		for key, l := range lines {
			if !gone[key] || l.removed {
				continue
			}
			if err := dropLine(ctx, tx, l, next); err != nil {
				return err
			}
			out.Removed = append(out.Removed, l.ID)
		}
		if len(out.Segments)+len(out.Removed) > 0 {
			out.Rev = next
			if _, err := tx.ExecContext(ctx, `UPDATE meetings SET rev = ? WHERE id = ?`, next, meetingID); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM meeting_segments WHERE meeting_id = ? AND removed = 0`, meetingID).Scan(&out.Count)
	})
	return out, err
}

// EditSegment changes a line for the user.
func (s *Store) EditSegment(ctx context.Context, meetingID, id string, text, speakerID *string) (domain.MeetingSegment, int64, error) {
	var l line
	var rev int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if l, err = scanLine(tx.QueryRowContext(ctx, `SELECT `+lineCols+` FROM meeting_segments WHERE meeting_id = ? AND id = ? AND removed = 0`, meetingID, id)); err != nil {
			return err
		}
		if text != nil {
			l.Text = strings.TrimSpace(*text)
		}
		if speakerID != nil {
			l.SpeakerID = *speakerID
		}
		l.Edited, l.Final = true, true
		if err := tx.QueryRowContext(ctx, `UPDATE meetings SET rev = rev + 1 WHERE id = ? RETURNING rev`, meetingID).Scan(&rev); err != nil {
			return err
		}
		return writeLine(ctx, tx, meetingID, &l, rev)
	})
	return l.MeetingSegment, rev, err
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
	lines, err := list(ctx, s.db, scanLine, `SELECT `+lineCols+` FROM meeting_segments WHERE meeting_id = ? AND rev > ? ORDER BY start_ms, n`, meetingID, after)
	segs, removed = []domain.MeetingSegment{}, []string{}
	for _, l := range lines {
		switch {
		case !l.removed:
			segs = append(segs, l.MeetingSegment)
		case after > 0:
			removed = append(removed, l.ID)
		}
	}
	return segs, removed, rev, err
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
	hits, err := list(ctx, s.db, scanMeetingHit, `SELECT m.data, f.rowid, g.start_ms, snippet(meetings_fts, 0, '[[', ']]', '…', 18)
		FROM meetings_fts f
		LEFT JOIN meeting_segments g ON f.rowid > 0 AND g.n = f.rowid
		JOIN meetings m ON m.id = g.meeting_id OR (f.rowid < 0 AND m.n = (-f.rowid) / 2)
		WHERE meetings_fts MATCH ? AND m.deleted_at IS NULL`+where+`
		ORDER BY bm25(meetings_fts) * (CASE WHEN f.rowid < 0 THEN 2.0 ELSE 1.0 END), m.begin_at DESC LIMIT ?`, args...)
	return hits[:min(len(hits), limit)], len(hits) > limit, err
}

func scanMeetingHit(row scanner) (h domain.MeetingHit, err error) {
	var n int64
	err = row.Scan(asMeeting(&h.Meeting), &n, &h.AtMs, &h.Snippet)
	h.Meeting = h.Meeting.Listed()
	switch {
	case n > 0:
		h.Field = "transcript"
	case n%2 == 0:
		h.Field = "title"
	default:
		h.Field = "notes"
	}
	return h, rowErr("meeting", h.Meeting.ID, err)
}
