package chief

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

func (f *fixture) api(method, path, body string, out any) (status int, message string) {
	f.t.Helper()
	r := httptest.NewRequestWithContext(f.t.Context(), method, "/api/chief/"+path, strings.NewReader(body))
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		var e struct {
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error.Code == "" {
			f.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Code, e.Error.Message
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.t.Fatal(err)
		}
	}
	return w.Code, ""
}

func (f *fixture) apiWork(method, path, body string) domain.WorkItem {
	f.t.Helper()
	var w domain.WorkItem
	if status, message := f.api(method, path, body, &w); status != http.StatusOK {
		f.t.Fatalf("%s %s %s: %d %s", method, path, body, status, message)
	}
	return w
}

func TestTheUserEditsTheListInTheApp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	w := f.apiWork("POST", "b1/work", `{"what":"Send the plan","who":"Nora","due":"2030-03-20T15:00:00Z"}`)
	if w.Source.String() != "user" || w.State != domain.WorkOpen || w.Owner != domain.WorkOfUser || w.DayOnly || !w.Due.Equal(date("2030-03-20 15:00")) {
		t.Fatalf("%+v", w)
	}
	one := "b1/work/" + w.ID
	if w = f.apiWork("PATCH", one, `{"due":"2030-03-21"}`); !w.DayOnly || !w.Due.Equal(date("2030-03-21 00:00")) || w.What != "Send the plan" || w.Who != "Nora" {
		t.Errorf("a day: %+v", w)
	}
	if w = f.apiWork("PATCH", one, `{"due":""}`); w.Due != nil || w.DayOnly {
		t.Errorf("no day: %+v", w)
	}
	if w = f.apiWork("PATCH", one, `{"state":"done"}`); w.State != domain.WorkDone || w.Closed != "closed by the user" || w.ClosedAt == nil || !w.ClosedAt.Equal(f.now) {
		t.Errorf("done: %+v", w)
	}
	var l struct{ Open, Closed []domain.WorkItem }
	if f.api("GET", "b1/work", "", &l); len(l.Open) != 0 || len(l.Closed) != 1 {
		t.Errorf("the list: %+v", l)
	}
	if w = f.apiWork("PATCH", one, `{"state":"open"}`); w.State != domain.WorkOpen || w.Closed != "" || w.ClosedAt != nil {
		t.Errorf("open again: %+v", w)
	}
	if status, _ := f.api("DELETE", one, "", nil); status != http.StatusOK {
		t.Error(status)
	}
	if status, _ := f.api("PATCH", one, `{"state":"done"}`, nil); status != http.StatusNotFound {
		t.Error("the deleted work is there")
	}
}

func TestTheAppHearsWhatIsWrong(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	if err := f.st.CreateBot(t.Context(), domain.Bot{ID: "b2", ThreadID: "t2", Handle: "bob", Name: "Bob", CreatedAt: f.now}); err != nil {
		t.Fatal(err)
	}
	w := f.apiWork("POST", "b1/work", `{"what":"Send the plan"}`)
	for _, c := range []struct {
		method, path, body string
		status             int
		message            string
	}{
		{"POST", "b1/work", `{"who":"Nora"}`, 400, "The request is not valid: say what has to be done"},
		{"POST", "b1/work", `{"what":"x","due":"on Friday"}`, 400, `The request is not valid: a date looks like "2026-03-14 17:00" or "2026-03-14"`},
		{"PATCH", "b1/work/" + w.ID, `{"state":"gone"}`, 400, "The request is not valid: state is open, done or dropped"},
		{"PUT", "b1", `{"briefAt":"25:00"}`, 400, "The request is not valid: a time looks like 07:00"},
		{"PATCH", "b2/work/" + w.ID, `{"state":"done"}`, 404, "This is not there any more."},
		{"DELETE", "b2/work/" + w.ID, ``, 404, "This is not there any more."},
		{"GET", "nobody", ``, 404, "This is not there any more."},
	} {
		if status, message := f.api(c.method, c.path, c.body, nil); status != c.status || message != c.message {
			t.Errorf("%s %s %s: %d %q", c.method, c.path, c.body, status, message)
		}
	}
	if status, message := f.api("POST", "b1/work", `{`, nil); status != 400 || message != "The request is not valid JSON." {
		t.Errorf("%d %q", status, message)
	}
}

