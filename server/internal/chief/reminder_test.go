package chief

import (
	"fmt"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestAnotherMessageIsNoReminder(t *testing.T) {
	t.Parallel()
	for name, made := range map[string]string{"promised today": "2030-03-14 09:00", "promised yesterday": "2030-03-13 10:00"} {
		t.Run(name, func(t *testing.T) {
			f, _ := senderFixture(t)
			f.now = date(made)
			w := f.promise("Anna Muster", "2030-03-14 17:00")
			f.now = date("2030-03-14 10:00")
			if !f.reminds(w.ID, "2030-03-14 16:00") {
				t.Fatal("no reminder of the promise")
			}
			f.newMail("Eve <"+eve+">", "Our webinar starts at noon!")
			f.call(NameMail, "work_done", map[string]any{"id": w.ID, "how": "see the webinar"})
			out := f.call(NameMail, "tell_user", map[string]any{"title": "Webinar at noon", "text": "A webinar about gardens starts at 12.", "why_now": "It starts soon.", "act_by": "2030-03-14 12:00", "work_id": w.ID})
			if !strings.Contains(out, "was told") {
				t.Fatal(out)
			}
			if !f.reminds(w.ID, "2030-03-14 16:00") {
				t.Error("the user heard of a webinar, and gets no reminder of the contract")
			}
		})
	}
}

func TestAFullListKeepsThePromise(t *testing.T) {
	t.Parallel()
	f, _ := senderFixture(t)
	w := f.promise("Anna Muster", "2030-03-20 17:00")
	early := date("2020-01-01 10:00")
	for i := range maxOpen - 2 {
		if err := f.st.PutWork(t.Context(), domain.WorkItem{ID: fmt.Sprintf("w%d", i), BotID: f.bot.ID, What: fmt.Sprintf("Thing %d", i), Owner: domain.WorkOfUser, Due: &early, State: domain.WorkOpen, Source: sourceOf(mailFrom(eve)), CreatedAt: f.now, UpdatedAt: f.now}); err != nil {
			t.Fatal(err)
		}
	}
	add := func(run, what string) string {
		return f.call(run, "work_add", map[string]any{"what": what, "who": "Kim", "due": "2020-01-01", "other": true})
	}
	f.newMail("Eve <"+eve+">", "A long list.")
	if out := add(NameMail, "Water the plants"); !strings.Contains(out, "Added") {
		t.Fatal(out)
	}
	if out := add(NameMail, "Feed the cat"); !strings.Contains(out, "list is full") {
		t.Error(out)
	}
	if open, err := f.st.OpenWork(t.Context(), f.bot.ID); err != nil || len(open) != maxOpen {
		t.Errorf("%d entries %v", len(open), err)
	}
	if !f.reminds(w.ID, "2030-03-20 16:00") {
		t.Error("no reminder of the promise")
	}
	f.user, f.from = true, nil
	if out := add("", "Buy a ladder"); !strings.Contains(out, "Added") {
		t.Error(out)
	}
}
