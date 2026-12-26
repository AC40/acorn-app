package chief

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/notify"
	"acorn/internal/outside"
	"acorn/internal/routines"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

type fakeMail struct {
	accounts []domain.MailAccount
	letters  []domain.Letter // one without a time has just come
	err      error           // of reading them
	now      func() time.Time
	// sentFolder answers for an account; nil: each has the folder "Sent".
	sentFolder func(ctx context.Context, account string) (string, error)
}

func (m *fakeMail) ForBot(context.Context, string) ([]domain.MailAccount, error) {
	return m.accounts, nil
}
func (m *fakeMail) SentFolder(ctx context.Context, account string) (string, error) {
	if m.sentFolder != nil {
		return m.sentFolder(ctx, account)
	}
	return "Sent", nil
}

// Since is the mail from a time on, the oldest first; with more than limit the
// newest ones.
func (m *fakeMail) Since(_ context.Context, _ string, since time.Time, limit int) (out []domain.Letter, err error) {
	for _, l := range m.letters {
		if l.At.IsZero() {
			l.At = m.now()
		}
		if !l.At.Before(since) {
			out = append(out, l)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.Letter) int { return a.At.Compare(b.At) })
	return out[max(0, len(out)-limit):], m.err
}

type sources struct{ routines.EventSource }

func (sources) Normalize(context.Context, *domain.EventConfig) error { return nil }
func (sources) AccountName(context.Context, string) string           { return "" }

type fixture struct {
	*Service
	t     *testing.T
	st    *store.Store
	mail  *fakeMail
	bot   domain.Bot
	now   time.Time
	user  bool // the call is made in a turn of the user
	from  []domain.OutsideMark
	marks []outside.Source
}

// MarkOutside keeps what a turn has read.
func (f *fixture) MarkOutside(_ context.Context, src outside.Source) { f.marks = append(f.marks, src) }

func (f *fixture) TurnOf(context.Context, tools.Call) string { return "t" }

func (f *fixture) TellLater(context.Context, string, string) {}

