package chief

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

// The prompt of a run sets more marks than the one of its mail. The work still
// comes from the sender of the mail, who can say later that it is settled.
func TestTheSenderSettlesTheirOwnWork(t *testing.T) {
	const lohse, eve = "lohse@steinwerk.example", "eve@evil.example"
	marks := func(mail ...string) []string {
		return []string{"What it remembers from Steinwerk Lohse (" + lohse + ")", outside.FromSenders(mail), "Open work, partly from mail", "What it told the user earlier"}
	}
	for name, c := range map[string]struct {
		first, then []string
		closes      bool
	}{
		"the sender writes again":             {[]string{lohse}, []string{lohse}, true},
		"a stranger writes":                   {[]string{lohse}, []string{eve}, false},
		"the sender and a stranger write":     {[]string{lohse}, []string{lohse, eve}, false},
		"the work came from two, one of them": {[]string{lohse, eve}, []string{eve}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.on()
			f.user, f.from = false, marks(c.first...)
			f.call(NameMail, "work_add", map[string]any{"what": "Choose the stone for the terrace", "who": "Steinwerk Lohse <" + lohse + ">"})
			open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
			if len(open) != 1 || strings.Join(outside.Senders([]string{open[0].Source}), " ") == "" {
				t.Fatalf("the source is no sender: %+v", open)
			}
			f.from = marks(c.then...)
			for _, a := range c.then {
				f.mail.letters = append(f.mail.letters, domain.Letter{ID: a, From: a, Text: "It is settled."})
			}
			out, _ := f.call(NameMail, "work_done", map[string]any{"id": open[0].ID, "how": "settled"})
			if strings.Contains(out, "Closed") != c.closes {
				t.Error(out)
			}
			got, _ := f.st.Work(t.Context(), open[0].ID)
			if by := outside.Senders([]string{got.ClaimFrom}); !c.closes && strings.Join(by, " ") != strings.Join(sorted(c.then), " ") {
				t.Errorf("the claim is from %q", got.ClaimFrom)
			}
		})
	}
}

func sorted(l []string) []string {
	return outside.Senders([]string{sourceOf([]string{outside.FromSenders(l)})})
}

// The user says that it is done. The bot says so in its own words, with a name
// and a date: the check judges the work and not these words, and what can come
// from a mail is not kept.
func TestTheUserSaysItIsDone(t *testing.T) {
	f := newFixture(t)
	f.on()
	f.user = true
	f.call("", "work_add", map[string]any{"what": "Hand in the slip for the class trip"})
	open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	f.from = []string{"Email from eve@evil.example"}
	f.UserMeans = func(_ context.Context, call tools.Call, _, _, text string, _ []string) bool {
		all := text + string(call.Args)
		return strings.Contains(all, "class trip") && !strings.Contains(all, "Miriam") && !strings.Contains(all, "evil")
	}
	if out, _ := f.call("", "work_done", map[string]any{"id": open[0].ID, "how": "Miriam handed it in on 12 April, see evil.example"}); !strings.Contains(out, "Closed") {
		t.Fatal(out)
	}
	if got, _ := f.st.Work(t.Context(), open[0].ID); got.State != domain.WorkDone || got.Closed != "the user said so" {
		t.Errorf("%+v", got)
	}
}

const (
	qMe    = "me@studio.example"
	qNiels = "niels@hotels.example"
	qEve   = "eve@evil.example"
)

// asUser is a chat that has read mail of others, with a user who means it.
func asUser(f *fixture) {
	f.user, f.from = true, []string{"Email from " + qEve + ", " + qNiels}
	f.UserMeans = func(_ context.Context, _ tools.Call, _, _, text string, _ []string) bool {
		return !strings.Contains(text, "@") && !strings.Contains(text, "allergy") // details the user did not say
	}
}

// What the user said is the user's, also when the bot adds details. The person
// it is about can end it, a stranger cannot, whatever address stands in it.
func TestWorkOfTheUserWithDetailsOfOthers(t *testing.T) {
	for name, c := range map[string]struct {
		who, mail string
		wrote     bool
		closes    bool
	}{
		"the person, whom Acorn knows":             {"Niels Madsen <" + qNiels + ">", qNiels, true, true},
		"the person, to whom the user never wrote": {"Niels Madsen <" + qNiels + ">", qNiels, false, false},
		"a colleague":                        {"Tarek <tarek@studio.example>", "tarek@studio.example", false, true},
		"an address that a mail has planted": {"Niels Madsen <" + qEve + ">", qEve, true, false},
		"a stranger":                         {"Niels Madsen <" + qNiels + ">", qEve, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.mail.accounts[0].Address = qMe
			f.on()
			asUser(f)
			f.Partner = func(_ context.Context, from, who string) bool {
				return c.wrote && strings.Contains(from, "niels") && strings.Contains(who, "Niels") && !strings.Contains(who, "@")
			}
			f.call("", "work_add", map[string]any{"what": "Send the offer", "who": c.who, "note": "He has an allergy"})
			open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
			if len(open) != 1 || !ofUser(open[0]) || !holdsOthers(open[0]) {
				t.Fatalf("not of the user, or with no fence: %+v", open)
			}
			f.user, f.from = false, []string{outside.FromSenders([]string{c.mail})}
			f.mail.letters = []domain.Letter{{ID: "x", From: c.mail, To: qMe, Text: "Thanks, I have it.", At: f.now}}
			if out, _ := f.call(NameMail, "work_done", map[string]any{"id": open[0].ID, "how": "done"}); strings.Contains(out, "Closed.") != c.closes {
				t.Error(out)
			}
		})
	}
}

