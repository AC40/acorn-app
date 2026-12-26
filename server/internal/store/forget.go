package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"acorn/internal/domain"
)

// forgottenMigration keeps what the user told a bot to forget. The words are
// sealed like a secret: a list of forgotten things must not be the place
// where they can still be read.
const forgottenMigration = `
CREATE TABLE forgotten (
	id      TEXT PRIMARY KEY,
	bot_id  TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	words   BLOB NOT NULL,
	items   TEXT NOT NULL,
	turn_id TEXT NOT NULL,
	at      INTEGER NOT NULL
);
CREATE INDEX forgotten_bot ON forgotten(bot_id);
`

// Forgotten is one thing the user told a bot to forget. The chat keeps the
// messages for the user; the bot no longer gets to see the words in what is
// older than At, or belongs to the turn in which it was forgotten.
type Forgotten struct {
	ID, BotID string
	Words     []string
	Items     []string // messages that are hidden as a whole
	TurnID    string
	At        time.Time
}

// AddForgotten stores one.
func (s *Store) AddForgotten(ctx context.Context, f Forgotten) error {
	sealed, err := s.seal(domain.MustJSON(domain.NonNil(f.Words)))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO forgotten (id, bot_id, words, items, turn_id, at) VALUES (?, ?, ?, ?, ?, ?)`,
		f.ID, f.BotID, sealed, toJSON(domain.NonNil(f.Items)), f.TurnID, ms(f.At))
	return err
}

// ForgottenBy lists what a bot was told to forget.
func (s *Store) ForgottenBy(ctx context.Context, botID string) ([]Forgotten, error) {
	return list(ctx, s.db, func(row scanner) (f Forgotten, err error) {
		var sealed []byte
		if err := row.Scan(&f.ID, &f.BotID, &sealed, asJSON(&f.Items), &f.TurnID, asTime(&f.At)); err != nil {
			return f, rowErr("forgotten", f.ID, err)
		}
		plain, err := s.open(sealed)
		if err != nil {
			return f, err
		}
		return f, json.Unmarshal(plain, &f.Words)
	}, `SELECT id, bot_id, words, items, turn_id, at FROM forgotten WHERE bot_id = ? ORDER BY at`, botID)
}

// wipeColumn is a text that Acorn or a bot wrote, and that a bot reads again.
type wipeColumn struct {
	what, table, column, where string
	wipe                       func(value string, clean cleaner) (string, bool, error)
}

// cleaner takes words out of a text, and says whether they were in it.
type cleaner func(string) (string, bool)

// plain is for a column that is one text.
func plain(value string, clean cleaner) (string, bool, error) {
	s, ok := clean(value)
	return s, ok, nil
}

// wipeJSON cleans the texts in a JSON column, and never the form around them.
func wipeJSON[T any](texts func(*T) []*string) func(string, cleaner) (string, bool, error) {
	return func(value string, clean cleaner) (string, bool, error) {
		var v T
		if err := json.Unmarshal([]byte(value), &v); err != nil {
			return "", false, err
		}
		changed := false
		for _, t := range texts(&v) {
			if s, ok := clean(*t); ok {
				*t, changed = s, true
			}
		}
		return rawJSON(v), changed, nil
	}
}

func pastTexts(p *pastRows) (out []*string) {
	for i := range *p {
		for j := range (*p)[i] {
			out = append(out, &(*p)[i][j])
		}
	}
	return out
}

func listTexts(l *[]string) (out []*string) {
	for i := range *l {
		out = append(out, &(*l)[i])
	}
	return out
}

func sourceTexts(s *sourceRow) []*string { return append(listTexts(&s.Senders), &s.Label) }

// The same words of the user in the chat are not here: they stay as they are.
var wipeColumns = []wipeColumn{
	{"memory", "memories", "content", "bot_id = ?1 OR bot_id IS NULL", plain},
	{"memory", "memories", "past", "bot_id = ?1 OR bot_id IS NULL", wipeJSON(pastTexts)},
	{"work", "work_items", "what", "bot_id = ?1", plain},
	{"work", "work_items", "who", "bot_id = ?1", plain},
	{"work", "work_items", "note", "bot_id = ?1", plain},
	{"work", "work_items", "closed", "bot_id = ?1", plain},
	{"work", "work_items", "claim", "bot_id = ?1", plain},
	{"work", "work_items", "source", "bot_id = ?1", wipeJSON(sourceTexts)},
	{"work", "work_items", "claim_from", "bot_id = ?1", wipeJSON(sourceTexts)},
	{"told", "told", "title", "bot_id = ?1", plain},
	{"told", "told", "text", "bot_id = ?1", plain},
	{"told", "told", "why_now", "bot_id = ?1", plain},
	{"told", "lessons", "text", "bot_id = ?1", plain},
	{"task", "tasks", "title", "owner_id = ?1 OR worker_id = ?1", plain},
	{"task", "tasks", "prompt", "owner_id = ?1 OR worker_id = ?1", plain},
	{"task", "tasks", "result", "owner_id = ?1 OR worker_id = ?1", plain},
	{"task", "tasks", "error", "owner_id = ?1 OR worker_id = ?1", plain},
	{"task", "tasks", "activity", "owner_id = ?1 OR worker_id = ?1", plain},
	{"report", "routine_reports", "text", "routine_id IN (SELECT id FROM routines WHERE bot_id = ?1)", plain},
	{"run", "routine_runs", "senders", "routine_id IN (SELECT id FROM routines WHERE bot_id = ?1)", wipeJSON(listTexts)},
	{"mark", "outside_marks", "label", "bot_id = ?1", plain},
	{"mark", "outside_marks", "senders", "bot_id = ?1", wipeJSON(listTexts)},
	{"summary", "items", "text", "kind IN ('compaction', 'handoff') AND thread_id = (SELECT thread_id FROM bots WHERE id = ?1)", plain},
	{"news", "settings", "value", "key IN ('beside_news:' || ?1)", plain},
}

// Wipe passes everything a bot keeps for itself through clean and stores what
// comes back changed, also in the bin. It returns the ids of the changed
// rows by what they are.
func (s *Store) Wipe(ctx context.Context, botID string, clean cleaner) (map[string][]string, error) {
	out := map[string][]string{}
	return out, s.tx(ctx, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		for _, c := range wipeColumns {
			id := "id"
			switch c.table {
			case "settings":
				id = "key"
			case "outside_marks":
				id = "rowid"
			}
			type text struct{ key, value string }
			var changed []text
			if err := each(ctx, tx, func(row scanner) error {
				var t text
				if err := row.Scan(&t.key, &t.value); err != nil {
					return err
				}
				v, ok, err := c.wipe(t.value, clean)
				if ok {
					changed = append(changed, text{t.key, v})
				}
				return rowErr(c.table, t.key, err)
			}, `SELECT `+id+`, `+c.column+` FROM `+c.table+` WHERE (`+c.where+`) AND `+c.column+` <> ''`, botID); err != nil {
				return err
			}
			for _, t := range changed {
				if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE `+c.table+` SET `+c.column+` = ? WHERE `+id+` = ?`, t.value, t.key); err != nil {
					return err
				}
				if !seen[c.table+t.key] {
					seen[c.table+t.key] = true
					out[c.what] = append(out[c.what], t.key)
				}
			}
		}
		return nil
	})
}

// OthersRemember names the bots, besides one, whose own memory holds a text
// for which has says yes.
func (s *Store) OthersRemember(ctx context.Context, botID string, has func(string) bool) ([]string, error) {
	var out []string
	return out, each(ctx, s.db, func(row scanner) error {
		var h, text string
		var past domain.Past
		err := row.Scan(&h, &text, asPast(&past))
		if (len(out) == 0 || out[len(out)-1] != h) && (has(text) || slices.ContainsFunc(past, func(v domain.PastValue) bool { return has(v.String()) })) {
			out = append(out, h)
		}
		return err
	}, `SELECT b.handle, m.content, m.past FROM memories m JOIN bots b ON b.id = m.bot_id
		WHERE m.bot_id <> ? AND m.deleted_at IS NULL AND b.deleted_at IS NULL ORDER BY b.handle`, botID)
}