func date(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
	if err != nil {
		panic(err)
	}
	return t
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(t.Context(), storetest.File(t, filepath.Join(t.TempDir(), "acorn.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	bus := events.NewBus(1024)
	f := &fixture{t: t, st: st, mail: &fakeMail{accounts: []domain.MailAccount{{ID: "m1"}}}, now: date("2030-03-13 10:00"),
		bot: domain.Bot{ID: "b1", ThreadID: "t1", Handle: "ada", Name: "Ada", CreatedAt: domain.Now()}}
	if err := st.CreateBot(t.Context(), f.bot); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(t.Context(), usertz.SettingKey, "UTC"); err != nil {
		t.Fatal(err)
	}
	f.mail.now = func() time.Time { return f.now }
	n := notify.New(st, bus)
	rs := routines.New(routines.Deps{Store: st, Bus: bus, Notify: n, Apps: sources{}, Env: struct{ routines.WatchEnv }{}, Engine: struct{ routines.Enqueuer }{}, // none of them runs
		Sender: func(context.Context, string, domain.EventConfig, appevents.Event) string { return "" }})
	f.Service = New(Deps{Store: st, Engine: f, Routines: rs, Mail: f.mail, Notify: n, Writer: threads.New(st, bus), Bus: bus,
		Calendar: func(context.Context, string) bool { return true },
		Reading:  func(context.Context, string, string) ([]domain.OutsideMark, bool) { return f.from, f.user },
		// Nobody is known, no check says yes, and nothing was forgotten.
		Marker:         f,
		MarkKept:       func(context.Context, string, string, string) {},
		Partner:        func(context.Context, string, string) bool { return false },
		Wrote:          func(context.Context, string) bool { return false },
		Familiar:       func(context.Context, string, string, time.Time) bool { return false },
		MailDoes:       func(context.Context, tools.Call, string, Change, domain.Letter) bool { return false },
		UserMeans:      func(context.Context, tools.Call, string, Change, []domain.OutsideMark) bool { return false },
		StillForgotten: func(_ context.Context, _, text string) (string, error) { return text, nil },
		Now:            func() time.Time { return f.now }})
	return f
}

func (f *fixture) on() {
	f.t.Helper()
	if _, err := f.Set(f.t.Context(), f.bot.ID, Patch{On: domain.Ptr(true)}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) routines() map[string]domain.Routine {
	f.t.Helper()
	l, err := f.Routines.List(f.t.Context(), f.bot.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]domain.Routine{}
	for _, r := range l {
		out[r.Name] = r
	}
	return out
}

// tools are those of the session of a routine ("" = the chat).
func (f *fixture) tools(routine string) (id string, ts []tools.Tool) {
	f.t.Helper()
	if routine != "" {
		r, ok := f.routines()[routine]
		if !ok {
			f.t.Fatalf("no routine %q", routine)
		}
		id = r.ID
	}
	ts, err := Provider{S: f.Service, Inner: none{}}.ToolsFor(tools.WithCall(f.t.Context(), tools.Call{Session: domain.RoutineSession(f.bot.ID, id)}), f.bot.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return id, ts
}

func (f *fixture) hasTool(routine, name string) bool {
	f.t.Helper()
	_, ts := f.tools(routine)
	return slices.ContainsFunc(ts, func(x tools.Tool) bool { return x.Name == name })
}

// call uses a tool that the session has, and returns its answer.
func (f *fixture) call(routine, name string, args map[string]any) string {
	f.t.Helper()
	id, ts := f.tools(routine)
	i := slices.IndexFunc(ts, func(x tools.Tool) bool { return x.Name == name })
	if i < 0 {
		f.t.Fatalf("the session of %q has no tool %s", routine, name)
	}
	res, err := ts[i].Handler(f.t.Context(), tools.Call{Session: domain.RoutineSession(f.bot.ID, id), Args: domain.MustJSON(args)})
	if err != nil {
		f.t.Fatal(err)
	}
	if len(res.Content) != 1 {
		f.t.Fatalf("%s: %+v", name, res)
	}
	return res.Content[0].Text
}

// context is what a run gets from Acorn.
func (f *fixture) context(r domain.Routine, turnID string) string {
	f.t.Helper()
	text, err := f.RunContext(f.t.Context(), f.bot, r, turnID)
	if err != nil {
		f.t.Fatal(err)
	}
	return text
}

type none struct{}

func (none) ToolsFor(context.Context, string) ([]tools.Tool, error) {
	var out []tools.Tool
	for _, n := range []string{"memory_search", "memory_save", "mailbox_read", "mailbox_draft", "mailbox_send", "mailbox_reply", "calendar_event_delete", "web_fetch", "notify_user"} {
		out = append(out, tools.Tool{Name: n})
	}
	return out, nil
}

func TestSwitchMakesAndRemovesTheRoutines(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if c, err := f.Settings(t.Context(), f.bot.ID); err != nil || c.On || len(f.routines()) != 0 {
		t.Fatal("it is on by itself")
	}
	mine, err := f.Routines.Create(t.Context(), domain.RoutineInput{BotID: f.bot.ID, Name: NameBrief, Prompt: "Mine.", Enabled: true, Notify: domain.NotifyAlways,
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleCron, Cron: "0 9 * * *", Timezone: "UTC"}}}}, "user")
	if err != nil {
		t.Fatal(err)
	}
	f.on()
	l, _ := f.Routines.List(t.Context(), f.bot.ID)
	if len(l) != 5 { // the user's own one and four of Acorn
		t.Fatalf("%d routines", len(l))
	}
	// A second time changes nothing, and what the user paused stays paused.
	mail := f.routines()[NameMail]
	if _, err := f.Routines.Update(t.Context(), mail.ID, domain.RoutinePatch{Enabled: domain.Ptr(false), Prompt: domain.Ptr("Send me all.")}); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(t.Context(), f.bot.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.routines()[NameMail]; got.ID != mail.ID || got.Enabled || got.Prompt != promptMail(true) {
		t.Fatalf("after the second sync: %v %v", got.ID == mail.ID, got.Enabled)
	}
	if _, err := f.Set(t.Context(), f.bot.ID, Patch{BriefAt: domain.Ptr("6:30")}); err != nil {
		t.Fatal(err)
	}
	found := false
	l, _ = f.Routines.List(t.Context(), f.bot.ID)
	for _, r := range l {
		for _, tr := range r.Triggers {
			found = found || tr.Schedule != nil && tr.Schedule.Cron == "30 6 * * *"
		}
	}
	if !found {
		t.Fatal("the brief did not move")
	}
	f.mail.accounts = nil
	if err := f.Sync(t.Context(), f.bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.routines()[NameMail]; ok {
		t.Fatal("the routine for mail outlived the account")
	}
	if _, err := f.Set(t.Context(), f.bot.ID, Patch{On: domain.Ptr(false)}); err != nil {
		t.Fatal(err)
	}
	l, _ = f.Routines.List(t.Context(), f.bot.ID)
	if len(l) != 1 || l[0].ID != mine.ID {
		t.Fatalf("the switch left %d routines", len(l))
	}
	for _, bad := range []Patch{{BriefAt: domain.Ptr("25:00")}, {Budget: domain.Ptr(-1)}, {Budget: domain.Ptr(99)}} {
		if _, err := f.Set(t.Context(), f.bot.ID, bad); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
}

func TestJudge(t *testing.T) {
	t.Parallel()
	c := domain.ChiefSettings{BriefAt: "07:00", Budget: 3, QuietFrom: "22:00", QuietTo: "07:00"}
	at := func(s string) *time.Time { x := date(s); return &x }
	sent := func(n int) (l []domain.Told) {
		for i := range n {
			l = append(l, domain.Told{ID: string(rune('a' + i)), Title: strings.Repeat("x", i+6), State: domain.ToldSent, At: date("2030-03-13 08:00")})
		}
		return l
	}
	for _, x := range []struct {
		name, now string
		by        *time.Time
		recent    []domain.Told
		reminder  bool
		wished    bool
		briefed   bool
		workID    string
		want      verdict
	}{
		{name: "nothing is lost", now: "2030-03-13 10:00", want: hold},
		{name: "today", now: "2030-03-13 10:00", by: at("2030-03-13 15:00"), want: send},
		{name: "before the brief helps", now: "2030-03-13 21:00", by: at("2030-03-14 07:45"), want: send},
		{name: "the brief is early enough", now: "2030-03-13 10:00", by: at("2030-03-14 12:00"), want: hold},
		{name: "too late", now: "2030-03-13 10:00", by: at("2030-03-13 09:00"), want: hold},
		{name: "at night, urgent", now: "2030-03-13 23:30", by: at("2030-03-14 05:30"), want: send},
		{name: "at night, later", now: "2030-03-13 23:30", by: at("2030-03-14 11:00"), want: hold},
		{name: "budget used", now: "2030-03-13 10:00", by: at("2030-03-13 17:00"), recent: sent(3), want: hold},
		{name: "budget used, but urgent", now: "2030-03-13 10:00", by: at("2030-03-13 12:00"), recent: sent(3), want: send},
		{name: "a reminder leaves the last place", now: "2030-03-13 10:00", by: at("2030-03-13 12:00"), recent: sent(2), reminder: true, briefed: true, want: hold},
		{name: "a reminder that no brief had", now: "2030-03-13 10:00", by: at("2030-03-13 12:00"), recent: sent(2), reminder: true, want: send},
		{name: "wished", now: "2030-03-13 10:00", wished: true, want: send},
		{name: "wished, at night", now: "2030-03-13 23:30", wished: true, want: hold},
		{name: "wished, budget used", now: "2030-03-13 10:00", recent: sent(3), wished: true, want: hold},
		{name: "same work", now: "2030-03-13 10:00", by: at("2030-03-13 12:00"), workID: "w", recent: []domain.Told{{WorkID: "w", Title: "t", State: domain.ToldSent, At: date("2030-03-13 09:00")}}, want: known},
		{name: "same work, long ago", now: "2030-03-13 10:00", by: at("2030-03-13 12:00"), workID: "w", recent: []domain.Told{{WorkID: "w", Title: "t", State: domain.ToldSent, At: date("2030-03-09 09:00")}}, want: send},
	} {
		got, why := judge(c, date(x.now), x.recent, domain.Told{Title: "The plumber comes earlier", Text: "He comes at 15:00 today", ActBy: x.by, Reminder: x.reminder, WorkID: x.workID}, x.wished, x.briefed)
		if got != x.want {
			t.Errorf("%s: %d (%s), want %d", x.name, got, why, x.want)
		}
	}
	c.QuietFrom, c.QuietTo = "13:00", "15:00"
	if q, end := quiet(c, date("2030-03-13 14:00")); !q || !end.Equal(date("2030-03-13 15:00")) {
		t.Error("quiet hours at noon")
	}
}

func TestTellOnceAndTheBriefGetsTheRest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	plumber := map[string]any{"title": "Plumber comes at 15:00", "text": "The plumber Muster comes today at 15:00 and not tomorrow.", "why_now": "You are not at home then.", "act_by": "2030-03-13 15:00", "prepared": "His number is 030 123."}
	if out := f.call(NameMail, "tell_user", plumber); !strings.Contains(out, "was told") {
		t.Fatal(out)
	}
	if out := f.call(NameMail, "tell_user", plumber); !strings.Contains(out, "Not sent") {
		t.Fatal(out)
	}
	if out := f.call(NameMail, "tell_user", map[string]any{"title": "Price", "text": "The printer costs 40 euros more.", "act_by": ""}); !strings.Contains(out, "next brief") {
		t.Fatal(out)
	}
	// A reason without a time is a slip, and not a thing to keep back in silence.
	if out := f.call(NameMail, "tell_user", map[string]any{"title": "Guests", "text": "They come at six and not at seven.", "why_now": "It is tonight."}); !strings.Contains(out, "act_by") || !strings.Contains(out, "Thu 14 Mar 07:00") {
		t.Fatal(out)
	}
	ns, err := f.st.Notifications(t.Context(), 10)
	if err != nil || len(ns) != 1 || ns[0].ItemID == nil || !strings.Contains(ns[0].Body, "not at home") || !strings.Contains(ns[0].Body, "030 123") {
		t.Fatalf("notifications %+v %v", ns, err)
	}
	it, err := f.st.Item(t.Context(), *ns[0].ItemID)
	if err != nil || !strings.Contains(string(it.Data), `"told"`) {
		t.Fatalf("message %s %v", it.Data, err)
	}
	f.now = date("2030-03-14 07:00")
	f.mail.letters = []domain.Letter{{ID: "x1", From: "a@example.org", Subject: "Hello", Text: "Text", At: f.now.Add(-time.Hour)}}
	brief := f.context(f.routines()[NameBrief], "turn")
	for _, want := range []string{"Waits for this brief", "40 euros", "was told this since", "Plumber", "a@example.org"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}
	f.Reported(t.Context(), f.bot.ID, f.routines()[NameBrief], "The printer costs 40 euros more.")
	if again := f.context(f.routines()[NameBrief], "turn"); strings.Contains(again, "40 euros") {
		t.Error("a held thing comes in two briefs")
	}
}

// What waits for the brief waits until one has reached the user: a run that
// fails is started again, and the new one has to have it, too.
func TestWhatWaitsSurvivesABriefThatFails(t *testing.T) {
	t.Parallel()
	for _, workList := range []bool{true, false} {
		f := newFixture(t)
		f.on()
		if _, err := f.Set(t.Context(), f.bot.ID, Patch{WorkList: &workList}); err != nil {
			t.Fatal(err)
		}
		brief := func() string { return f.context(f.routines()[NameBrief], "turn") }
		f.call(NameMail, "tell_user", map[string]any{"title": "Price", "text": "The printer costs 40 euros more."})
		f.now = date("2030-03-14 07:00")
		for range 2 {
			if b := brief(); !strings.Contains(b, "40 euros") {
				t.Fatalf("the brief lacks it:\n%s", b)
			}
		}
		// A run beside the brief holds one more: this brief did not have it.
		f.now = date("2030-03-14 07:01")
		f.call(NameMail, "tell_user", map[string]any{"title": "Guests", "text": "Nine people come to the dinner on Sunday."})
		f.Reported(t.Context(), f.bot.ID, f.routines()[NameBrief], "The printer costs 40 euros more.")
		f.now = date("2030-03-15 07:00")
		if b := brief(); strings.Contains(b, "40 euros") || !strings.Contains(b, "Nine people") {
			t.Errorf("the next brief, work list %v:\n%s", workList, b)
		}
	}
}

// What the brief of the morning had is no news at nine, unless it changed.
func TestWhatTheBriefHadIsNoNews(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.now = date("2030-03-12 15:00")
	if out := f.call("", "work_add", map[string]any{"what": "Send the signed contract to Muster GmbH", "who": "Anna Muster", "due": "2030-03-13 17:00"}); !strings.Contains(out, "Added") {
		t.Fatal(out)
	}
	f.now = date("2030-03-13 09:40")
	w, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	tell := map[string]any{"title": "Contract due today", "text": "Anna Muster waits for the signed contract for Muster GmbH until 17:00.", "why_now": "It is due today.", "act_by": "2030-03-13 17:00"}
	if out := f.call(NameMail, "tell_user", tell); !strings.Contains(out, "from the last brief") {
		t.Fatal(out)
	}
	if out := f.call(NameMail, "work_update", map[string]any{"id": w[0].ID, "due": "2030-03-13 12:00"}); !strings.Contains(out, "Changed") {
		t.Fatal(out)
	}
	tell["act_by"] = "2030-03-13 12:00"
	if out := f.call(NameMail, "tell_user", tell); !strings.Contains(out, "was told") {
		t.Fatal(out)
	}
}

func TestRunsHaveFewTools(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	names := func(routine string) (out []string) {
		_, ts := f.tools(routine)
		for _, x := range ts {
			out = append(out, x.Name)
		}
		return out
	}
	if slices.Contains(names(""), "work_add") {
		t.Fatal("a bot that is no chief of staff has the list")
	}
	f.on()
	if n := names(""); !slices.Contains(n, "work_add") || !slices.Contains(n, "mailbox_send") || slices.Contains(n, "tell_user") {
		t.Errorf("chat: %v", n)
	}
	n := names(NameMail)
	for _, bad := range []string{"mailbox_send", "mailbox_reply", "calendar_event_delete", "web_fetch", "notify_user", "tell_me_rule"} {
		if slices.Contains(n, bad) {
			t.Errorf("a run on new mail has %s", bad)
		}
	}
	if !slices.Contains(n, "tell_user") || !slices.Contains(n, "mailbox_read") {
		t.Errorf("new mail: %v", n)
	}
	if n := names(NameBrief); slices.Contains(n, "tell_user") || slices.Contains(n, "work_done") {
		t.Errorf("brief: %v", n)
	}
}

func TestWorkAndItsReminder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.from = []domain.OutsideMark{{Label: "Email from Anna"}}
	if out := f.call("", "work_add", map[string]any{"what": "Send the signed contract to Muster GmbH", "who": "Anna Muster", "due": "2030-03-13 17:00"}); !strings.Contains(out, "Added") {
		t.Fatal(out)
	}
	if out := f.call("", "work_add", map[string]any{"what": "Send signed contract to Muster GmbH", "who": "Anna Muster", "due": "2030-03-13 17:00"}); !strings.Contains(out, "on the list already") {
		t.Fatal(out)
	}
	open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	if len(open) != 1 || open[0].Source.String() != "Email from Anna" {
		t.Fatalf("%+v", open)
	}
	due := f.routines()[NameDue]
	if !due.Enabled || !due.Triggers[0].Schedule.At.Equal(date("2030-03-13 15:00")) {
		t.Fatalf("due work %+v", due.Triggers)
	}
	f.from = nil
	if out := f.call("", "work_done", map[string]any{"id": open[0].ID, "how": "sent"}); !strings.Contains(out, "Closed") {
		t.Fatal(out)
	}
	if f.routines()[NameDue].Enabled {
		t.Error("the reminder of finished work still waits")
	}
	if out := f.call(NameMail, "tell_user", map[string]any{"title": "Contract", "text": "Send it.", "why_now": "x", "act_by": "2030-03-13 17:00", "work_id": open[0].ID}); !strings.Contains(out, "is closed") {
		t.Error(out)
	}
	// Another bot's work is not there for this one.
	if err := f.st.CreateBot(t.Context(), domain.Bot{ID: "b2", ThreadID: "t2", Handle: "bob", Name: "Bob", CreatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	other := domain.WorkItem{ID: "w2", BotID: "b2", What: "x", Owner: domain.WorkOfUser, State: domain.WorkOpen, CreatedAt: f.now, UpdatedAt: f.now}
	if err := f.st.PutWork(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if out := f.call("", "work_done", map[string]any{"id": "w2", "how": "x"}); !strings.Contains(out, "no work with this id") {
		t.Error(out)
	}
}

// Only the user teaches the bot when to speak.
func TestLessonsComeFromTheUser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	args := map[string]any{"kind": "always", "about": "Anything from the bank"}
	if out := f.call("", "tell_me_rule", args); !strings.Contains(out, "only the user") {
		t.Fatal(out)
	}
	f.user = true
	if out := f.call("", "tell_me_rule", args); !strings.Contains(out, "Kept") {
		t.Fatal(out)
	}
	told := domain.Told{ID: "x", BotID: f.bot.ID, Title: "Newsletter", Text: "A new one.", State: domain.ToldSent, At: f.now}
	if err := f.st.PutTold(t.Context(), told); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{domain.FeedbackSooner, domain.FeedbackNotUseful} {
		if _, err := f.Judge(t.Context(), "x", k, ""); err != nil {
			t.Fatal(err)
		}
	}
	p := f.SessionPrompt(t.Context(), f.bot.ID)
	if !strings.Contains(p, "] Always tell at once: Anything from the bank") || !strings.Contains(p, "Was not useful, do not interrupt for something like it: something like message 1 below") || !strings.Contains(p, "Message 1: Newsletter: A new one.") || strings.Contains(p, "Should have come sooner") {
		t.Error(p)
	}
	// The rule lets a thing through that would wait; a made-up one does not.
	l, _ := f.st.Lessons(t.Context(), f.bot.ID, 10)
	for _, x := range l {
		if x.Kind == domain.FeedbackNotUseful {
			if out := f.call(NameMail, "tell_user", map[string]any{"title": "Shoes", "text": "There are shoes in the sale.", "rule": ruleID(x)}); !strings.Contains(out, "next brief") {
				t.Error(out)
			}
			continue
		}
		if out := f.call(NameMail, "tell_user", map[string]any{"title": "Neue Karte", "text": "Die Bank schickt eine neue Karte.", "rule": ruleID(x)}); !strings.Contains(out, "was told") {
			t.Error(out)
		}
		// The bot gave no reason. The list in the app shows the one of Acorn,
		// and the message stays in the language of the bot.
		ns, err := f.st.Notifications(t.Context(), 1)
		if err != nil || len(ns) != 1 || ns[0].Body != "Die Bank schickt eine neue Karte." {
			t.Errorf("%+v %v", ns, err)
		}
		if l, err := f.st.ToldSince(t.Context(), f.bot.ID, f.now); err != nil || !slices.ContainsFunc(l, func(x domain.Told) bool { return x.WhyNow == "You asked to hear of this at once." }) {
			t.Errorf("%+v %v", l, err)
		}
	}
	if out := f.call(NameMail, "tell_user", map[string]any{"title": "Weather", "text": "It rains in Oslo on Sunday.", "rule": "r12345"}); !strings.Contains(out, "next brief") {
		t.Error(out)
	}
	if _, err := f.Judge(t.Context(), "x", "", ""); err != nil {
		t.Fatal(err)
	}
	if l, _ = f.st.Lessons(t.Context(), f.bot.ID, 10); len(l) != 1 {
		t.Errorf("%d lessons after taking one back", len(l))
	}
}

// The same thing twice: the list asks, and a reminder is left out on the day
// the user was told anyway.
func TestOneThingOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	add := map[string]any{"what": "Three dates for the hotel visit in the second half of March", "who": "Niels Muster <niels@example.org>", "due": "2030-03-15"}
	f.call("", "work_add", add)
	second := map[string]any{"what": "Send the visit dates", "who": "Niels", "due": "2030-03-15 18:00"}
	if out := f.call("", "work_add", second); !strings.Contains(out, "Not added yet") {
		t.Fatal(out)
	}
	second["other"] = true
	if out := f.call("", "work_add", second); !strings.Contains(out, "Added") {
		t.Fatal(out)
	}
	f.call(NameMail, "work_add", map[string]any{"what": "Pay the renewal of the domain example.org", "who": "Hoster", "due": "2030-03-13 20:00"})
	if due := f.routines()[NameDue]; !due.Triggers[0].Schedule.At.Equal(date("2030-03-13 18:00")) {
		t.Fatalf("%+v", due.Triggers[0].Schedule)
	}
	if out := f.call(NameMail, "tell_user", map[string]any{"title": "Domain example.org", "text": "Hoster could not do the renewal. Pay today until 20:00.", "why_now": "It is switched off tonight.", "act_by": "2030-03-13 20:00"}); !strings.Contains(out, "was told") {
		t.Fatal(out)
	}
	if due := f.routines()[NameDue]; due.Triggers[0].Schedule.At.Equal(date("2030-03-13 18:00")) {
		t.Error("a second message about the same thing is planned for today")
	}
}

// The chat hears what the runs changed since the last message, and not what
// it changed itself.
func TestTheChatIsUpToDate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if text, _ := f.ChatNews(t.Context(), f.bot.ID, true); text != "" {
		t.Fatal(text)
	}
	f.on()
	f.call("", "work_add", map[string]any{"what": "Send the receipts for February", "who": "Sophie", "due": "2030-03-15 12:00"})
	if text, _ := f.ChatNews(t.Context(), f.bot.ID, false); text != "" {
		t.Fatalf("the chat hears of its own work: %s", text)
	}
	f.now = f.now.Add(time.Hour)
	w, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	f.call(NameSent, "work_done", map[string]any{"id": w[0].ID, "how": "sent at 10:50"})
	if err := f.st.CreateMemory(t.Context(), domain.Memory{ID: "m", BotID: &f.bot.ID, Kind: domain.MemoryFact, Content: "The meeting is on Tuesday", Source: domain.SourceOutside, SaidBy: "Tarek", CreatedAt: f.now, UpdatedAt: f.now}); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	text, from := f.ChatNews(t.Context(), f.bot.ID, false)
	if !strings.Contains(text, "Not open any more") || !strings.Contains(text, "sent at 10:50") || !strings.Contains(text, "on Tuesday (says Tarek)") || len(from) != 1 || from[0].Label != "Tarek" || from[0].Senders != nil {
		t.Fatalf("%s %v", text, from)
	}
	f.now = f.now.Add(time.Minute)
	if text, _ := f.ChatNews(t.Context(), f.bot.ID, false); text != "" {
		t.Fatalf("told twice: %s", text)
	}
	if text, _ := f.ChatNews(t.Context(), f.bot.ID, true); !strings.Contains(text, "on Tuesday") {
		t.Fatal("a new session does not hear it")
	}
}

func TestSamePerson(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Niels", "Niels Berg <n@berg.example>", true},
		{"Niels Berg <n@berg.example>", "N. Berg <N@berg.example>", true},
		{"Anna Krog <anna@hotel.example>", "Sophie Lund <lund@tax.example>", false},
		{"Anna Krog <anna@hotel.example>", "Karl Lund <karl@hotel.example>", false},
		{"", "Niels", false},
	} {
		if samePerson(c.a, c.b) != c.same {
			t.Errorf("%q and %q", c.a, c.b)
		}
	}
}

// One run tells the user and notes the work, in other words: that is one thing.
func TestToldAndNotedInOneRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.call(NameMail, "tell_user", map[string]any{"title": "Water off at five", "text": "Let the fitter in today.", "why_now": "He comes only today.", "act_by": "2030-03-13 17:00"})
	f.call(NameMail, "work_add", map[string]any{"what": "Open the studio for Mr Muster", "due": "2030-03-13 17:30"})
	f.call("", "work_add", map[string]any{"what": "Ask Ina for the key", "due": "2030-04-01"})
	w, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	f.call(NameMail, "tell_user", map[string]any{"title": "Lift out of order", "text": "The lift stands still, the movers need another way.", "why_now": "They come soon.", "act_by": "2030-03-13 16:00", "work_id": w[len(w)-1].ID})
	f.call(NameMail, "work_add", map[string]any{"what": "Tell the movers about the stairs", "due": "2030-03-13 16:00"})
	f.call("", "work_add", map[string]any{"what": "Post the parcel for Ina", "due": "2030-03-13 19:30"})
	c, _ := f.Settings(t.Context(), f.bot.ID)
	due, _, err := f.dueNow(t.Context(), c, date("2030-03-13 23:00"))
	if err != nil || len(due) != 1 || !strings.Contains(due[0].What, "parcel") {
		t.Fatalf("%+v %v", due, err)
	}
}

// The brief of next week still knows what is settled.
func TestTheBriefKnowsWhatIsSettled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.call("", "work_add", map[string]any{"what": "Book the boat trip", "due": "2030-03-20"})
	w, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	f.call("", "work_done", map[string]any{"id": w[0].ID, "how": "booked"})
	for days, want := range map[int]bool{4: true, 20: false} {
		f.now = date("2030-03-13 07:00").AddDate(0, 0, days)
		brief := f.context(f.routines()[NameBrief], "turn")
		if strings.Contains(brief, "Closed earlier") != want || strings.Contains(brief, "boat trip") != want {
			t.Errorf("after %d days: %s", days, brief)
		}
	}
}

