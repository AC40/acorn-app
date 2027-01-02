package ntfy

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
)

type desk struct {
	t     *testing.T
	s     *Service
	web   *servers
	inUse atomic.Bool
	stop  func()
}

func atTheDesk(t *testing.T, f func(t *testing.T, d *desk)) {
	synctest.Test(t, func(t *testing.T) {
		s, web := newService(t)
		now := domain.Now()
		if err := s.Store.CreateBot(t.Context(), domain.Bot{ID: "clover", Handle: "clover", Name: "Clover", ThreadID: "home", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		d := &desk{t: t, s: s, web: web}
		d.inUse.Store(true)
		s.AppOnline = func(context.Context) bool { return d.inUse.Load() }
		d.start()
		defer func() { d.stop() }()
		time.Sleep(2 * time.Minute)
		f(t, d)
	})
}

func (d *desk) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s := d.s
	go func() { s.Run(ctx); close(done) }()
	d.stop = func() { cancel(); <-done }
	synctest.Wait()
}

func (d *desk) restart() {
	d.stop()
	old := d.s
	d.s = New(old.Deps)
	d.s.http.Transport = d.web
	d.start()
}

func (d *desk) note(id string) {
	d.t.Helper()
	n := domain.Notification{ID: id, BotID: "clover", Title: "News", CreatedAt: time.Now()}
	if err := d.s.Store.CreateNotification(d.t.Context(), n); err != nil {
		d.t.Fatal(err)
	}
	d.s.Bus.Publish(events.TypeNotification, n)
	synctest.Wait()
}

func (d *desk) ask(id string) domain.ApprovalRequest {
	d.t.Helper()
	r := domain.ApprovalRequest{ID: id, BotID: "clover", ThreadID: "home", Kind: approvals.KindExecute, Title: "Run it", State: domain.ApprovalPending, CreatedAt: time.Now()}
	if err := d.s.Store.CreateApprovalRequest(d.t.Context(), r); err != nil {
		d.t.Fatal(err)
	}
	d.s.Bus.Publish(events.TypeApprovalRequest, r)
	synctest.Wait()
	return r
}

func (d *desk) answerRequest(r domain.ApprovalRequest) {
	d.t.Helper()
	now := time.Now()
	r.State, r.DecidedAt = domain.ApprovalAllowed, &now
	if err := d.s.Store.ResolveApprovalRequest(d.t.Context(), r, nil); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) leave() { d.inUse.Store(false) }

func (d *desk) sent() (texts []string) {
	synctest.Wait()
	for _, r := range d.web.requests() {
		texts = append(texts, r.text)
	}
	return texts
}

func (d *desk) wantSent(when string, want ...string) {
	d.t.Helper()
	if got := d.sent(); strings.Join(got, "|") != strings.Join(want, "|") {
		d.t.Errorf("%s: sent %q, want %q", when, got, want)
	}
}

func TestAnAlertWaitsUntilTheUserLeaves(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		d.ask("a")
		time.Sleep(time.Hour)
		d.wantSent("at the desk")
		left := time.Now()
		d.leave()
		time.Sleep(time.Minute)
		d.wantSent("after leaving", "Clover needs your approval")
		if wait := d.web.requests()[0].at.Sub(left); wait < goneFor || wait > goneFor+lookEvery {
			t.Errorf("it took %s", wait)
		}
		time.Sleep(24 * time.Hour)
		d.restart()
		time.Sleep(time.Hour)
		d.wantSent("later", "Clover needs your approval")
	})
}

func TestAShortBreakInTheConnectionIsNotLeaving(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		d.ask("a")
		for range 5 {
			d.leave()
			time.Sleep(goneFor - time.Second)
			d.inUse.Store(true)
			time.Sleep(lookEvery)
		}
		d.wantSent("still there")
	})
}

func TestOnlyWhatStillWaitsIsSent(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		ctx := t.Context()
		d.answerRequest(d.ask("answered"))
		d.note("read")
		d.note("snoozed")
		d.note("open")
		if _, err := d.s.Store.MarkNotificationsRead(ctx, []string{"read"}, false); err != nil {
			t.Fatal(err)
		}
		if err := d.s.Store.SnoozeNotification(ctx, "snoozed", domain.Ptr(time.Now().Add(100*time.Hour))); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"seen", "unseen"} {
			say(t, d.s.Store, "home", id, spoken(id, "Done", nil))
			turn := turnEvent{ThreadID: "home", BotID: "clover", TurnID: id, Trigger: domain.TurnByUser}
			d.s.Bus.Publish(events.TypeTurnStarted, turn)
			d.s.Bus.Publish(events.TypeTurnCompleted, turn)
			synctest.Wait()
			if id == "seen" {
				it, err := d.s.Store.Item(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if err := d.s.Store.MarkRead(ctx, "home", it.Seq); err != nil {
					t.Fatal(err)
				}
			}
		}
		d.leave()
		time.Sleep(time.Minute)
		d.wantSent("after leaving", "Clover has news for you\nClover answered")
	})
}

