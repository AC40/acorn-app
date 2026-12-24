package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

// CopyBotAccess gives bot to the approval rules of bot from, and access to
// the secrets and connections that only listed bots may use.
func (s *Store) CopyBotAccess(ctx context.Context, from, to string, now time.Time) error {
	rules, err := s.Rules(ctx)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, r := range rules {
			if r.BotID == nil || *r.BotID != from {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO approval_rules (`+ruleCols+`) VALUES (?, ?, ?, ?, ?, ?, 0)`,
				domain.NewID(), to, toJSON(r.Match), r.Action, r.Description, ms(now)); err != nil {
				return err
			}
		}
		for _, table := range []string{"secrets", "connections"} {
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET bot_ids = json_insert(bot_ids, '$[#]', ?)
				WHERE bot_ids IS NOT NULL AND EXISTS (SELECT 1 FROM json_each(bot_ids) WHERE value = ?)`, to, from); err != nil {
				return err
			}
		}
		return nil
	})
}

// CopyMemories copies the memories of one bot to another.
func (s *Store) CopyMemories(ctx context.Context, from, to string) error {
	list, err := s.Memories(ctx, MemoryFilter{BotID: from, Limit: 100000})
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		ids := map[string]string{}
		for _, m := range list {
			ids[m.ID] = domain.NewID()
		}
		for _, m := range list {
			if _, err := tx.ExecContext(ctx, `INSERT INTO memories (id, bot_id, kind, content, pinned, source, said_by, over_id, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ids[m.ID], to, m.Kind, m.Content, boolInt(m.Pinned), m.Source, m.SaidBy, ids[m.Over],
				ms(m.CreatedAt), ms(m.UpdatedAt)); err != nil {
				return err
			}
		}
		return nil
	})
}