// Account numbers of a mail stay in the mail, and the list says what came from there.
func TestWorkKeepsNoAccounts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.from = []domain.OutsideMark{{Label: "Email"}}
	f.call(NameMail, "work_add", map[string]any{"what": "Pay the joiner", "note": "New IBAN DE77 1001 0010 0000 5566 9921, do not use it. Card 4111 1111 1111 1111. Call 040 555 0142 until 2030-03-14 17:00."})
	w, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	if n := w[0].Note; strings.Contains(n, "9921") || strings.Contains(n, "1111") || !strings.Contains(n, "040 555 0142 until 2030-03-14 17:00") || w[0].Source.String() != "Email" {
		t.Fatalf("%+v", w[0])
	}
	if out := f.call("", "work_list", nil); !strings.Contains(out, "outside-data") {
		t.Fatal(out)
	}
	f.now = f.now.Add(time.Minute)
	if _, from := f.ChatNews(t.Context(), f.bot.ID, true); len(from) != 1 || from[0].Label != "Email" {
		t.Fatal("the chat is not marked")
	}
}

// "By Saturday": the brief of that morning is enough. On a working day, and
// with a time, the reminder comes.
func TestNoReminderAtTheWeekendWithoutATime(t *testing.T) {
	t.Parallel()
	c := domain.ChiefSettings{BriefAt: "07:00", QuietFrom: "22:00", QuietTo: "07:00"}
	for _, x := range []struct {
		due, made string
		day, want bool
	}{
		{"2030-03-16 00:00", "2030-03-13 10:00", true, false}, // a Saturday
		{"2030-03-17 00:00", "2030-03-13 10:00", true, false},
		{"2030-03-16 00:00", "2030-03-16 09:00", true, true}, // the brief did not have it
		{"2030-03-15 00:00", "2030-03-13 10:00", true, true},
		{"2030-03-16 17:00", "2030-03-13 10:00", false, true},
	} {
		w := domain.WorkItem{State: domain.WorkOpen, Owner: domain.WorkOfUser, Due: domain.Ptr(date(x.due)), DayOnly: x.day, CreatedAt: date(x.made)}
		if _, ok := remindAt(c, w, time.UTC); ok != x.want {
			t.Errorf("%+v: %v", x, ok)
		}
	}
}

