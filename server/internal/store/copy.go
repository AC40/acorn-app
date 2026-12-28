package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

func (s *Store) CopyBotAccess(ctx context.Context, from, to string, now time.Time) error {
	rules, err := s.Rules(ctx)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, r := range rules {
			if r.BotID == nil || *r.BotID != from || !copies(r) {
				continue
			}
			r.ID, r.BotID, r.CreatedAt, r.Hits = domain.NewID(), &to, now, 0
			if err := createRule(ctx, tx, r); err != nil {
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

func copies(r domain.ApprovalRule) bool {
	switch {
	case r.EndedAt != nil:
		return false
	case r.Ends == nil:
		return true
	}
	return r.Action != domain.ActionAllow && r.Ends.TaskID == "" && r.Ends.TurnID == ""
}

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
			m.ID, m.BotID, m.Over = ids[m.ID], &to, ids[m.Over]
			if err := insertMemory(ctx, tx, m); err != nil {
				return err
			}
		}
		return nil
	})
}
