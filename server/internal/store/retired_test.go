package store

import (
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestTheRoutinesOfTheChiefBecomeThoseOfTheUser(t *testing.T) {
	ctx, path := t.Context(), filepath.Join(t.TempDir(), "acorn.db")
	old := openAt(t, path, retireMigration)
	on, off := newBot(t, old, "ada"), newBot(t, old, "bo")
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := old.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for id, isOn := range map[string]bool{on.ID: true, off.ID: false} {
		run(`INSERT INTO chiefs (bot_id, is_on, brief_at, budget, quiet_from, quiet_to) VALUES (?, ?, '07:00', 3, '21:30', '06:15')`, id, isOn)
	}
	add := func(bot domain.Bot, name string, by domain.RoutineMaker) string {
		r := domain.Routine{ID: domain.NewID(), CreatedBy: by, CreatedAt: domain.Now(), UpdatedAt: domain.Now(),
			RoutineInput: domain.RoutineInput{BotID: bot.ID, Name: name, Prompt: "old", Notify: domain.NotifyNever, Enabled: true}}
		if err := old.CreateRoutine(ctx, r); err != nil {
			t.Fatal(err)
		}
		run(`INSERT INTO routine_triggers (id, routine_id, position, type, config, created_at, updated_at) VALUES (?1, ?1, 0, 'manual', '{}', 1, 1)`, r.ID)
		return r.ID
	}
	brief, mail := add(on, "Morning brief", "chief"), add(on, "New mail", "chief")
	mine := add(on, "New mail", domain.CreatedByUser)
	for _, name := range []string{"Sent mail", "Calendar changes", "Due work"} {
		add(on, name, "chief")
	}
	add(off, "Morning brief", "chief")
	old.Close()

	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	l, err := s.Routines(ctx, "")
	if err != nil || len(l) != 3 {
		t.Fatalf("%d routines, %v", len(l), err)
	}
	for _, r := range l {
		if r.CreatedBy != domain.CreatedByUser || !r.Enabled {
			t.Errorf("%+v", r)
		}
		switch r.ID {
		case brief:
			if !strings.HasPrefix(r.Prompt, "Write my morning brief.") {
				t.Errorf("the brief: %s", r.Prompt)
			}
		case mail:
			if r.Notify != domain.NotifyOnFindings || !strings.Contains(r.Prompt, "Between 21:30 and 06:15 tell me only") {
				t.Errorf("new mail: %s, %s", r.Notify, r.Prompt)
			}
		case mine:
			if r.Prompt != "old" {
				t.Errorf("a routine of the user changed: %s", r.Prompt)
			}
		}
	}
	var triggers int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM routine_triggers`).Scan(&triggers); err != nil || triggers != 3 {
		t.Errorf("%d triggers are left, %v", triggers, err)
	}
}

func TestTriggersOfAnAppThatIsNoLongerWatchedPause(t *testing.T) {
	ctx, path := t.Context(), filepath.Join(t.TempDir(), "acorn.db")
	old := openAt(t, path, retireMigration)
	for _, app := range []string{"github", "linear", "email"} {
		if _, err := old.db.ExecContext(ctx, `INSERT INTO routine_triggers (id, routine_id, position, type, config, state, created_at, updated_at)
			VALUES (?1, 'r1', 0, 'event', json_object('event', json_object('source', ?1, 'events', json_array('x'), 'repos', json_array('a/b'))), '{"nextRunAt":"2026-12-29T08:00:00Z"}', 1, 1)`, app); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts, err := s.RoutineTriggers(ctx, "r1")
	if err != nil || len(ts) != 3 {
		t.Fatalf("%+v %v", ts, err)
	}
	for _, tr := range ts {
		stopped := tr.Paused && tr.State.NextRunAt == nil && strings.Contains(domain.Deref(tr.State.PausedReason), "no longer watches")
		if stopped != (tr.ID != "email") {
			t.Errorf("%s: %+v", tr.ID, tr)
		}
	}
}