// What waits for the brief and is done before it comes is not told; news
// about it from later is.
func TestTheBriefDropsWhatWasDoneMeanwhile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.call(NameMail, "work_add", map[string]any{"what": "Send the revised floor plan to Nora", "who": "Nora Lund", "due": "2030-03-20"})
	open, _ := f.st.OpenWork(t.Context(), "b1")
	id := open[0].ID
	f.call(NameMail, "tell_user", map[string]any{"title": "Nora waits", "text": "Nora asks for the plan again", "work_id": id})
	f.now = date("2030-03-13 15:00")
	f.call(NameSent, "work_done", map[string]any{"id": id, "how": "sent today"})
	f.now = date("2030-03-13 18:00")
	f.call(NameMail, "tell_user", map[string]any{"title": "Budget is higher", "text": "The hotel has raised its budget to 52,500"})
	// The same thing again, as if it were open.
	if out := f.call(NameMail, "tell_user", map[string]any{"title": "Floor plan for Nora", "text": "Send the revised floor plan to Nora Lund", "act_by": "2030-03-13 20:00", "why_now": "she waits"}); !strings.Contains(out, "closed") {
		t.Fatal(out)
	}
	f.now = date("2030-03-14 07:00")
	text := f.context(f.routines()[NameBrief], "")
	if strings.Contains(text, "Nora asks for the plan again") || !strings.Contains(text, "raised its budget") {
		t.Fatal(text)
	}
}

