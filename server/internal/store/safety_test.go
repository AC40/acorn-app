package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

func TestMigrationMarksBotsThatReadOutside(t *testing.T) {
	for name, q := range map[string]string{
		"mark": `INSERT INTO outside_marks (session, bot_id, turn_id, kind, label, at) VALUES ('b1', 'b1', '', 'mail', 'Email', 1000)`,
		"decision": `INSERT INTO auto_decisions (id, at, bot_id, thread_id, turn_id, kind, server, tool, title, summary, risk, decision, decided_by, reason, outside)
			VALUES ('d1', 1000, 'b1', 't1', '', 'tool', '', '', '', '', 'low', 'allow', 'rule', '', '["Email"]')`,
		"memory": `INSERT INTO memories (id, bot_id, kind, content, source, created_at, updated_at) VALUES ('m1', 'b1', 'fact', 'x', 'outside', 1000, 1000)`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, path := context.Background(), filepath.Join(t.TempDir(), "acorn.db")
			s := openAt(t, path, everMigration)
			if _, err := s.db.ExecContext(ctx, q); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s, err := Open(ctx, path, NewDevSealer())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.NoteOutside(ctx, "b1", domain.Now()); err != nil {
				t.Fatal(err)
			}
			if since, ok, err := s.FirstOutside(ctx, "b1"); err != nil || !ok || !since.Before(time.UnixMilli(1000)) {
				t.Fatalf("%v %v %v", since, ok, err)
			}
			if _, ok, err := s.FirstOutside(ctx, "b2"); err != nil || ok {
				t.Fatalf("a bot that read nothing is marked: %v", err)
			}
		})
	}
}

func TestMigrationReadsTheSenders(t *testing.T) {
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "acorn.db")
	s := openAt(t, path, sourcesMigration)
	b := newBot(t, s, "ada")
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i, m := range [][2]string{
		{"mail", "Email from A@x.test"}, {"mail", "Email from a@x.test"},
		{"mail", `Email from a@x.test, "b"\@y.test, c@z.te…`}, {"web", "Email from a@x.test"}, {"mail", "Open work, partly from mail"},
	} {
		run(`INSERT INTO outside_marks (session, bot_id, turn_id, kind, label, at) VALUES (?, ?, 't', ?, ?, ?)`, domain.ChatSession(b.ID).String(), b.ID, m[0], m[1], i)
	}
	if err := s.CreateRoutine(ctx, domain.Routine{ID: "r", BotID: b.ID, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	for id, text := range map[string]string{
		"mail":   "This event started the run:\n" + outside.FenceWithoutMark("Email from a@x.test, somebody unknown", "Hi"),
		"nested": "This event started the run:\n" + outside.FenceWithoutMark("Changes", "\n"+outside.FenceWithoutMark("Email from a@x.test", "Hi")),
	} {
		it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindRoutineRun, Status: domain.ItemDone, Data: json.RawMessage(toJSON(domain.RoutineRunData{RunID: id, Context: &text}))}
		if err := s.CreateItem(ctx, &it); err != nil {
			t.Fatal(err)
		}
		run(`INSERT INTO routine_runs (id, routine_id, status, started_at, scheduled_for, trigger_type, item_id) VALUES (?, 'r', 'failed', 1, 1, 'event', ?)`, id, it.ID)
	}
	run(`INSERT INTO items (id, thread_id, seq, kind, author, status, data, created_at, updated_at) VALUES ('broken', ?, 99, 'routine_run', '{}', 'done', '{', 1, 1)`, b.ThreadID)
	s.Close()
	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	marks, err := s.OutsideMarks(ctx, domain.ChatSession(b.ID), time.Time{})
	var got []string
	for _, m := range marks {
		got = append(got, m.Kind+" "+m.UntrustedLabel+" "+strings.Join(m.Senders, "|"))
	}
	if want := []string{"mail  a@x.test", `mail  a@x.test|"b"\@y.test|c@z.te…`, "web Email from a@x.test ", "mail Open work, partly from mail "}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q %v", got, err)
	}
	for id, want := range map[string][]string{"mail": {"a@x.test", "somebody unknown"}, "nested": {}} {
		if r, err := s.RoutineRun(ctx, id); err != nil || !slices.Equal(r.Senders, want) {
			t.Errorf("%s: %q %v", id, r.Senders, err)
		}
	}
}
