package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"acorn/internal/domain"
)

// trashMigration lets deleted things come back. Bots and groups were only
// marked deleted before; purge_at says when they go for good (NULL for those
// deleted before this version: they stay until the user removes them).
const trashMigration = `
ALTER TABLE bots ADD COLUMN purge_at INTEGER;
ALTER TABLE bots ADD COLUMN trash TEXT;
ALTER TABLE groups ADD COLUMN purge_at INTEGER;
ALTER TABLE routines ADD COLUMN deleted_at INTEGER;
ALTER TABLE memories ADD COLUMN deleted_at INTEGER;
ALTER TABLE approval_rules ADD COLUMN deleted_at INTEGER;
ALTER TABLE notifications ADD COLUMN deleted_at INTEGER;
ALTER TABLE notifications ADD COLUMN snoozed_until INTEGER;
ALTER TABLE notifications ADD COLUMN returned_at INTEGER;
`

// KeepDeleted is how long deleted things can come back.
const KeepDeleted = 30 * 24 * time.Hour

// DeleteBot marks a bot deleted. Its thread, routines, rules and memories
// are kept but no longer listed, found or run, until PurgeBot.
func (s *Store) DeleteBot(ctx context.Context, id string, at time.Time, trash domain.BotTrash) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE bots SET deleted_at = ?, purge_at = ?, trash = ? WHERE id = ? AND deleted_at IS NULL`,
		ms(at), ms(at.Add(KeepDeleted)), toJSON(trash), id))
}

// DeletedBot is a bot in the trash.
type DeletedBot struct {
	domain.Bot
	Trash     domain.BotTrash
	DeletedAt time.Time
	PurgeAt   *time.Time
}

// DeletedBot returns a deleted bot by id.
func (s *Store) DeletedBot(ctx context.Context, id string) (DeletedBot, error) {
	var d DeletedBot
	err := s.db.QueryRowContext(ctx, `SELECT deleted_at, purge_at, trash FROM bots WHERE id = ? AND deleted_at IS NOT NULL`, id).
		Scan(asTime(&d.DeletedAt), asOptionalTime(&d.PurgeAt), asJSON(&d.Trash))
	if err != nil {
		return d, rowErr("deleted bot", id, err)
	}
	d.Bot, err = scanBot(s.db.QueryRowContext(ctx, `SELECT `+botCols+` FROM bots b WHERE b.id = ? AND b.deleted_at IS NOT NULL`, id))
	return d, err
}

// RestoreBot makes a deleted bot live again under handle. Tokens it had before
// stay without use.
func (s *Store) RestoreBot(ctx context.Context, id, handle string, at time.Time) error {
	err := checkAffected(s.db.ExecContext(ctx, `UPDATE bots SET deleted_at = NULL, purge_at = NULL, trash = NULL, token_gen = token_gen + 1, handle = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NOT NULL`, handle, ms(at), id))
	return conflict(err)
}

// purgeThread removes a thread with everything in it.
func purgeThread(ctx context.Context, tx *sql.Tx, threadID string) error {
	for _, q := range []string{
		`DELETE FROM items WHERE thread_id = ?`,
		`DELETE FROM turns WHERE thread_id = ?`,
		`DELETE FROM approval_requests WHERE thread_id = ?`,
		`DELETE FROM auto_decisions WHERE thread_id = ?`,
		`DELETE FROM threads WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, threadID); err != nil {
			return err
		}
	}
	return nil
}

// purgeTasks removes background tasks with their threads and agent sessions.
// column (owner_id or group_id) says whose id it is.
func purgeTasks(ctx context.Context, tx *sql.Tx, column, id string) error {
	tasks, err := list(ctx, tx, scanTask, `SELECT `+taskCols+` FROM tasks WHERE `+column+` = ?`, id)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if err := purgeTask(ctx, tx, t.ID, t.ThreadID); err != nil {
			return err
		}
	}
	return nil
}

