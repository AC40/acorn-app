package store

import (
	"context"
	"database/sql"

	"acorn/internal/domain"
)

// connConfig is the stored part of ConnectionInput besides name and botIds.
type connConfig struct {
	Transport string             `json:"transport"`
	URL       *string            `json:"url,omitempty"`
	Headers   []domain.NameValue `json:"headers,omitempty"`
	Command   *string            `json:"command,omitempty"`
	Args      []string           `json:"args,omitempty"`
	Env       []domain.NameValue `json:"env,omitempty"`
}

const connCols = `id, name, config, bot_ids, status, auth, tools, last_error, oauth_sealed, created_at, updated_at`

func scanConn(sc interface{ Scan(...any) error }) (domain.Connection, error) {
	var c domain.Connection
	var cfg, tools string
	var bots, lastErr sql.NullString
	var oauth []byte
	var created, updated int64
	if err := sc.Scan(&c.ID, &c.Name, &cfg, &bots, &c.Status, &c.Auth, &tools, &lastErr, &oauth, &created, &updated); err != nil {
		return c, notFound(err)
	}
	var cc connConfig
	_ = fromJSON(cfg, &cc)
	c.Transport, c.URL, c.Headers, c.Command, c.Args, c.Env = cc.Transport, cc.URL, cc.Headers, cc.Command, cc.Args, cc.Env
	c.BotIDs = idsFromNull(bots)
	c.Tools = []domain.ConnectionTool{}
	_ = fromJSON(tools, &c.Tools)
	c.LastError = strFromNull(lastErr)
	c.OAuthSealed = oauth
	c.CreatedAt, c.UpdatedAt = fromMs(created), fromMs(updated)
	return c, nil
}

func (c connConfig) of(in domain.ConnectionInput) connConfig {
	return connConfig{Transport: in.Transport, URL: in.URL, Headers: in.Headers, Command: in.Command, Args: in.Args, Env: in.Env}
}

// CreateConnection stores a connection.
func (s *Store) CreateConnection(ctx context.Context, c domain.Connection) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO connections (`+connCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, toJSON(connConfig{}.of(c.ConnectionInput)), nullableIDs(c.BotIDs), c.Status, c.Auth,
		toJSON(domain.NonNil(c.Tools)), nullStr(c.LastError), c.OAuthSealed, ms(c.CreatedAt), ms(c.UpdatedAt))
	return err
}

// UpdateConnection writes all fields except the OAuth blob.
func (s *Store) UpdateConnection(ctx context.Context, c domain.Connection) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE connections SET name = ?, config = ?, bot_ids = ?, status = ?, auth = ?,
		tools = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		c.Name, toJSON(connConfig{}.of(c.ConnectionInput)), nullableIDs(c.BotIDs), c.Status, c.Auth,
		toJSON(domain.NonNil(c.Tools)), nullStr(c.LastError), ms(c.UpdatedAt), c.ID))
}

// Connection returns one connection.
func (s *Store) Connection(ctx context.Context, id string) (domain.Connection, error) {
	return scanConn(s.db.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE id = ?`, id))
}

// Connections lists connections by name.
func (s *Store) Connections(ctx context.Context) ([]domain.Connection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+connCols+` FROM connections ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Connection{}
	for rows.Next() {
		c, err := scanConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteConnection removes a connection.
func (s *Store) DeleteConnection(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM connections WHERE id = ?`, id))
}

// SetConnectionOAuth seals and stores the OAuth token blob (nil clears it).
func (s *Store) SetConnectionOAuth(ctx context.Context, id string, token []byte) error {
	var sealed []byte
	if token != nil {
		var err error
		if sealed, err = s.seal(token); err != nil {
			return err
		}
	}
	return checkAffected(s.db.ExecContext(ctx, `UPDATE connections SET oauth_sealed = ? WHERE id = ?`, sealed, id))
}

// ConnectionOAuth opens the OAuth token blob (nil when none).
func (s *Store) ConnectionOAuth(ctx context.Context, id string) ([]byte, error) {
	var sealed []byte
	if err := s.db.QueryRowContext(ctx, `SELECT oauth_sealed FROM connections WHERE id = ?`, id).Scan(&sealed); err != nil {
		return nil, notFound(err)
	}
	if len(sealed) == 0 {
		return nil, nil
	}
	return s.open(sealed)
}
