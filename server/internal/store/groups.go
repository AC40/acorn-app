package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

const groupCols = `g.id, g.name, g.member_ids, g.max_answers, g.thread_id, g.created_at, g.updated_at, g.last_activity_at,
	(SELECT COUNT(*) FROM items i WHERE i.thread_id = g.thread_id AND i.seq > g.last_read_seq AND i.kind IN ` + unreadKinds + ` AND ` + notQuiet + `),
	g.last_read_seq,
	(SELECT CASE WHEN json_extract(i.author, '$.type') = 'bot' AND COALESCE(json_extract(i.author, '$.name'), '') != ''
			THEN json_extract(i.author, '$.name') || ': ' || i.text ELSE i.text END
		FROM items i WHERE i.thread_id = g.thread_id
		AND i.kind IN ('user_message','assistant_message','bot_message') AND i.text IS NOT NULL AND i.text != ''
		AND ` + notQuiet + `
		ORDER BY i.seq DESC LIMIT 1)`

func scanGroup(sc interface{ Scan(...any) error }) (domain.Group, error) {
	var g domain.Group
	var members string
	var preview sql.NullString
	var created, updated, activity int64
	err := sc.Scan(&g.ID, &g.Name, &members, &g.MaxAnswers, &g.ThreadID, &created, &updated, &activity,
		&g.UnreadCount, &g.LastReadSeq, &preview)
	if err != nil {
		return g, notFound(err)
	}
	g.MemberIDs = []string{}
	_ = fromJSON(members, &g.MemberIDs)
	g.CreatedAt, g.UpdatedAt, g.LastActivityAt = fromMs(created), fromMs(updated), fromMs(activity)
	if preview.Valid {
		p := domain.Truncate(preview.String, 480)
		g.LastItemPreview = &p
	}
	g.Status = domain.GroupStatus{State: domain.StateIdle}
	return g, nil
}

// CreateGroup stores a group and its thread.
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

// UpdateGroup writes the editable fields of g.
func (s *Store) UpdateGroup(ctx context.Context, g domain.Group) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE groups SET name = ?, member_ids = ?, max_answers = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, g.Name, toJSON(domain.NonNil(g.MemberIDs)), g.MaxAnswers, ms(g.UpdatedAt), g.ID))
}

// Group returns a live group.
func (s *Store) Group(ctx context.Context, id string) (domain.Group, error) {
	return scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM groups g WHERE g.id = ? AND g.deleted_at IS NULL`, id))
}

// GroupByThread returns the live group that owns a thread.
func (s *Store) GroupByThread(ctx context.Context, threadID string) (domain.Group, error) {
	return scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM groups g WHERE g.thread_id = ? AND g.deleted_at IS NULL`, threadID))
}

// Groups lists live groups, most recently active first.
func (s *Store) Groups(ctx context.Context) ([]domain.Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+groupCols+` FROM groups g WHERE g.deleted_at IS NULL
		ORDER BY g.last_activity_at DESC, g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GroupsOfBot lists the live groups a bot is a member of.
func (s *Store) GroupsOfBot(ctx context.Context, botID string) ([]domain.Group, error) {
	all, err := s.Groups(ctx)
	if err != nil {
		return nil, err
	}
	out := []domain.Group{}
	for _, g := range all {
		for _, m := range g.MemberIDs {
			if m == botID {
				out = append(out, g)
				break
			}
		}
	}
	return out, nil
}

// TouchGroupActivity sets last_activity_at of a group.
func (s *Store) TouchGroupActivity(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE groups SET last_activity_at = ? WHERE id = ?`, ms(at), id)
	return err
}

// DeleteGroupSessions forgets the runtime sessions the bots ran in a group
// (their harness key ends in "@<groupId>").
func (s *Store) DeleteGroupSessions(ctx context.Context, groupID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE harness LIKE ?`, "%@"+groupID)
	return err
}

// LastSeqByBot returns the seq of the newest item of a thread written by
// the bot, of one of the kinds (0 when there is none).
func (s *Store) LastSeqByBot(ctx context.Context, threadID, botID string, kinds []string) (int64, error) {
	args := []any{threadID, botID}
	ph := ""
	for i, k := range kinds {
		if i > 0 {
			ph += ","
		}
		ph += "?"
		args = append(args, k)
	}
	var seq sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM items WHERE thread_id = ? AND json_extract(author, '$.id') = ?
		AND kind IN (`+ph+`)`, args...).Scan(&seq)
	return seq.Int64, err
}