func purgeTask(ctx context.Context, tx *sql.Tx, id, threadID string) error {
	if err := purgeThread(ctx, tx, threadID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE harness LIKE ?`, "%#"+id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	return err
}

// purgePageData removes the collections and button runs of a bot's pages.
func purgePageData(ctx context.Context, tx *sql.Tx, botID string) error {
	pages, err := list(ctx, tx, scanText, `SELECT id FROM pages WHERE bot_id = ?`, botID)
	if err != nil {
		return err
	}
	for _, p := range pages {
		if err := deletePageData(ctx, tx, p); err != nil {
			return err
		}
	}
	return nil
}

// PurgeBot removes a deleted bot and all that is only its own. It refuses
// (ErrNotFound) when the bot is live. Its usage records stay: they are part
// of the user's costs.
func (s *Store) PurgeBot(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var thread string
		if err := tx.QueryRowContext(ctx, `SELECT thread_id FROM bots WHERE id = ? AND deleted_at IS NOT NULL`, id).Scan(&thread); err != nil {
			return notFound(err)
		}
		if err := purgeThread(ctx, tx, thread); err != nil {
			return err
		}
		if err := purgeTasks(ctx, tx, "owner_id", id); err != nil {
			return err
		}
		if err := purgeSide(ctx, tx, `bot_id = ?`, id); err != nil {
			return err
		}
		if err := purgePageData(ctx, tx, id); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM routine_runs WHERE routine_id IN (SELECT id FROM routines WHERE bot_id = ?)`,
			`DELETE FROM routine_triggers WHERE routine_id IN (SELECT id FROM routines WHERE bot_id = ?)`,
			`DELETE FROM routine_reports WHERE routine_id IN (SELECT id FROM routines WHERE bot_id = ?)`,
			`DELETE FROM routines WHERE bot_id = ?`,
			`DELETE FROM memories WHERE bot_id = ?`,
			`DELETE FROM apple_grants WHERE bot_id = ?`,
			`DELETE FROM chiefs WHERE bot_id = ?`,
			`DELETE FROM work_items WHERE bot_id = ?`,
			`DELETE FROM told WHERE bot_id = ?`,
			`DELETE FROM lessons WHERE bot_id = ?`,
			`DELETE FROM instruction_versions WHERE bot_id = ?`,
			`DELETE FROM approval_rules WHERE bot_id = ?`,
			`DELETE FROM approval_requests WHERE bot_id = ?`,
			`DELETE FROM rule_suggestions WHERE bot_id = ?`,
			`DELETE FROM auto_decisions WHERE bot_id = ?`,
			`DELETE FROM outside_marks WHERE bot_id = ? AND kind <> 'ever'`,
			`DELETE FROM notifications WHERE bot_id = ?`,
			`DELETE FROM runtime_sessions WHERE bot_id = ?`,
			// Those with the bot in their name: fresh_session:<bot>, reactions_seen:<bot>@<group>.
			`DELETE FROM settings WHERE instr(key, ':' || ?) > 0`,
			`DELETE FROM page_versions WHERE page_id IN (SELECT id FROM pages WHERE bot_id = ?)`,
			`DELETE FROM pages WHERE bot_id = ?`,
			// What it did for a task of another bot stays with that task.
			`DELETE FROM turns WHERE bot_id = ? AND thread_id NOT IN (SELECT thread_id FROM tasks)`,
			`DELETE FROM bots WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteGroup marks a group deleted (its thread and items are kept until
// PurgeGroup).
func (s *Store) DeleteGroup(ctx context.Context, id string, at time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE groups SET deleted_at = ?, purge_at = ? WHERE id = ? AND deleted_at IS NULL`,
		ms(at), ms(at.Add(KeepDeleted)), id))
}

// DeletedGroup returns a deleted group.
func (s *Store) DeletedGroup(ctx context.Context, id string) (domain.Group, error) {
	return scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM groups g WHERE g.id = ? AND g.deleted_at IS NOT NULL`, id))
}

// RestoreGroup makes a deleted group live again with these members.
func (s *Store) RestoreGroup(ctx context.Context, id string, members []string, at time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE groups SET deleted_at = NULL, purge_at = NULL, member_ids = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NOT NULL`, toJSON(domain.NonNil(members)), ms(at), id))
}

// PurgeGroup removes a deleted group with its thread. Its bots stay.
func (s *Store) PurgeGroup(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var thread string
		if err := tx.QueryRowContext(ctx, `SELECT thread_id FROM groups WHERE id = ? AND deleted_at IS NOT NULL`, id).Scan(&thread); err != nil {
			return notFound(err)
		}
		if err := purgeThread(ctx, tx, thread); err != nil {
			return err
		}
		if err := purgeTasks(ctx, tx, "group_id", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE harness LIKE ?`, "%@"+id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM groups WHERE id = ?`, id)
		return err
	})
}

// trashTables are the small things that are marked deleted in their row.
var trashTables = map[string]string{
	domain.DeletedRoutine: "routines", domain.DeletedMemory: "memories",
	domain.DeletedRule: "approval_rules", domain.DeletedNotification: "notifications",
	domain.DeletedMeeting: "meetings",
}

