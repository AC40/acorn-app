package store

import (
	"context"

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

func scanConn(row scanner) (c domain.Connection, err error) {
	var cc connConfig
	c.Tools = []domain.ConnectionTool{}
	err = row.Scan(&c.ID, &c.Name, asJSON(&cc), asJSON(&c.BotIDs), &c.Status, &c.Auth, asJSON(&c.Tools), &c.LastError, &c.OAuthSealed,
		asTime(&c.CreatedAt), asTime(&c.UpdatedAt))
	c.Transport, c.URL, c.Headers, c.Command, c.Args, c.Env = cc.Transport, cc.URL, cc.Headers, cc.Command, cc.Args, cc.Env
	return c, rowErr("connection", c.ID, err)
}

func configOf(in domain.ConnectionInput) connConfig {
	return connConfig{Transport: in.Transport, URL: in.URL, Headers: in.Headers, Command: in.Command, Args: in.Args, Env: in.Env}
}

// CreateConnection stores a connection.
func (s *Store) CreateConnection(ctx context.Context, c domain.Connection) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO connections (`+connCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, toJSON(configOf(c.ConnectionInput)), jsonOrNull(c.BotIDs), c.Status, c.Auth,
		toJSON(domain.NonNil(c.Tools)), c.LastError, c.OAuthSealed, ms(c.CreatedAt), ms(c.UpdatedAt))
	return err
}

// UpdateConnection writes all fields except the OAuth blob.
func (s *Store) UpdateConnection(ctx context.Context, c domain.Connection) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE connections SET name = ?, config = ?, bot_ids = ?, status = ?, auth = ?,
		tools = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		c.Name, toJSON(configOf(c.ConnectionInput)), jsonOrNull(c.BotIDs), c.Status, c.Auth,
		toJSON(domain.NonNil(c.Tools)), c.LastError, ms(c.UpdatedAt), c.ID))
}

// Connection returns one connection.
func (s *Store) Connection(ctx context.Context, id string) (domain.Connection, error) {
	return scanConn(s.db.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE id = ?`, id))
}

// Connections lists connections by name.
func (s *Store) Connections(ctx context.Context) ([]domain.Connection, error) {
	return list(ctx, s.db, scanConn, `SELECT `+connCols+` FROM connections ORDER BY name, id`)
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