func TestWhatIsDueTogetherIsOneShortMessage(t *testing.T) {
	s, _ := newService(t)
	ns := []news{{kind: kindAnswer, who: "Ada", chat: "a", link: "x"}, {kind: kindNote, who: "Bo", chat: "b"}, {kind: kindAnswer, who: "Ada", chat: "a"},
		{kind: kindQuestion, who: "Cy", chat: "c"}, {kind: kindNote, who: "Di", chat: "d"}, {kind: kindNote, who: "Di", chat: "d"}}
	for _, full := range []bool{false, true} {
		m := s.messageAbout(t.Context(), Settings{FullText: full}, ns, false)
		if m.Title != "6 things wait for you" || m.Message != "Cy asks you something\nAda answered (2)\nBo has news for you\nand 2 more" || m.Click != inboxLink || m.Priority != 4 {
			t.Errorf("%+v", m)
		}
	}
	m := s.messageAbout(t.Context(), Settings{}, []news{ns[0], ns[2]}, false)
	if m.Message != "Ada answered (2)" || m.Click != "x" || m.Priority != 0 {
		t.Errorf("%+v", m)
	}
}

func TestARestartKeepsWhatIsStillRight(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		d.note("old")
		time.Sleep(keptFor - time.Hour)
		d.note("new")
		d.stop()
		time.Sleep(2 * time.Hour)
		d.restart()
		d.leave()
		time.Sleep(timeToReconnect - lookEvery)
		d.wantSent("before the apps had time to connect again")
		time.Sleep(time.Minute)
		d.wantSent("after the restart", "Clover has news for you")
		d.restart()
		time.Sleep(time.Hour)
		d.wantSent("after one more", "Clover has news for you")
	})
}

func TestARestartDuringATryLosesNothing(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		d.web.answer("a.example", 503)
		d.note("n")
		d.leave()
		time.Sleep(goneFor + 2*lookEvery)
		if n := len(d.sent()); n != 2 {
			t.Fatalf("%d tries", n)
		}
		d.stop()
		d.web.answer("a.example", 200)
		d.restart()
		time.Sleep(time.Hour)
		if n := len(d.sent()); n != 3 {
			t.Errorf("%d tries", n)
		}
	})
}

func TestKeptAlertsFollowTheSettingsOfNow(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		d.note("n")
		d.ask("a")
		set(t, d.s, Input{Approvals: domain.Ptr(false)})
		d.leave()
		time.Sleep(time.Minute)
		d.wantSent("without approvals", "Clover has news for you")
		set(t, d.s, Input{Approvals: domain.Ptr(true)})
		time.Sleep(time.Hour)
		d.wantSent("switched on again", "Clover has news for you")
	})
}

func TestNewsJoinsWhatIsAboutToGo(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		d.note("1")
		d.leave()
		time.Sleep(goneFor / 2)
		d.note("2")
		time.Sleep(time.Minute)
		d.wantSent("one message", "Clover has news for you (2)")
		d.note("3")
		d.wantSent("nobody is there, so at once", "Clover has news for you (2)", "Clover has news for you")
	})
}

func TestNotTooMuchIsKept(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		for i := range maxKept + 5 {
			d.note(fmt.Sprint(i))
		}
		if n := len(d.s.kept); n != maxKept {
			t.Errorf("%d kept", n)
		}
	})
}

func TestAReminderSaysSo(t *testing.T) {
	atTheDesk(t, func(t *testing.T, d *desk) {
		d.leave()
		a, b := d.ask("a"), d.ask("b")
		d.s.Remind(t.Context(), []domain.ApprovalRequest{a})
		d.sent()
		d.answerRequest(a)
		d.s.Remind(t.Context(), []domain.ApprovalRequest{a})
		d.s.Remind(t.Context(), []domain.ApprovalRequest{a, b})
		need := "Clover needs your approval"
		d.wantSent("reminders", need, need, "Reminder: "+need, "Reminder: "+need)
	})
}