func (s *Store) mark(ctx context.Context, kind, id string, at time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE `+trashTables[kind]+` SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`, ms(at), id))
}

// DeleteRoutine marks a routine deleted; its triggers and runs are kept.
func (s *Store) DeleteRoutine(ctx context.Context, id string) error {
	return s.mark(ctx, domain.DeletedRoutine, id, domain.Now())
}

// DeleteRule marks a rule deleted.
func (s *Store) DeleteRule(ctx context.Context, id string) error {
	return s.mark(ctx, domain.DeletedRule, id, domain.Now())
}

// DeleteNotification marks a notification deleted.
func (s *Store) DeleteNotification(ctx context.Context, id string) error {
	return s.mark(ctx, domain.DeletedNotification, id, domain.Now())
}

// Unmark brings back a routine, memory, rule or notification.
func (s *Store) Unmark(ctx context.Context, kind, id string) error {
	table, ok := trashTables[kind]
	if !ok {
		return fmt.Errorf("store: %q cannot be restored", kind)
	}
	return checkAffected(s.db.ExecContext(ctx, `UPDATE `+table+` SET deleted_at = NULL WHERE id = ? AND deleted_at IS NOT NULL`, id))
}

// PurgeMarked removes a deleted routine, memory, rule or notification for good.
func (s *Store) PurgeMarked(ctx context.Context, kind, id string) error {
	table, ok := trashTables[kind]
	if !ok {
		return ErrNotFound
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkAffected(tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE id = ? AND deleted_at IS NOT NULL`, id)); err != nil {
			return err
		}
		if kind != domain.DeletedRoutine {
			return nil
		}
		for _, t := range []string{"routine_runs", "routine_triggers", "routine_reports"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+t+` WHERE routine_id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeletedThings lists everything that can come back, last deleted first.
// What belongs to a deleted bot is not listed: it comes back with the bot.
func (s *Store) DeletedThings(ctx context.Context) ([]domain.DeletedThing, error) {
	const ofLiveBot = `NOT EXISTS (SELECT 1 FROM bots d WHERE d.id = x.bot_id AND d.deleted_at IS NOT NULL)`
	const botName = `COALESCE((SELECT b.name FROM bots b WHERE b.id = x.bot_id), '')`
	return list(ctx, s.db, scanDeleted, `
		SELECT 'bot', id, name, '@' || handle, avatar, deleted_at, purge_at FROM bots WHERE deleted_at IS NOT NULL
		UNION ALL SELECT 'group', id, name, member_ids, NULL, deleted_at, purge_at FROM groups WHERE deleted_at IS NOT NULL
		UNION ALL SELECT 'routine', x.id, x.name, `+botName+`, NULL, x.deleted_at, x.deleted_at + ?1 FROM routines x WHERE x.deleted_at IS NOT NULL AND `+ofLiveBot+`
		UNION ALL SELECT 'memory', x.id, x.content, `+botName+`, NULL, x.deleted_at, x.deleted_at + ?1 FROM memories x WHERE x.deleted_at IS NOT NULL AND `+ofLiveBot+`
		UNION ALL SELECT 'rule', x.id, CASE WHEN x.description != '' THEN x.description ELSE x.action || ' ' || x.match END, `+botName+`, NULL, x.deleted_at, x.deleted_at + ?1
			FROM approval_rules x WHERE x.deleted_at IS NOT NULL AND `+ofLiveBot+`
		UNION ALL SELECT 'notification', x.id, x.title, `+botName+`, NULL, x.deleted_at, x.deleted_at + ?1 FROM notifications x WHERE x.deleted_at IS NOT NULL AND `+ofLiveBot+`
		UNION ALL SELECT 'meeting', x.id, json_extract(x.data, '$.title'), `+botName+`, NULL, x.deleted_at, x.deleted_at + ?1 FROM meetings x WHERE x.deleted_at IS NOT NULL
		ORDER BY 6 DESC, 2`, KeepDeleted.Milliseconds())
}

func scanDeleted(row scanner) (d domain.DeletedThing, err error) {
	if err = row.Scan(&d.Kind, &d.ID, &d.Name, &d.Detail, asJSON(&d.Avatar), asTime(&d.DeletedAt), asOptionalTime(&d.PurgeAt)); err != nil {
		return d, rowErr("deleted "+d.Kind, d.ID, err)
	}
	if d.Avatar != nil {
		d.Avatar.Colors = domain.NonNil(d.Avatar.Colors)
	}
	if d.Kind == domain.DeletedGroup {
		var ids []string
		if err := json.Unmarshal([]byte(d.Detail), &ids); err != nil {
			return d, rowErr("deleted group", d.ID, err)
		}
		d.Detail = fmt.Sprintf("%d bots", len(ids))
		if len(ids) == 1 {
			d.Detail = "1 bot"
		}
	}
	d.Name = domain.Truncate(d.Name, 200)
	return d, nil
}
