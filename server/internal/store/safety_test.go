package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

// Marks did not stay for ever on an older server. Each trace of a bot that
// read text of others counts, and from the beginning.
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
			// The next mail does not make it later.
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

// Before, the senders of mails stood in labels. Each old row is read once, and a
// label that is not of a mail makes nobody a sender.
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
		{"mail", "Email from A@x.test"}, {"mail", "Email from a@x.test"}, // the same sender
		{"mail", `Email from a@x.test, "b"\@y.test, c@z.te…`}, {"web", "Email from a@x.test"}, {"mail", "Open work, partly from mail"},
	} {
		run(`INSERT INTO outside_marks (session, bot_id, turn_id, kind, label, at) VALUES (?, ?, 't', ?, ?, ?)`, domain.ChatSession(b.ID).String(), b.ID, m[0], m[1], i)
	}
	const facts = "a chat with the user, with details that can be from others"
	sources := map[string]domain.WorkSource{
		"chat": {By: domain.WorkByChat}, "user": {By: domain.WorkByUser}, facts: {By: domain.WorkByChatFacts},
		"Email from a@x.test, b@y.test":           {By: domain.WorkByOthers, Senders: []string{"a@x.test", "b@y.test"}},
		`the "user" had read Email from a@x.test`: {By: domain.WorkByOthers, Label: `the "user" had read Email from a@x.test`},
	}
	for label := range sources {
		run(`INSERT INTO work_items (id, bot_id, what, who, owner, day_only, note, closed, source, claim_from, state, created_at, updated_at) VALUES (?1, ?2, 'x', '', 'user', 0, '', '', ?1, ?1, 'open', 1, 1)`, label, b.ID)
	}
	run(`INSERT INTO work_items (id, bot_id, what, who, owner, day_only, note, closed, source, state, created_at, updated_at) VALUES ('no claim', ?, 'x', '', 'user', 0, '', '', 'chat', 'open', 1, 1)`, b.ID)
	if err := s.CreateRoutine(ctx, domain.Routine{ID: "r", BotID: b.ID, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	for id, text := range map[string]string{
		"mail":   "This event started the run:\n" + outside.Wrap("Email from a@x.test, somebody unknown", "Hi"),
		"nested": "This event started the run:\n" + outside.Wrap("Changes", "\n"+outside.Wrap("Email from a@x.test", "Hi")),
	} {
		it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindRoutineRun, Status: domain.ItemDone, Data: json.RawMessage(toJSON(domain.RoutineRunData{RunID: id, Context: &text}))}
		if err := s.CreateItem(ctx, &it); err != nil {
			t.Fatal(err)
		}
		run(`INSERT INTO routine_runs (id, routine_id, status, started_at, scheduled_for, trigger_type, item_id) VALUES (?, 'r', 'failed', 1, 1, 'event', ?)`, id, it.ID)
	}
	// An item that cannot be read does not stop the server.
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
		got = append(got, m.Kind+" "+m.Label+" "+strings.Join(m.Senders, "|"))
	}
	if want := []string{"mail  a@x.test", `mail  a@x.test|"b"\@y.test|c@z.te…`, "web Email from a@x.test ", "mail Open work, partly from mail "}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q %v", got, err)
	}
	for label, want := range sources {
		w, err := s.Work(ctx, label)
		if err != nil || !reflect.DeepEqual(w.Source, want) || !reflect.DeepEqual(w.ClaimFrom, want) || w.Source.String() != label {
			t.Errorf("%s: %+v, %+v, %v", label, w.Source, w.ClaimFrom, err)
		}
	}
	if w, err := s.Work(ctx, "no claim"); err != nil || !w.ClaimFrom.IsZero() {
		t.Errorf("%+v %v", w, err)
	}
	for id, want := range map[string][]string{"mail": {"a@x.test", "somebody unknown"}, "nested": {}} {
		if r, err := s.RoutineRun(ctx, id); err != nil || !slices.Equal(r.Senders, want) {
			t.Errorf("%s: %q %v", id, r.Senders, err)
		}
	}
}