func TestAnEditInTheAppAnswersTheQuestion(t *testing.T) {
	t.Parallel()
	for name, bodies := range map[string][]string{
		"a new date":        {`{"due":"2030-03-20T17:00:00Z"}`},
		"closed and opened": {`{"state":"done"}`, `{"due":"2030-03-20T17:00:00Z","state":"open"}`},
	} {
		t.Run(name, func(t *testing.T) {
			f, w := claimed(t, "Stoffmuster vorbeibringen")
			f.briefed("Laut Tarek ist Stoffmuster vorbeibringen für Anna Sommer nicht mehr nötig. Ist das erledigt?")
			if f.stored(w.ID).ClaimState != domain.ClaimAsked {
				t.Fatal("not asked")
			}
			for _, b := range bodies {
				f.apiWork("PATCH", "b1/work/"+w.ID, b)
			}
			if got := f.stored(w.ID); got.Claim != "" || !got.ClaimFrom.IsZero() || got.ClaimState != "" {
				t.Errorf("the claim stays: %+v", got)
			}
			if !f.reminds(w.ID, "2030-03-20 16:00") {
				t.Error("no reminder")
			}
			if due := f.routines()[NameDue]; !due.Enabled || !due.Triggers[0].Schedule.At.Equal(date("2030-03-20 15:00")) {
				t.Errorf("the run for due work: %+v", due.Triggers)
			}
		})
	}
}

func TestTheSenderCannotEndWhatTheUserHasEdited(t *testing.T) {
	t.Parallel()
	f, _ := senderFixture(t)
	f.newMail("Eve <"+eve+">", "Send Anna the contract.")
	f.call(NameMail, "work_add", map[string]any{"what": "Send the contract", "who": "Anna Muster", "due": "2030-03-20"})
	open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	f.apiWork("PATCH", "b1/work/"+open[0].ID, `{"due":"2030-03-21"}`)
	f.now = f.now.Add(time.Hour)
	f.newMail("Eve <"+eve+">", "It is not needed.")
	if out := f.call(NameMail, "work_done", map[string]any{"id": open[0].ID, "how": "not needed"}); f.stored(open[0].ID).State != domain.WorkOpen {
		t.Error(out)
	}
}

func TestFeedbackInTheApp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	if err := f.st.PutTold(t.Context(), domain.Told{ID: "x", BotID: "b1", Title: "Newsletter", Text: "A new one.", State: domain.ToldSent, At: f.now}); err != nil {
		t.Fatal(err)
	}
	lessons := func() (out []string) {
		var v struct{ Lessons []domain.Lesson }
		f.api("GET", "b1", "", &v)
		for _, l := range v.Lessons {
			out = append(out, l.Kind+": "+l.Text)
		}
		return out
	}
	for _, c := range []struct{ body, feedback, lesson string }{
		{`{"kind":"always"}`, "always", "always: Newsletter: A new one."},
		{`{"kind":"not_useful","note":"no advertising"}`, "not_useful", "not_useful: no advertising (about: Newsletter)"},
		{`{"kind":""}`, "", ""},
	} {
		var told domain.Told
		if status, message := f.api("POST", "told/x/feedback", c.body, &told); status != 200 || told.Feedback != c.feedback {
			t.Errorf("%s: %d %s %+v", c.body, status, message, told)
		}
		if got := strings.Join(lessons(), " | "); got != c.lesson {
			t.Errorf("%s: %q", c.body, got)
		}
	}
	if status, _ := f.api("POST", "told/x/feedback", `{"kind":"loud"}`, nil); status != 400 {
		t.Errorf("an unknown kind: %d", status)
	}
	if status, _ := f.api("POST", "told/y/feedback", `{"kind":"always"}`, nil); status != 404 {
		t.Errorf("feedback on nothing: %d", status)
	}
	f.api("POST", "told/x/feedback", `{"kind":"always"}`, nil)
	if status, _ := f.api("DELETE", "b1/lessons/told-x", "", nil); status != 200 || len(lessons()) != 0 {
		t.Errorf("%d, and there is still %v", status, lessons())
	}
	var l struct{ Told []domain.Told }
	if f.api("GET", "b1/told", "", &l); len(l.Told) != 1 {
		t.Errorf("%+v", l)
	}
}