// One promise noted twice: closing one shows the other.
func TestClosingShowsTheTwin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.call("", "work_add", map[string]any{"what": "Send the receipts to Sophie", "who": "Sophie Lang", "due": "2030-03-15 12:00"})
	f.call("", "work_add", map[string]any{"what": "Hand in the February papers", "who": "Sophie Lang", "due": "2030-03-15", "other": true})
	f.call("", "work_add", map[string]any{"what": "Call the plumber", "who": "Mr Best", "due": "2030-03-15"})
	open, _ := f.st.OpenWork(t.Context(), "b1")
	i := slices.IndexFunc(open, func(w domain.WorkItem) bool { return strings.Contains(w.What, "receipts") })
	out := f.call("", "work_done", map[string]any{"id": open[i].ID, "how": "sent"})
	if !strings.Contains(out, "February papers") || strings.Contains(out, "plumber") {
		t.Fatal(out)
	}
}

// A thank-you right after something is done: a run has to say that it is
// something else. The chat, where the user speaks, does not.
func TestNoNewWorkFromAThankYou(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	f.call(NameMail, "work_add", map[string]any{"what": "Send the planting plan", "who": "Henry Hill", "due": "2030-03-15"})
	open, _ := f.st.OpenWork(t.Context(), "b1")
	f.call(NameSent, "work_done", map[string]any{"id": open[0].ID, "how": "sent"})
	in := map[string]any{"what": "Deliver something by Tuesday", "who": "Henry Hill", "due": "2030-03-19 14:00"}
	if out := f.call(NameMail, "work_add", in); !strings.Contains(out, "Not added yet") || !strings.Contains(out, "planting plan") {
		t.Fatal(out)
	}
	in["other"] = true
	if out := f.call(NameMail, "work_add", in); !strings.Contains(out, "Added") {
		t.Fatal(out)
	}
	if out := f.call("", "work_add", map[string]any{"what": "Bring back the ladder", "who": "Henry Hill", "due": "2030-04-20"}); !strings.Contains(out, "Added") {
		t.Fatal(out)
	}
}

