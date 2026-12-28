package store

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"acorn/internal/domain"
)

const groupCols = `g.id, g.name, g.member_ids, g.max_answers, g.thread_id, g.created_at, g.updated_at, g.last_activity_at,
	(SELECT COUNT(*) FROM items i WHERE i.thread_id = g.thread_id AND i.seq > g.last_read_seq AND i.kind IN ` + UnreadKinds + ` AND ` + notQuiet + `),
	g.last_read_seq,
	(SELECT CASE WHEN json_extract(i.author, '$.type') = 'bot' AND COALESCE(json_extract(i.author, '$.name'), '') != ''
			THEN json_extract(i.author, '$.name') || ': ' || i.text ELSE i.text END
		FROM items i WHERE i.thread_id = g.thread_id
		AND i.kind IN ('user_message','assistant_message','bot_message') AND i.text IS NOT NULL AND i.text != ''
		AND ` + notQuiet + `
		ORDER BY i.seq DESC LIMIT 1)`

func scanGroup(row scanner) (g domain.Group, err error) {
	g.MemberIDs = []string{}
	err = row.Scan(&g.ID, &g.Name, asJSON(&g.MemberIDs), &g.MaxAnswers, &g.ThreadID, asTime(&g.CreatedAt), asTime(&g.UpdatedAt), asTime(&g.LastActivityAt),
		&g.UnreadCount, &g.LastReadSeq, &g.LastItemPreview)
	if g.LastItemPreview != nil {
		*g.LastItemPreview = domain.Truncate(*g.LastItemPreview, 480)
	}
	g.Status = domain.GroupStatus{State: domain.StateIdle}
	return g, rowErr("group", g.ID, err)
}

func (s *Store) CreateGroup(ctx context.Context, g domain.Group) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO threads (id, bot_id, group_id, created_at) VALUES (?, '', ?, ?)`,
			g.ThreadID, g.ID, ms(g.CreatedAt)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO groups (id, name, member_ids, max_answers, thread_id, created_at, updated_at, last_activity_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			g.ID, g.Name, toJSON(domain.NonNil(g.MemberIDs)), g.MaxAnswers, g.ThreadID, ms(g.CreatedAt), ms(g.UpdatedAt), ms(g.CreatedAt))
		return err
	})
}

func (s *Store) UpdateGroup(ctx context.Context, g domain.Group) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE groups SET name = ?, member_ids = ?, max_answers = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, g.Name, toJSON(domain.NonNil(g.MemberIDs)), g.MaxAnswers, ms(g.UpdatedAt), g.ID))
}

func (s *Store) Group(ctx context.Context, id string) (domain.Group, error) {
	return scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM groups g WHERE g.id = ? AND g.deleted_at IS NULL`, id))
}

func (s *Store) GroupByThread(ctx context.Context, threadID string) (domain.Group, error) {
	return scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM groups g WHERE g.thread_id = ? AND g.deleted_at IS NULL`, threadID))
}

func (s *Store) Groups(ctx context.Context) ([]domain.Group, error) {
	return list(ctx, s.db, scanGroup, `SELECT `+groupCols+` FROM groups g WHERE g.deleted_at IS NULL
		ORDER BY g.last_activity_at DESC, g.id`)
}

func (s *Store) GroupsOfBot(ctx context.Context, botID string) ([]domain.Group, error) {
	all, err := s.Groups(ctx)
	if err != nil {
		return nil, err
	}
	out := []domain.Group{}
	for _, g := range all {
		if slices.Contains(g.MemberIDs, botID) {
			out = append(out, g)
		}
	}
	return out, nil
}

func (s *Store) TouchGroupActivity(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE groups SET last_activity_at = ? WHERE id = ?`, ms(at), id)
	return err
}

func (s *Store) DeleteGroupSessions(ctx context.Context, groupID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE harness LIKE ?`, "%"+domain.SessionMark+groupID)
	return err
}
