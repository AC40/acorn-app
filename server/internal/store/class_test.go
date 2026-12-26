package store

import (
	"path/filepath"
	"testing"

	"acorn/internal/domain"
)

// "Always allow" on an old decision goes by the class of its tool, and so does
// the preview of a rule on an old request: neither may lose that its tool needs
// a person.
func TestOldRequestsAndDecisionsGetTheClassOfTheirTool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	old := openAt(t, path, "ADD COLUMN class")
	tools := map[string][2]string{
		"send":   {"acorn", "mail_send"},
		"shell":  {"acorn", "computer_shell"},
		"theirs": {"Mailer", "mail_send"},
		"page":   {"acorn", "page_write"},
	}
	for id, d := range tools {
		if _, err := old.db.Exec(`INSERT INTO auto_decisions (id, at, bot_id, thread_id, turn_id, kind, server, tool, title, summary, risk, decision, decided_by, reason, outside)
			VALUES (?, 1, 'b', 't', '', 'x', ?, ?, '', '', 'low', 'allow', 'preset', '', '[]')`, id, d[0], d[1]); err != nil {
			t.Fatal(err)
		}
		if _, err := old.db.Exec(`INSERT INTO approval_requests (id, bot_id, thread_id, title, kind, server, tool, risk, options, state, created_at, expires_at)
			VALUES (?, 'b', 't', '', 'x', ?, ?, 'low', '[]', 'allowed', 1, 2)`, id, d[0], d[1]); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	s, err := Open(t.Context(), path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[string]domain.ToolClass{
		"send":   {Effect: domain.Sends, Asks: domain.Person},
		"shell":  {Effect: domain.RunsShell},
		"theirs": {},
		"page":   {},
	} {
		if d, err := s.AutoDecision(t.Context(), id); err != nil || d.Class != want {
			t.Errorf("%s: %+v %v, want %+v", id, d.Class, err, want)
		}
		if r, err := s.ApprovalRequest(t.Context(), id); err != nil || r.Class != want {
			t.Errorf("request %s: %+v %v, want %+v", id, r.Class, err, want)
		}
	}
	d := domain.AutoDecision{ID: "new", At: domain.Now(), BotID: "b", Class: domain.ToolClass{Effect: domain.Controls, Told: true}}
	if err := s.AddAutoDecision(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AutoDecision(t.Context(), "new"); err != nil || got.Class != d.Class {
		t.Errorf("%+v %v", got.Class, err)
	}
}