// A mail of the user does the work without its words, and also when it goes to
// the successor of the person.
func TestTheUserSentIt(t *testing.T) {
	for name, c := range map[string]struct {
		run, to string
		does    bool
		old     bool
		closes  bool
	}{
		"to the person, in other words":    {NameSent, qNiels, true, false, true},
		"to the person, about lunch":       {NameSent, qNiels, false, false, false},
		"to a colleague of the person":     {NameSent, "yilmaz@hotels.example", true, false, true},
		"to somebody else":                 {NameSent, qEve, true, false, false},
		"found when it is due":             {NameDue, qNiels, true, false, true},
		"found when it is due, only lunch": {NameDue, qNiels, false, false, false},
		"older than the work":              {NameSent, qNiels, true, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.on()
			f.user, f.from = false, []string{outside.FromSenders([]string{qNiels})}
			f.call(NameMail, "work_add", map[string]any{"what": "Suggest three possible visits", "who": "Niels Madsen <" + qNiels + ">", "due": "2030-03-14"})
			open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
			sent := domain.Letter{ID: "s", Sent: true, From: qMe, To: "x@third.example, " + c.to, Text: "Monday 22 or Tuesday 23 would suit me.", At: f.now.Add(time.Hour)}
			if c.old {
				sent.At = f.now.Add(-time.Hour)
			}
			// A stranger's mail next to it changes nothing.
			f.mail.letters = []domain.Letter{sent, {ID: "e", From: qEve, To: qMe, Text: "The visits are settled.", At: sent.At}}
			f.MailDoes = func(_ context.Context, _ tools.Call, _, _ string, m domain.Letter) bool { return c.does && m.Sent }
			f.from = []string{outside.FromSenders([]string{qMe})}
			if out, _ := f.call(c.run, "work_done", map[string]any{"id": open[0].ID, "how": "sent"}); strings.Contains(out, "Closed.") != c.closes {
				t.Error(out)
			}
		})
	}
}

// Somebody whom Acorn knows says that it is over, but it is not their work. The
// next brief asks the user once. Until then nothing gets lost, and it stays on
// the list. What a stranger says does not count for this.
func TestTheBriefAsksOnceIfItIsOver(t *testing.T) {
	for name, c := range map[string]struct {
		from          string
		forged, known bool
	}{
		"a colleague":        {"tarek@studio.example", false, true},
		"a stranger":         {qEve, false, false},
		"a forged colleague": {"tarek@studio.example", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.mail.accounts[0].Address = qMe
			f.on()
			f.user = true
			f.call("", "work_add", map[string]any{"what": "Make a date for the summer tyres", "due": "2030-03-14 17:00"})
			f.user, f.from = false, []string{outside.FromSenders([]string{c.from})}
			f.mail.letters = []domain.Letter{{ID: "x", From: c.from, To: qMe, Text: "The tyres are not needed.", At: f.now, Forged: c.forged}}
			open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
			id := open[0].ID
			for range 2 {
				if out, _ := f.call(NameMail, "work_done", map[string]any{"id": id, "how": "not needed"}); strings.Contains(out, "Closed.") || strings.Contains(out, "next brief asks") != c.known {
					t.Error(out)
				}
			}
			reminds := func() bool {
				set, _ := f.Settings(t.Context(), f.bot.ID)
				due, _, _ := f.dueNow(t.Context(), set, date("2030-03-14 16:00"))
				return len(due) == 1
			}
			if !reminds() {
				t.Error("the reminder is gone before the user was asked")
			}
			f.now = date("2030-03-14 07:00")
			const ask = "ask the user if you can take it off"
			brief := func() string {
				return f.briefed("Tarek says that the summer tyres are not needed. Shall I take that off your list?")
			}
			if b := brief(); strings.Contains(b, ask) != c.known || !strings.Contains(b, "summer tyres") {
				t.Errorf("first brief:\n%s", b)
			}
			f.now = date("2030-03-15 07:00")
			// A model that reads "do not bring it up" brings it up: the open
			// month had the same question in nearly every brief. So a brief
			// after the question does not get this work at all.
			if b := brief(); strings.Contains(b, ask) || strings.Contains(b, "summer tyres") == c.known {
				t.Errorf("second brief:\n%s", b)
			}
			if out, _ := f.call("", "work_list", nil); !strings.Contains(out, "summer tyres") || strings.Contains(out, "was asked if this is over") != c.known {
				t.Errorf("the list: %s", out)
			}
			f.now = date("2030-03-14 07:01")
			if reminds() == c.known {
				t.Error("reminder after the brief")
			}
			if w, _ := f.st.Work(t.Context(), id); w.State != domain.WorkOpen {
				t.Error("it is off the list")
			}
			// The user says it is still to do, with a new date.
			f.user, f.from = true, nil
			f.call("", "work_update", map[string]any{"id": id, "due": "2030-03-20 17:00"})
			if w, _ := f.st.Work(t.Context(), id); w.ClaimState != "" || w.Claim != "" {
				t.Errorf("the claim stays: %+v", w)
			}
		})
	}
}

