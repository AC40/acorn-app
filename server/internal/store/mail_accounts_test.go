package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
)

// Mailboxes that triggers read before the mail accounts came move over with
// their id and password, and the triggers go on.
func TestMigrationMovesMailboxes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "acorn.db")
	s, seal := openAt(t, path, mailAccountsMigration), NewDevSealer()
	pw, _ := seal.Seal([]byte("abcdefghijklmnop"))
	tok, _ := seal.Seal([]byte("ghp_x"))
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO event_accounts (id, source, name, address, user, host, port, secret_id, hint, sealed, created_at) VALUES
			('m1', 'email', 'anna@home.test', 'anna@home.test', '', 'imap.home.test', 0, '', '…mnop', ?, 1000),
			('m2', 'email', 'post@firma.test', 'post@firma.test', 'post', 'mail.firma.test', 143, '', '…mnop', ?, 2000),
			('g1', 'github', 'anna', '', '', '', 0, '', '…p_x', ?, 3000)`, []any{pw, pw, tok}},
		{`INSERT INTO routines (id, bot_id, name, prompt, schedule, enabled, notify, created_by, created_at, updated_at) VALUES ('r1', 'b1', 'Mail', 'Read', '{}', 1, 'always', 'user', 1, 1)`, nil},
	} {
		if _, err := s.db.ExecContext(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	tr := domain.Trigger{ID: "t1", RoutineID: "r1", Type: domain.TriggerEvent,
		Event: &domain.EventConfig{Source: "email", AccountID: "m1", Folder: "INBOX", Events: []string{"message.received"}}}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO routine_triggers (id, routine_id, position, type, config, created_at, updated_at) VALUES ('t1', 'r1', 0, 'event', ?, 1, 1)`, toJSON(map[string]any{"event": tr.Event})); err != nil {
		t.Fatal(err)
	}
	s.Close()

	for range 2 { // the second start changes nothing
		s, err := Open(ctx, path, seal)
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.MailAccounts(ctx)
		if err != nil || len(list) != 2 {
			t.Fatalf("%+v %v", list, err)
		}
		a, b := list[0], list[1]
		if a.ID != "m1" || a.Address != "anna@home.test" || a.IMAP != (domain.MailServer{Host: "imap.home.test", Port: 993, Security: "tls"}) ||
			a.Auth != domain.MailAuthPassword || a.Sending != domain.MailSendingUnknown || len(a.BotIDs) != 0 || a.Hint != "…mnop" || a.CreatedAt.UnixMilli() != 1000 {
			t.Fatalf("%+v", a)
		}
		if b.ID != "m2" || b.Login() != "post" || b.IMAP.Port != 143 {
			t.Fatalf("%+v", b)
		}
		if v, err := s.MailSecret(ctx, "m1"); err != nil || string(v) != "abcdefghijklmnop" {
			t.Fatalf("%q %v", v, err)
		}
		// Triggers and older apps see the same three accounts as before.
		ev, err := s.EventAccounts(ctx)
		if err != nil || len(ev) != 3 || ev[0].ID != "m1" || ev[0].Source != "email" || ev[0].Name != "anna@home.test" || ev[2].Source != "github" {
			t.Fatalf("%+v %v", ev, err)
		}
		if v, err := s.EventAccountSecret(ctx, ev[2]); err != nil || v != "ghp_x" {
			t.Fatalf("%q %v", v, err)
		}
		ts, err := s.RoutineTriggers(ctx, "r1")
		if err != nil || len(ts) != 1 || ts[0].Event.AccountID != "m1" {
			t.Fatalf("%+v %v", ts, err)
		}
		if total, broken, err := s.CheckSealed(ctx); err != nil || total != 3 || broken != 0 {
			t.Fatalf("%d %d %v", total, broken, err)
		}
		var left int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM event_accounts WHERE source = 'email'`).Scan(&left); err != nil || left != 0 {
			t.Fatalf("%d %v", left, err)
		}
		s.Close()
	}
}

func TestMailAccountsAndOutbox(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.UnixMilli(1_800_000_000_000).UTC()
	a := domain.MailAccount{ID: "a", Address: "me@x.test", Auth: "password", IMAP: domain.MailServer{Host: "i", Port: 993, Security: "tls"}, CreatedAt: now, UpdatedAt: now}
	if err := s.SaveMailAccount(ctx, a, []byte("one")); err != nil {
		t.Fatal(err)
	}
	a.BotIDs, a.Sending = []string{"b"}, domain.MailSendingOn
	if err := s.SaveMailAccount(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.MailAccount(ctx, "a")
	v, _ := s.MailSecret(ctx, "a")
	if err != nil || len(got.BotIDs) != 1 || got.Sending != "on" || string(v) != "one" {
		t.Fatalf("%+v %q %v", got, v, err)
	}
	if got, err = s.UpdateMailAccount(ctx, "a", []byte("two"), func(a *domain.MailAccount) error { a.Name = "Home"; return nil }); err != nil || got.Name != "Home" || len(got.BotIDs) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	no := errors.New("no")
	if _, err := s.UpdateMailAccount(ctx, "a", []byte("three"), func(a *domain.MailAccount) error { a.Name = "Work"; return no }); err != no {
		t.Fatal(err)
	}
	if v, _ := s.MailSecret(ctx, "a"); string(v) != "two" {
		t.Fatalf("%q", v)
	}
	if got, _ := s.MailAccount(ctx, "a"); got.Name != "Home" {
		t.Fatalf("%+v", got)
	}
	if _, err := s.UpdateMailAccount(ctx, "gone", nil, func(*domain.MailAccount) error { return nil }); err != ErrNotFound {
		t.Fatal(err)
	}
	m := domain.OutgoingMail{ID: "o", AccountID: "a", MessageID: "x@y", AskHash: "h1", SentHash: "h2", State: domain.MailSendingNow, CreatedAt: now, UpdatedAt: now}
	if err := s.SaveOutgoingMail(ctx, m); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"h1", "h2"} {
		if l, err := s.SameOutgoingMail(ctx, "a", h, now.Add(-time.Hour)); err != nil || len(l) != 1 {
			t.Fatalf("%v %v", l, err)
		}
	}
	m.State = domain.MailSendFailed
	_ = s.SaveOutgoingMail(ctx, m)
	if l, _ := s.SameOutgoingMail(ctx, "a", "h1", now.Add(-time.Hour)); len(l) != 0 {
		t.Fatal("a mail that failed may be tried again")
	}
	if err := s.DeleteMailAccount(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EventAccount(ctx, "a"); err != ErrNotFound {
		t.Fatal(err)
	}
}
