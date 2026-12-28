package chief

import (
	"strings"
	"testing"
	"time"
)

func TestNewsThatCannotBeReadComeLater(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.ChatNews(t.Context(), f.bot.ID, false)
	f.now = f.now.Add(time.Hour)
	f.call(NameMail, "work_add", map[string]any{"what": "Send the receipts for February"})
	f.now = f.now.Add(time.Hour)
	if _, err := f.st.DB().ExecContext(t.Context(), `ALTER TABLE work_items RENAME TO work_items_away`); err != nil {
		t.Fatal(err)
	}
	if text, _ := f.ChatNews(t.Context(), f.bot.ID, false); text != "" {
		t.Fatal(text)
	}
	if _, err := f.st.DB().ExecContext(t.Context(), `ALTER TABLE work_items_away RENAME TO work_items`); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	if text, _ := f.ChatNews(t.Context(), f.bot.ID, false); !strings.Contains(text, "receipts for February") {
		t.Errorf("the news are gone: %q", text)
	}
}

func TestTheChatKnowsWhoChangedTheWork(t *testing.T) {
	t.Parallel()
	const fromRuns, inApp = "Changed by your runs", "the user, in the app"
	f := newFixture(t)
	f.on()
	f.call("", "work_add", map[string]any{"what": "Send the receipts for February"})
	open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	news := func() string {
		f.now = f.now.Add(time.Minute)
		text, _ := f.ChatNews(t.Context(), f.bot.ID, false)
		f.now = f.now.Add(time.Minute)
		return text
	}
	if text := news(); text != "" {
		t.Errorf("its own work: %s", text)
	}
	f.apiWork("PATCH", "b1/work/"+open[0].ID, `{"due":"2030-03-20"}`)
	if text := news(); !strings.Contains(text, "receipts") || !strings.Contains(text, inApp) || strings.Contains(text, fromRuns) {
		t.Errorf("an edit of the user: %s", text)
	}
	f.call("", "work_update", map[string]any{"id": open[0].ID, "due": "2030-03-21"})
	if text := news(); text != "" {
		t.Errorf("its own change after that: %s", text)
	}
	f.from = mailFrom(eve)
	f.call(NameMail, "work_update", map[string]any{"id": open[0].ID, "note": "She has moved"})
	if text := news(); !strings.Contains(text, "receipts") || !strings.Contains(text, fromRuns) || strings.Contains(text, inApp) {
		t.Errorf("a change of a run: %s", text)
	}
}

func TestTheChatIsMarkedWhenARunToldTheUser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.ChatNews(t.Context(), f.bot.ID, false)
	f.now = f.now.Add(time.Minute)
	f.call(NameMail, "tell_user", map[string]any{"title": "Flight", "text": "It leaves an hour earlier.", "why_now": "You have to go now.", "act_by": "2030-03-13 11:00"})
	f.now = f.now.Add(time.Minute)
	if text, from := f.ChatNews(t.Context(), f.bot.ID, false); text != "" || len(from) != 1 || from[0].Label != "What your runs told the user" {
		t.Errorf("%q, from %+v", text, from)
	}
}
