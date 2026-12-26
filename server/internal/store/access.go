package store

import (
	"context"
	"database/sql"
	"slices"

	"acorn/internal/domain"
)

// Who may use a connection or a secret stands in two places: on the thing
// (botIds, null = all bots) and on the bot (connectionIds, secretIds). What
// is here changes both together, so that they never disagree about it.

// AccessChange is one switch the user moved.
type AccessChange struct {
	// BotID is one bot. Empty is the "all bots" switch: on counts for new
	// bots too, off takes the thing away from every bot.
	BotID string
	On    bool
}

// SetConnectionAccess changes who may use a connection.
func (s *Store) SetConnectionAccess(ctx context.Context, id string, ch AccessChange) (c domain.Connection, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		c, err = setConnectionAccess(ctx, tx, id, ch)
		return err
	})
	return c, err
}

// SetSecretAccess changes who may use a secret.
func (s *Store) SetSecretAccess(ctx context.Context, id string, ch AccessChange) (x domain.Secret, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		x, err = setSecretAccess(ctx, tx, id, ch)
		return err
	})
	return x, err
}

// SetBotAccess gives a bot these connections and no others, and these
// secrets, all of it or nothing. It returns the connections that changed: one
// that was for all bots, new ones too, has a list from then on when this bot
// may not use it.
func (s *Store) SetBotAccess(ctx context.Context, botID string, connections, secrets []string) ([]domain.Connection, error) {
	var changed []domain.Connection
	err := s.tx(ctx, func(tx *sql.Tx) error {
		b, err := scanBot(tx.QueryRowContext(ctx, `SELECT `+botCols+` FROM bots b WHERE b.id = ? AND b.deleted_at IS NULL`, botID))
		if err != nil {
			return err
		}
		all, err := list(ctx, tx, scanConn, `SELECT `+connCols+` FROM connections`)
		if err != nil {
			return err
		}
		for _, c := range all {
			on := slices.Contains(connections, c.ID)
			if on == domain.ConnectionAttached(c, b) {
				continue
			}
			if c, err = setConnectionAccess(ctx, tx, c.ID, AccessChange{BotID: botID, On: on}); err != nil {
				return err
			}
			changed = append(changed, c)
		}
		for _, id := range secrets {
			if _, err := setSecretAccess(ctx, tx, id, AccessChange{BotID: botID, On: true}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// setConnectionAccess lets the own list of a connection say it all: the bots'
// lists do not name it any more.
func setConnectionAccess(ctx context.Context, tx *sql.Tx, id string, ch AccessChange) (domain.Connection, error) {
	c, err := scanConn(tx.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE id = ?`, id))
	if err != nil {
		return c, err
	}
	bots, err := liveBots(ctx, tx)
	if err != nil {
		return c, err
	}
	c.BotIDs, c.UpdatedAt = ch.list(bots, c.BotIDs, func(b domain.Bot) bool { return domain.ConnectionAttached(c, b) }), domain.Now()
	if _, err := tx.ExecContext(ctx, `UPDATE connections SET bot_ids = ?, updated_at = ? WHERE id = ?`, jsonOrNull(c.BotIDs), ms(c.UpdatedAt), id); err != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE bots SET updated_at = ?2, connection_ids = (SELECT json_group_array(value) FROM json_each(connection_ids) WHERE value <> ?1)
		WHERE deleted_at IS NULL AND ?1 IN (SELECT value FROM json_each(connection_ids))`, id, ms(c.UpdatedAt))
	return c, err
}

// setSecretAccess: a bot with a list of its own has on it what it may use,
// and nothing else.
func setSecretAccess(ctx context.Context, tx *sql.Tx, id string, ch AccessChange) (domain.Secret, error) {
	x, err := scanSecret(tx.QueryRowContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE id = ? OR name = ?`, id, id))
	if err != nil {
		return x, err
	}
	bots, err := liveBots(ctx, tx)
	if err != nil {
		return x, err
	}
	x.BotIDs, x.UpdatedAt = ch.list(bots, x.BotIDs, func(b domain.Bot) bool { return domain.SecretAllowed(x, b) }), domain.Now()
	if _, err := tx.ExecContext(ctx, `UPDATE secrets SET bot_ids = ?, updated_at = ? WHERE id = ?`, jsonOrNull(x.BotIDs), ms(x.UpdatedAt), x.ID); err != nil {
		return x, err
	}
	on := x.BotIDs
	if on == nil {
		for _, b := range bots {
			on = append(on, b.ID)
		}
	}
	return x, listSecret(ctx, tx, x.ID, on)
}

// list is the new botIds of a thing. nil (all bots, also new ones) comes from
// "on for all bots", and stays when one more bot is turned on. A list names
// exactly the bots that may use the thing after the change.
func (ch AccessChange) list(bots []domain.Bot, old []string, allowed func(domain.Bot) bool) []string {
	if ch.On && (ch.BotID == "" || old == nil) {
		return nil
	}
	ids := []string{}
	for _, b := range bots {
		if ch.BotID != "" && (b.ID == ch.BotID && ch.On || b.ID != ch.BotID && allowed(b)) {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

// listSecret puts a secret on the lists of the given bots and takes it off
// those of all others. A bot without a list may use every secret that is open
// to it, and stays without one.
func listSecret(ctx context.Context, q queryer, id string, botIDs []string) error {
	bots, err := liveBots(ctx, q)
	if err != nil {
		return err
	}
	for _, b := range bots {
		if b.SecretIDs == nil || slices.Contains(b.SecretIDs, id) == slices.Contains(botIDs, b.ID) {
			continue
		}
		ids := slices.DeleteFunc(b.SecretIDs, func(x string) bool { return x == id })
		if slices.Contains(botIDs, b.ID) {
			ids = append(ids, id)
		}
		if _, err := q.ExecContext(ctx, `UPDATE bots SET secret_ids = ?, updated_at = ? WHERE id = ?`, jsonOrNull(ids), ms(domain.Now()), b.ID); err != nil {
			return err
		}
	}
	return nil
}
