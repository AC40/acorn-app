package store

import (
	"context"
	"time"
)

func (s *Store) SuggestionOffered(ctx context.Context, id, botID string, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO rule_suggestions(id, bot_id, offered_at) VALUES(?,?,?) ON CONFLICT DO NOTHING`, id, botID, ms(at))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) DeclineSuggestion(ctx context.Context, id, botID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rule_suggestions(id, bot_id, offered_at, declined_at) VALUES(?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET declined_at = coalesce(declined_at, excluded.declined_at)`, id, botID, ms(at), ms(at))
	return err
}

func (s *Store) SuggestionBot(ctx context.Context, id string) (string, error) {
	var bot string
	err := s.db.QueryRowContext(ctx, `SELECT bot_id FROM rule_suggestions WHERE id = ?`, id).Scan(&bot)
	return bot, notFound(err)
}

func (s *Store) DeclinedSuggestions(ctx context.Context) (map[string]bool, error) {
	return textSet(ctx, s.db, `SELECT id FROM rule_suggestions WHERE declined_at IS NOT NULL`)
}
