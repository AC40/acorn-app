package chief

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
)

func (f *fixture) folders() string {
	f.t.Helper()
	out := ""
	for _, t := range f.routines()[NameSent].Triggers {
		out += t.Event.AccountID + ":" + t.Event.Folder + " "
	}
	return out
}

func TestTheRoutineForSentMailOutlivesAMailServerThatIsAway(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	away := map[string]bool{}
	names := map[string]string{"m1": "Sent", "m2": "Gesendet"}
	f.mail.sentFolder = func(_ context.Context, account string) (string, error) {
		if away[account] {
			return "", errors.New("the server is away")
		}
		return names[account], nil
	}
	f.on()
	sent := f.routines()[NameSent]
	if _, err := f.Routines.Update(t.Context(), sent.ID, domain.RoutinePatch{Enabled: domain.Ptr(false)}); err != nil {
		t.Fatal(err)
	}
	pass := func(step, want string) {
		t.Helper()
		if err := f.Sync(t.Context(), f.bot.ID); err != nil {
			t.Fatal(err)
		}
		if got := f.folders(); got != want {
			t.Errorf("%s: %q, want %q", step, got, want)
		}
	}
	away["m1"] = true
	pass("away", "m1:Sent ")
	f.mail.accounts = append(f.mail.accounts, domain.MailAccount{ID: "m2"})
	pass("one is away, one is new", "m1:Sent m2:Gesendet ")
	away["m1"], names["m1"] = false, "Outbox"
	pass("back, with another folder", "m1:Outbox m2:Gesendet ")
	if got := f.routines()[NameSent]; got.ID != sent.ID || got.Enabled {
		t.Errorf("the routine is a new one: %v, switched on: %v", got.ID != sent.ID, got.Enabled)
	}
	f.mail.accounts = f.mail.accounts[1:]
	away["m1"] = true
	pass("the account is gone", "m2:Gesendet ")
	names["m2"] = ""
	pass("no such folder", "")
	if _, ok := f.routines()[NameSent]; ok {
		t.Error("the routine is still there")
	}
}

func TestWorkIsSavedWhileAMailServerIsSlow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	asked, answer := make(chan struct{}), make(chan struct{})
	f.mail.sentFolder = func(context.Context, string) (string, error) {
		close(asked)
		<-answer
		return "Sent", nil
	}
	synced := make(chan error)
	go func() { synced <- f.Sync(context.WithoutCancel(t.Context()), f.bot.ID) }()
	<-asked
	saved := make(chan struct{})
	go func() {
		f.apiWork("POST", "b1/work", `{"what":"Send the plan","due":"2030-03-13T17:00:00Z"}`)
		close(saved)
	}()
	select {
	case <-saved:
	case <-time.After(5 * time.Second):
		t.Error("the work waits for the mail server")
	}
	close(answer)
	if err := <-synced; err != nil {
		t.Fatal(err)
	}
	<-saved
	if due := f.routines()[NameDue]; !due.Enabled || !due.Triggers[0].Schedule.At.Equal(date("2030-03-13 15:00")) {
		t.Errorf("due work: %+v", due.Triggers)
	}
}

func TestAnOlderAnswerOfTheMailServerDoesNotWin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	asked, answer := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f.mail.sentFolder = func(context.Context, string) (string, error) {
		if calls.Add(1) > 1 {
			return "New", nil
		}
		close(asked)
		<-answer
		return "Old", nil
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- f.Sync(t.Context(), f.bot.ID) }()
	<-asked
	go func() { second <- f.Sync(t.Context(), f.bot.ID) }()
	select {
	case err := <-second:
		t.Errorf("the second pass did not wait for the first: %v", err)
		second <- err
	case <-time.After(300 * time.Millisecond):
	}
	close(answer)
	if err := errors.Join(<-first, <-second); err != nil {
		t.Fatal(err)
	}
	if got := f.folders(); got != "m1:New " {
		t.Errorf("the folder is %q", got)
	}
}
