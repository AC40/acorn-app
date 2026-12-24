package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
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
	sealed, err := s.sealer.Seal(domain.MustJSON(domain.NonNil(f.Words)))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO forgotten (id, bot_id, words, items, turn_id, at) VALUES (?, ?, ?, ?, ?, ?)`,
		f.ID, f.BotID, sealed, toJSON(domain.NonNil(f.Items)), f.TurnID, ms(f.At))
	return err
}

// ForgottenBy lists what a bot was told to forget.
func (s *Store) ForgottenBy(ctx context.Context, botID string) ([]Forgotten, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, bot_id, words, items, turn_id, at FROM forgotten WHERE bot_id = ? ORDER BY at`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Forgotten
	for rows.Next() {
		var f Forgotten
		var sealed []byte
		var items string
		var at int64
		if err := rows.Scan(&f.ID, &f.BotID, &sealed, &items, &f.TurnID, &at); err != nil {
			return nil, err
		}
		plain, err := s.sealer.Open(sealed)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(plain, &f.Words); err != nil {
			return nil, err
		}
		_ = fromJSON(items, &f.Items)
		f.At = fromMs(at)
		out = append(out, f)
	}
	return out, rows.Err()
}

// wipeColumn is a text that Acorn or a bot wrote, and that a bot reads again.
type wipeColumn struct{ what, table, column, where string }

// The same words of the user in the chat are not here: they stay as they are.
var wipeColumns = []wipeColumn{
	{"memory", "memories", "content", "bot_id = ?1 OR bot_id IS NULL"},
	{"memory", "memories", "past", "bot_id = ?1 OR bot_id IS NULL"},
	{"work", "work_items", "what", "bot_id = ?1"},
	{"work", "work_items", "who", "bot_id = ?1"},
	{"work", "work_items", "note", "bot_id = ?1"},
	{"work", "work_items", "closed", "bot_id = ?1"},
	{"work", "work_items", "claim", "bot_id = ?1"},
	{"told", "told", "title", "bot_id = ?1"},
	{"told", "told", "text", "bot_id = ?1"},
	{"told", "told", "why_now", "bot_id = ?1"},
	{"told", "lessons", "text", "bot_id = ?1"},
	{"task", "tasks", "prompt", "owner_id = ?1 OR worker_id = ?1"},
	{"task", "tasks", "result", "owner_id = ?1 OR worker_id = ?1"},
	{"summary", "items", "text", "kind IN ('compaction', 'handoff') AND thread_id = (SELECT thread_id FROM bots WHERE id = ?1)"},
	{"news", "settings", "value", "key IN ('beside_news:' || ?1)"},
}

// Wipe passes everything a bot keeps for itself through clean and stores what
// comes back changed, also in the bin. It returns the ids of the changed
// rows by what they are.
func (s *Store) Wipe(ctx context.Context, botID string, clean func(string) (string, bool)) (map[string][]string, error) {
	out := map[string][]string{}
	return out, s.tx(ctx, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		for _, c := range wipeColumns {
			id := "id"
			if c.table == "settings" {
				id = "key"
			}
			rows, err := tx.QueryContext(ctx, `SELECT `+id+`, `+c.column+` FROM `+c.table+` WHERE (`+c.where+`) AND `+c.column+` <> ''`, botID)
			if err != nil {
				return err
			}
			change := map[string]string{}
			var order []string
			for rows.Next() {
				var k, v string
				if err := rows.Scan(&k, &v); err != nil {
					rows.Close()
					return err
				}
				if n, ok := clean(v); ok {
					change[k] = n
					order = append(order, k)
				}
			}
			if err := rows.Close(); err != nil {
				return err
			}
			for _, k := range order {
				if _, err := tx.ExecContext(ctx, `UPDATE `+c.table+` SET `+c.column+` = ? WHERE `+id+` = ?`, change[k], k); err != nil {
					return err
				}
				if !seen[c.table+k] {
					seen[c.table+k] = true
					out[c.what] = append(out[c.what], k)
				}
			}
		}
		return nil
	})
}

// OthersRemember names the bots, besides one, whose own memory holds a text
// for which has says yes.
func (s *Store) OthersRemember(ctx context.Context, botID string, has func(string) bool) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.handle, m.content || ' ' || m.past FROM memories m JOIN bots b ON b.id = m.bot_id
		WHERE m.bot_id <> ? AND m.deleted_at IS NULL AND b.deleted_at IS NULL ORDER BY b.handle`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h, text string
		if err := rows.Scan(&h, &text); err != nil {
			return nil, err
		}
		if (len(out) == 0 || out[len(out)-1] != h) && has(text) {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

// EachMessage walks over the messages of a thread, the newest first, until f
// returns false.
func (s *Store) EachMessage(ctx context.Context, threadID string, f func(domain.Item) bool) error {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND kind IN ('`+strings.Join(searchKinds, "', '")+`') ORDER BY seq DESC`, threadID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return err
		}
		if !f(it) {
			return nil
		}
	}
	return rows.Err()
}
