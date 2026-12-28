package engine

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/domain"
)

func (e *safetyEnv) breakTable(name string) {
	e.T.Helper()
	db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(e.Files.SharedDir()), "a.db"))
	if err != nil {
		e.T.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(e.T.Context(), "ALTER TABLE "+name+" RENAME TO gone"); err != nil {
		e.T.Fatal(err)
	}
}

func TestMarksTakeTheSafeSideWhenALookupFails(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		gone string
		read func(*safetyEnv, *actor)
	}{
		"the group": {"groups", func(e *safetyEnv, a *actor) {
			a.Session = domain.GroupSession(e.Bot.ID, domain.NewID())
			a.markInput(t.Context(), e.Bot, &input{kind: domain.TurnByGroup}, "t1")
		}},
		"earlier steps": {"items", func(e *safetyEnv, a *actor) {
			a.markInput(t.Context(), e.Bot, &input{kind: domain.TurnByUser, again: &continuation{Turns: []string{"t0"}}}, "t1")
		}},
		"the bot of a call": {"bots", func(_ *safetyEnv, a *actor) { a.markOutside(approvalstest.ExecCall("cat notes.md"), "t1", nil) }},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSafetyEnv(t)
			a := newActor(e.Engine, domain.ChatSession(e.Bot.ID), t.Context())
			c.read(e, a)
			if e.Approvals.Marked(t.Context(), a.Session) && name != "the group" {
				t.Fatal("marked without a fault")
			}
			e.breakTable(c.gone)
			c.read(e, a)
			if marks, err := e.Store.OutsideMarks(t.Context(), a.Session, time.Time{}); err != nil || !slices.ContainsFunc(marks, func(m domain.OutsideMark) bool { return m.UntrustedLabel != "" }) {
				t.Fatalf("no mark (%v)", err)
			}
		})
	}
}

func TestOldWorkIsJudgedAgainBeforeItsMarksArePruned(t *testing.T) {
	t.Parallel()
	if markLife >= approvals.AutoDecisionTime {
		t.Fatalf("marks are pruned after %v, but only work older than %v is judged again", approvals.AutoDecisionTime, markLife)
	}
}