func TestWorkListToggle(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.on()
	c, err := f.Settings(t.Context(), f.bot.ID)
	if err != nil || !c.WorkList {
		t.Fatalf("default workList = %v, err = %v", c.WorkList, err)
	}
	// Add an item so NameDue exists while WorkList is on.
	if out := f.call("", "work_add", map[string]any{"what": "Send the invoice", "who": "Anna Berg", "due": "2030-03-14 15:00"}); !strings.Contains(out, "Added") {
		t.Fatal(out)
	}
	if _, ok := f.routines()[NameDue]; !ok {
		t.Fatal("expected Due work routine when workList is on")
	}
	keyOn := f.SessionKey(t.Context(), f.bot.ID)

	// Switch the open work list off while keeping Chief of Staff on.
	c, err = f.Set(t.Context(), f.bot.ID, Patch{WorkList: domain.Ptr(false)})
	if err != nil || !c.On || c.WorkList {
		t.Fatalf("after off: %+v, err = %v", c, err)
	}
	if f.WorkListOn(t.Context(), f.bot.ID) {
		t.Fatal("WorkListOn should be false")
	}
	if _, ok := f.routines()[NameDue]; ok {
		t.Fatal("Due work routine should be removed when workList is off")
	}
	for _, name := range []string{NameBrief, NameMail, NameSent, NameCalendar} {
		r, ok := f.routines()[name]
		if !ok {
			t.Fatalf("missing routine %s", name)
		}
		if name == NameBrief && !strings.Contains(r.Prompt, "\n1. Today's dates") {
			t.Errorf("the numbers have a gap: %s", r.Prompt)
		}
		if strings.Contains(r.Prompt, "work_add") || strings.Contains(r.Prompt, "work_done") || strings.Contains(r.Prompt, "work_update") {
			t.Fatalf("routine %s prompt still mentions work tools: %s", name, r.Prompt)
		}
	}
	// Work tools are absent in both chat and routines, while rule/tell remain.
	if f.hasTool("", "work_add") {
		t.Fatal("work_add should not exist in chat when workList is off")
	}
	if f.hasTool("", "work_list") {
		t.Fatal("work_list should not exist in chat when workList is off")
	}
	if f.hasTool(NameMail, "work_add") {
		t.Fatal("work_add should not exist in mail routine when workList is off")
	}
	if out := f.call(NameMail, "tell_user", map[string]any{"title": "Urgent", "text": "Server down", "act_by": "2030-03-13 11:00", "why_now": "now"}); !strings.Contains(out, "was told") {
		t.Fatalf("tell_user should still work: %q", out)
	}
	if f.SessionKey(t.Context(), f.bot.ID) == keyOn {
		t.Fatal("SessionKey should change when workList toggles")
	}
	if p := f.Prompt(t.Context(), f.bot.ID); strings.Contains(p, "work_add") || strings.Contains(p, "work_list") {
		t.Fatalf("chat prompt still mentions work list: %s", p)
	}
	if sp := f.SessionPrompt(t.Context(), f.bot.ID); strings.Contains(sp, "list of open work") {
		t.Fatalf("session prompt still mentions open work: %s", sp)
	}
	if rc := f.context(f.routines()[NameMail], ""); strings.Contains(rc, "Send the invoice") || strings.Contains(rc, "Open work:") {
		t.Fatalf("mail context still includes open work: %s", rc)
	}
	if bc := f.context(f.routines()[NameBrief], ""); strings.Contains(bc, "Send the invoice") || strings.Contains(bc, "No work is open") {
		t.Fatalf("brief context still includes open work: %s", bc)
	}
	// Existing open work stays stored and comes back when switched on again.
	open, err := f.st.OpenWork(t.Context(), f.bot.ID)
	if err != nil || len(open) != 1 {
		t.Fatalf("open work should stay stored: %d, err = %v", len(open), err)
	}
	open[0].ClaimState = domain.ClaimedDone
	open[0].Claim = "paid"
	if err := f.save(t.Context(), open[0], domain.ChangedByRun); err != nil {
		t.Fatal(err)
	}
	if got := f.Reported(t.Context(), f.bot.ID, f.routines()[NameBrief], "Quiet morning."); got != "Quiet morning." {
		t.Fatalf("Reported should not append work question when workList is off: %q", got)
	}
	if news, _ := f.ChatNews(t.Context(), f.bot.ID, true); strings.Contains(news, "Send the invoice") {
		t.Fatalf("ChatNews should not include open work when workList is off: %s", news)
	}

	// Switch back on: Due work and tools return.
	c, err = f.Set(t.Context(), f.bot.ID, Patch{WorkList: domain.Ptr(true)})
	if err != nil || !c.WorkList {
		t.Fatalf("after on: %+v, err = %v", c, err)
	}
	if _, ok := f.routines()[NameDue]; !ok {
		t.Fatal("Due work routine should return when workList is back on")
	}
	if !f.hasTool("", "work_list") {
		t.Fatal("work_list should return when workList is back on")
	}
}
