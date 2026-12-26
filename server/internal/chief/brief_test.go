package chief

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

// A brief that says "nothing is due" because the database did not answer is
// worse than none: the run gets an error.
func TestNoRunWithoutWhatAcornKnows(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.call("", "work_add", map[string]any{"what": "Send the plan", "due": "2030-03-13 17:00"})
	r := f.routines()
	table := func(from, to string) {
		t.Helper()
		if _, err := f.st.DB().ExecContext(t.Context(), `ALTER TABLE `+from+` RENAME TO `+to); err != nil {
			t.Fatal(err)
		}
	}
	for _, unread := range []string{"chiefs", "told", "lessons", "work_items"} {
		table(unread, "away")
		for _, name := range []string{NameBrief, NameMail, NameDue} {
			if text, err := f.RunContext(t.Context(), f.bot, r[name], "turn"); err == nil {
				t.Errorf("%s without %s: %q and no error", name, unread, text)
			}
		}
		table("away", unread)
	}
	f.mail.err = errors.New("the copy of the mail is broken")
	if text, err := f.RunContext(t.Context(), f.bot, r[NameBrief], "turn"); err == nil {
		t.Errorf("a brief without the mail: %q and no error", text)
	}
}

// The run for due work lists what is due, and plans the next one.
func TestDueWorkIsListedAndTheNextOnePlanned(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.call("", "work_add", map[string]any{"what": "Send the contract", "due": "2030-03-13 17:00"})
	f.call("", "work_add", map[string]any{"what": "Order the stones", "due": "2030-03-14 16:00"})
	f.now = date("2030-03-13 15:00")
	text := f.context(f.routines()[NameDue], "turn")
	if !strings.Contains(text, "Send the contract") || strings.Contains(text, "stones") {
		t.Error(text)
	}
	if due := f.routines()[NameDue]; !due.Enabled || !due.Triggers[0].Schedule.At.Equal(date("2030-03-14 14:00")) {
		t.Errorf("the next run: %+v", due.Triggers[0].Schedule)
	}
}

// The brief gets the mail since the last one. When it is too much, the brief
// knows that some is missing.
func TestTheMailOfABrief(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.now = date("2030-03-14 07:00")
	mail := func(id string, at time.Time) domain.Letter {
		return domain.Letter{ID: id, From: "kim@lange.example", Subject: "Mail " + id, At: at}
	}
	f.mail.letters = []domain.Letter{mail("old", date("2030-03-13 06:59")), mail("first", date("2030-03-13 07:00"))}
	b := f.context(f.routines()[NameBrief], "turn")
	if strings.Contains(b, "Mail old") || !strings.Contains(b, "Mail first") || strings.Contains(b, "mailbox_search") {
		t.Errorf("the mail since the last brief:\n%s", b)
	}
	for i := range maxLetters {
		f.mail.letters = append(f.mail.letters, mail(fmt.Sprint(i), date("2030-03-13 08:00").Add(time.Duration(i)*time.Minute)))
	}
	b = f.context(f.routines()[NameBrief], "turn")
	if strings.Contains(b, "Mail first") || !strings.Contains(b, "Mail 0 ") || !strings.Contains(b, fmt.Sprintf("Mail %d ", maxLetters-1)) || !strings.Contains(b, "mailbox_search") {
		t.Errorf("with one mail too many:\n%s", b)
	}
}
