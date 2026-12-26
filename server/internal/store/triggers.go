package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

// triggerConfig is the user-owned part of a trigger, stored as JSON.
type triggerConfig struct {
	Schedule *domain.Schedule    `json:"schedule,omitempty"`
	Watch    *domain.WatchConfig `json:"watch,omitempty"`
	Event    *domain.EventConfig `json:"event,omitempty"`
}

const triggerCols = `id, routine_id, type, config, paused, state, COALESCE(key_hint, ''), signing_sealed IS NOT NULL, created_at`

func scanTrigger(row scanner) (t domain.Trigger, err error) {
	var c triggerConfig
	var hint string
	var signed bool
	err = row.Scan(&t.ID, &t.RoutineID, &t.Type, asJSON(&c), &t.Paused, asJSON(&t.State), &hint, &signed, asTime(&t.CreatedAt))
	t.Schedule, t.Watch, t.Event = c.Schedule, c.Watch, c.Event
	if t.Event != nil {
		t.Event.Signed = signed
	}
	if t.Type == domain.TriggerWebhook {
		t.Webhook = &domain.WebhookConfig{KeyHint: hint, Signed: signed}
	}
	return t, rowErr("trigger", t.ID, err)
}

// RoutineTriggers lists the triggers of one routine in their order.
func (s *Store) RoutineTriggers(ctx context.Context, routineID string) ([]domain.Trigger, error) {
	return list(ctx, s.db, scanTrigger, `SELECT `+triggerCols+` FROM routine_triggers WHERE routine_id = ? ORDER BY position, created_at`, routineID)
}

// AllRoutineTriggers returns the triggers of every routine, by routine id.
func (s *Store) AllRoutineTriggers(ctx context.Context) (map[string][]domain.Trigger, error) {
	ts, err := list(ctx, s.db, scanTrigger, `SELECT `+triggerCols+` FROM routine_triggers ORDER BY routine_id, position, created_at`)
	if err != nil {
		return nil, err
	}
	out := map[string][]domain.Trigger{}
	for _, t := range ts {
		out[t.RoutineID] = append(out[t.RoutineID], t)
	}
	return out, nil
}

// RoutineTrigger returns one trigger.
func (s *Store) RoutineTrigger(ctx context.Context, id string) (domain.Trigger, error) {
	return scanTrigger(s.db.QueryRowContext(ctx, `SELECT `+triggerCols+` FROM routine_triggers WHERE id = ?`, id))
}

// SaveRoutineTriggers makes ts the routine's trigger list: triggers not in
// it are removed, the others are written (config, paused, state, order).
// Keys, signing secrets and baselines of kept triggers stay.
func (s *Store) SaveRoutineTriggers(ctx context.Context, routineID string, ts []domain.Trigger, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var keep []string
		for _, t := range ts {
			keep = append(keep, t.ID)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM routine_triggers WHERE routine_id = ? AND id NOT`+inList, routineID, jsonList(keep)); err != nil {
			return err
		}
		for i, t := range ts {
			config := toJSON(triggerConfig{Schedule: t.Schedule, Watch: t.Watch, Event: t.Event})
			res, err := tx.ExecContext(ctx, `UPDATE routine_triggers SET position = ?, type = ?, config = ?, paused = ?, state = ?, updated_at = ?
				WHERE id = ? AND routine_id = ?`, i, t.Type, config, t.Paused, toJSON(t.State), ms(now), t.ID, routineID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				continue
			}
			created := t.CreatedAt
			if created.IsZero() {
				created = now
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO routine_triggers (id, routine_id, position, type, config, paused, state, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, routineID, i, t.Type, config, t.Paused, toJSON(t.State), ms(created), ms(now)); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateTriggerState writes the server-kept state and the paused flag.
func (s *Store) UpdateTriggerState(ctx context.Context, id string, paused bool, st domain.TriggerState, now time.Time) error {
	return updateTriggerState(ctx, s.db, id, paused, st, now)
}

func updateTriggerState(ctx context.Context, q queryer, id string, paused bool, st domain.TriggerState, now time.Time) error {
	return checkAffected(q.ExecContext(ctx, `UPDATE routine_triggers SET paused = ?, state = ?, updated_at = ? WHERE id = ?`,
		paused, toJSON(st), ms(now), id))
}

// TriggerBaseline returns what a watch saw at its last check ("" when none).
func (s *Store) TriggerBaseline(ctx context.Context, id string) (b string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(baseline, '') FROM routine_triggers WHERE id = ?`, id).Scan(&b)
	return b, notFound(err)
}

// SetTriggerBaseline stores what a watch saw.
func (s *Store) SetTriggerBaseline(ctx context.Context, id, baseline string) error {
	return setBaseline(ctx, s.db, id, baseline)
}

func setBaseline(ctx context.Context, q queryer, id, baseline string) error {
	return checkAffected(q.ExecContext(ctx, `UPDATE routine_triggers SET baseline = ? WHERE id = ?`, baseline, id))
}

// SaveTriggerCheck writes the state of a trigger and what it remembers in
// one step.
func (s *Store) SaveTriggerCheck(ctx context.Context, id string, paused bool, st domain.TriggerState, baseline string, now time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE routine_triggers SET paused = ?, state = ?, baseline = ?, updated_at = ? WHERE id = ?`,
		paused, toJSON(st), baseline, ms(now), id))
}

// SetTriggerKey seals and stores the key of a webhook trigger.
func (s *Store) SetTriggerKey(ctx context.Context, id, key, hint string) error {
	sealed, err := s.seal([]byte(key))
	if err != nil {
		return err
	}
	return checkAffected(s.db.ExecContext(ctx, `UPDATE routine_triggers SET key_sealed = ?, key_hint = ? WHERE id = ?`, sealed, hint, id))
}

// SetTriggerSigningSecret seals and stores a webhook signing secret ("" removes it).
func (s *Store) SetTriggerSigningSecret(ctx context.Context, id, secret string) error {
	if secret == "" {
		return checkAffected(s.db.ExecContext(ctx, `UPDATE routine_triggers SET signing_sealed = NULL WHERE id = ?`, id))
	}
	sealed, err := s.seal([]byte(secret))
	if err != nil {
		return err
	}
	return checkAffected(s.db.ExecContext(ctx, `UPDATE routine_triggers SET signing_sealed = ? WHERE id = ?`, sealed, id))
}

// TriggerSecrets returns the key and signing secret of a webhook trigger
// ("" for one that is not set).
func (s *Store) TriggerSecrets(ctx context.Context, id string) (key, signing string, err error) {
	var k, sg []byte
	if err := s.db.QueryRowContext(ctx, `SELECT key_sealed, signing_sealed FROM routine_triggers WHERE id = ?`, id).Scan(&k, &sg); err != nil {
		return "", "", notFound(err)
	}
	if len(k) > 0 {
		b, err := s.open(k)
		if err != nil {
			return "", "", err
		}
		key = string(b)
	}
	if len(sg) > 0 {
		b, err := s.open(sg)
		if err != nil {
			return "", "", err
		}
		signing = string(b)
	}
	return key, signing, nil
}