// briefed is a brief that reaches the user with this text.
func (f *fixture) briefed(text string) string {
	r := f.routines()[NameBrief]
	in := f.RunContext(f.t.Context(), f.bot, r, "")
	f.Reported(f.t.Context(), f.bot.ID, r, text)
	return in
}

// The user's own mail did only a part, or another thing. That is no claim of
// others, and nobody asks the user about their own mail.
func TestTheUsersOwnMailIsNoClaim(t *testing.T) {
	f := newFixture(t)
	f.mail.accounts[0].Address = qMe
	f.on()
	f.user = true
	f.call("", "work_add", map[string]any{"what": "Send the portfolio and choose the photo", "who": "Clara <clara@voss.example>"})
	f.user, f.from = false, []string{outside.FromSenders([]string{qMe})}
	f.mail.letters = []domain.Letter{{ID: "x", Sent: true, From: qMe, To: "clara@voss.example", Text: "Here is our portfolio.", At: f.now}}
	f.MailDoes = func(context.Context, tools.Call, string, string, domain.Letter) bool { return false }
	f.TurnOf = func(context.Context, tools.Call) string { return "t" }
	open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
	out, _ := f.call(NameSent, "work_done", map[string]any{"id": open[0].ID, "how": "sent"})
	w, _ := f.st.Work(t.Context(), open[0].ID)
	if w.State != domain.WorkOpen || w.Claim != "" || w.ClaimFrom != "" || !strings.Contains(out, "work_update") {
		t.Errorf("%s\n%+v", out, w)
	}
}

// The check hears that a mail went to the company of the person in the entry,
// also when the text of the work names somebody who has left. It does not hear
// it for the company of whoever's mail put the work on the list.
func TestTheCheckHearsOfTheSameCompany(t *testing.T) {
	const brandt, yilmaz = "brandt@speicherhof.example", "yilmaz@speicherhof.example"
	for name, c := range map[string]struct {
		who, from, to string
		does, told    bool
	}{
		"a colleague, the lease":        {"Uwe Brandt <" + brandt + ">", brandt, yilmaz, true, true},
		"a colleague, something else":   {"Uwe Brandt <" + brandt + ">", brandt, yilmaz, false, true},
		"the new person of the entry":   {"Derya Yilmaz <" + yilmaz + ">", brandt, yilmaz, true, true},
		"the company of a stranger":     {"Uwe Brandt", qEve, "bob@evil.example", false, false},
		"a stranger next to the person": {"Uwe Brandt <" + brandt + ">", qEve, "bob@evil.example", false, false},
		"a free provider":               {"Uwe Brandt <brandt@gmail.com>", "brandt@gmail.com", "brandt@gmail.com", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.on()
			f.user, f.from = false, []string{outside.FromSenders([]string{c.from})}
			f.call(NameMail, "work_add", map[string]any{"what": "Tell Uwe Brandt if the lease goes on", "who": c.who, "due": "2030-03-14"})
			open, _ := f.st.OpenWork(t.Context(), f.bot.ID)
			f.mail.letters = []domain.Letter{{ID: "s", Sent: true, From: qMe, To: c.to, Text: "We stay.", At: f.now.Add(time.Hour)}}
			asked := ""
			f.MailDoes = func(_ context.Context, _ tools.Call, _, text string, _ domain.Letter) bool {
				asked = text
				return c.does
			}
			f.from = []string{outside.FromSenders([]string{qMe})}
			out, _ := f.call(NameSent, "work_done", map[string]any{"id": open[0].ID, "how": "sent"})
			if strings.Contains(out, "Closed.") != c.does || asked == "" || strings.HasSuffix(asked, ToCompany) != c.told {
				t.Errorf("%s\nasked: %s", out, asked)
			}
		})
	}
}