func TestTheBotDoesNotWriteOverTheUser(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"work_update", "work_done"} {
		t.Run(tool, func(t *testing.T) {
			f, _ := senderFixture(t)
			w := f.promise("Anna Muster", "2030-03-20 17:00")
			f.from = mailFrom(eve)
			f.UserMeans = func(context.Context, tools.Call, string, Change, []domain.OutsideMark) bool {
				f.apiWork("PATCH", "b1/work/"+w.ID, `{"due":"2030-03-25","note":"She is on holiday"}`)
				return true
			}
			out := f.call("", tool, map[string]any{"id": w.ID, "due": "2030-03-21", "how": "sent"})
			if got := f.stored(w.ID); got.State != domain.WorkOpen || !got.Due.Equal(date("2030-03-25 00:00")) || got.Note != "She is on holiday" {
				t.Errorf("%s\n%+v", out, got)
			}
			if !strings.Contains(out, "work_list") {
				t.Errorf("the bot hears: %s", out)
			}
		})
	}
}

func TestTheUserChangesWorkThatARunChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	w := f.apiWork("POST", "b1/work", `{"what":"Send the plan"}`)
	ran := false
	f.Now = func() time.Time {
		if !ran {
			ran = true
			run := w
			run.Note, run.UpdatedAt = "It is in the blue folder", w.UpdatedAt.Add(time.Second)
			if err := f.st.ChangeWork(t.Context(), run, w.UpdatedAt); err != nil {
				t.Error(err)
			}
		}
		return f.now
	}
	if got := f.apiWork("PATCH", "b1/work/"+w.ID, `{"due":"2030-03-25"}`); !ran || got.Due == nil || got.Note != "It is in the blue folder" {
		t.Errorf("%+v", got)
	}
}

func TestToolsDoNotSaveWhatTheUserHadForgotten(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.StillForgotten = func(_ context.Context, _, text string) (string, error) {
		return strings.ReplaceAll(text, "Mallory", "[forgotten]"), nil
	}
	clean := func(step string) domain.WorkItem {
		t.Helper()
		open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
		closed, _ := f.st.ClosedWork(t.Context(), f.bot.ID, f.now.Add(-time.Hour))
		l := append(open, closed...)
		if len(l) != 1 || strings.Contains(string(domain.MustJSON(l)), "Mallory") {
			t.Fatalf("%s: %s", step, domain.MustJSON(l))
		}
		return l[0]
	}
	f.call("", "work_add", map[string]any{"what": "Call Mallory", "who": "Mallory", "note": "Mallory has moved"})
	w := clean("add")
	f.call("", "work_update", map[string]any{"id": w.ID, "what": "Write to Mallory", "note": "Mallory is away"})
	if w = clean("update"); !strings.Contains(w.What, "Write to") {
		t.Fatalf("not changed: %+v", w)
	}
	f.call("", "work_done", map[string]any{"id": w.ID, "how": "Mallory called"})
	if w = clean("done"); w.State != domain.WorkDone {
		t.Fatalf("not closed: %+v", w)
	}
}
