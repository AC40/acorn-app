package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/sandbox"
	"acorn/internal/sites"
	"acorn/internal/store"
)

func onlySites(s ...string) domain.BotPermissions {
	return domain.BotPermissions{Shell: true, Network: true, Internet: domain.InternetSites, Sites: s}
}

// newSiteEnv: the real check, and a bot whose agent calls a tool for each
// line of a message ("<tool input>") and says what came of it.
func newSiteEnv(t *testing.T) *env {
	t.Helper()
	return siteEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, call string) (runtime.TurnResult, error) {
		d := fetch(ctx, r, call)
		r.Say("tool: " + d.OptionID)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "tool: " + d.OptionID}, nil
	})
}

// fetch asks as an agent does before it opens a page.
func fetch(ctx context.Context, r *fakeruntime.Runtime, input string) runtime.PermissionDecision {
	return r.Host().RequestPermission(ctx, runtime.PermissionRequest{ToolCall: runtime.ToolCall{ID: domain.NewID(), Kind: "fetch", Title: "Fetch", Tool: "WebFetch", Input: json.RawMessage(input)},
		Options: []runtime.PermissionOption{{ID: "allow", Kind: "allow_once"}, {ID: "reject", Kind: "reject_once"}}})
}

// siteEnv is newSiteEnv with another agent: work gets the tool input.
func siteEnv(t *testing.T, work func(ctx context.Context, r *fakeruntime.Runtime, call string) (runtime.TurnResult, error)) *env {
	t.Helper()
	return newEnvWith(t, func(ctx context.Context, r *fakeruntime.Runtime, p runtime.PromptRequest) (runtime.TurnResult, error) {
		_, call, ok := strings.Cut(fakeruntime.PromptText(p), "FETCH ")
		if !ok {
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "ok"}, nil
		}
		call, _, _ = strings.Cut(call, "\n")
		return work(ctx, r, call)
	}, nil, func(dir string, d *engine.Deps) {
		off, err := sandbox.New(sandbox.Config{Mode: sandbox.ModeOff, DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		d.Sites = storeGate{sites.New(sites.Config{Sandbox: off, Store: d.Store, DataDir: filepath.Join(dir, "x"),
			Brain:   func(context.Context, domain.Bot) ([]string, bool) { return []string{"api.brain.example"}, true },
			Blocked: func(string, string) {}}), d.Store}
	})
}

// storeGate writes the list into the store.
type storeGate struct {
	*sites.Service
	st *store.Store
}

func (g storeGate) Allow(ctx context.Context, id, host string) error {
	return g.st.UpdateBot(ctx, id, func(b *domain.Bot) (err error) {
		b.Permissions, err = b.Permissions.WithSite(host)
		return err
	})
}

func (e *env) card() domain.ApprovalRequest {
	e.t.Helper()
	var ps []domain.ApprovalRequest
	e.waitFor("a card", func() bool {
		ps, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
		return len(ps) > 0
	})
	if len(ps) != 1 {
		e.t.Fatalf("%d cards", len(ps))
	}
	return ps[0]
}

func (e *env) sites(b domain.Bot) []string {
	e.t.Helper()
	b, err := e.store.Bot(e.ctx, b.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return b.Permissions.Sites
}

func (e *env) permit(b domain.Bot, p domain.BotPermissions) {
	e.t.Helper()
	if err := e.store.UpdateBot(e.ctx, b.ID, func(b *domain.Bot) error { b.Permissions = p; return nil }); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) prompted(what string) bool {
	return e.fake.Last() != nil && slices.ContainsFunc(e.fake.Last().Prompts(), func(p runtime.PromptRequest) bool { return strings.Contains(fakeruntime.PromptText(p), what) })
}

// A command cannot wait for a person: the card comes, the bot hears of the yes.
func TestBlockedSiteOfACommand(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", onlySites("a.example"))
	for range 3 { // a program tries more than once
		e.eng.SiteBlocked(b.ID, "files.b.example", true)
	}
	r := e.card()
	if r.Kind != approvals.KindSite || r.Title != "Allow files.b.example" || len(r.Options) != 2 || r.ThreadID != b.ThreadID || r.Summary != "open the website files.b.example, with its commands too" {
		t.Fatalf("%+v", r)
	}
	if _, err := e.appr.Decide(e.ctx, r.ID, domain.DecisionAllowAlways, "", "dev"); err == nil {
		t.Fatal("the card took an answer that it does not offer")
	}
	if _, err := e.appr.Decide(e.ctx, r.ID, domain.DecisionAllowOnce, "", "dev"); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the bot hears it", func() bool { return e.prompted("has now allowed files.b.example") })
	if got := e.sites(b); !slices.Equal(got, []string{"a.example", "files.b.example"}) {
		t.Errorf("the list is %v", got)
	}
	if rules, _ := e.store.Rules(e.ctx); len(rules) != 0 {
		t.Errorf("rules %+v", rules)
	}
}

func TestRefusedSiteStaysQuiet(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", onlySites("a.example"))
	e.eng.SiteBlocked(b.ID, "b.example", true)
	if _, err := e.appr.Decide(e.ctx, e.card().ID, domain.DecisionDeny, "too risky", "dev"); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the bot has a note", func() bool {
		v, _ := e.store.Setting(e.ctx, "beside_news:"+b.ID)
		return strings.Contains(v, "too risky")
	})
	e.eng.SiteBlocked(b.ID, "b.example", true)
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: `FETCH {"url":"https://b.example/x"}`})
	e.waitFor("an answer", func() bool { return e.said(b, "tool: allow") || e.said(b, "tool: reject") })
	if ps, _ := e.store.ApprovalRequests(e.ctx, "", 10); len(ps) != 1 {
		t.Errorf("%d cards, the user said no to the first", len(ps))
	}
	if !e.said(b, "tool: reject") || len(e.sites(b)) != 1 {
		t.Error("it went on")
	}
}

func (e *env) said(b domain.Bot, text string) bool {
	return slices.ContainsFunc(e.items(b), func(it domain.Item) bool { return strings.Contains(domain.Deref(it.Text), text) })
}

// At most five wait: a bot that is led astray cannot bury the user.
func TestSiteCardsHaveAnEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newSiteEnv(t)
		b := e.bot("ann", onlySites())
		for i := range 20 {
			e.eng.SiteBlocked(b.ID, string(rune('a'+i))+".example", true)
		}
		// Every call has made its card or none. A write that finds the database
		// taken sleeps and tries again, and to synctest.Wait that is an end, too.
		time.Sleep(10 * time.Second)
		synctest.Wait()
		ps, err := e.store.ApprovalRequests(e.ctx, "", 50)
		if err != nil || len(ps) != 5 {
			t.Errorf("%d cards (%v)", len(ps), err)
		}
	})
}

// The agent gave its call up while the card waits. The yes counts all the same,
// once, and the bot hears of it.
func TestLateYesPutsTheSiteOnTheList(t *testing.T) {
	for _, tc := range []struct {
		decision string
		sites    []string
		heard    string
	}{
		{domain.DecisionAllowOnce, []string{"a.example", "b.example"}, "has now allowed b.example"},
		{domain.DecisionDeny, []string{"a.example"}, "did not allow the website b.example"},
	} {
		t.Run(tc.decision, func(t *testing.T) {
			goOn, gaveUp, decided := make(chan struct{}), make(chan struct{}), make(chan struct{})
			e := siteEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, call string) (runtime.TurnResult, error) {
				short, cancel := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() { defer close(done); fetch(short, r, call) }()
				<-goOn // the card is there
				cancel()
				<-done
				close(gaveUp)
				<-decided // the turn goes on without the page
				return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
			})
			b := e.bot("ann", onlySites("a.example"))
			e.say(b, `FETCH {"url":"https://b.example/x"}`)
			card := e.card()
			close(goOn)
			<-gaveUp
			if _, err := e.appr.Decide(e.ctx, card.ID, tc.decision, "", "dev"); err != nil {
				t.Fatal(err)
			}
			close(decided)
			e.waitFor("the bot has word of it", func() bool {
				news, _ := e.store.Setting(e.ctx, "beside_news:"+b.ID)
				return strings.Contains(news, tc.heard) || e.prompted(tc.heard)
			})
			if got := e.sites(b); !slices.Equal(got, tc.sites) {
				t.Errorf("the list is %v, want %v", got, tc.sites)
			}
			// The next try gets the same answer, and no second card.
			why := e.eng.AllowSites(e.ctx, b.ID, "", domain.WebAddresses{Hosts: []string{"b.example"}}, "")
			if refused := strings.Contains(why, "did not allow"); refused != (tc.decision == domain.DecisionDeny) {
				t.Errorf("the next try reads %q", why)
			}
		})
	}
}

// Nobody can say yes to a website that does not fit on the list, so nobody is
// asked, and the user hears once why.
func TestFullListOfSites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newSiteEnv(t)
		full := make([]string, domain.MaxSites)
		for i := range full {
			full[i] = fmt.Sprintf("s%d.example", i)
		}
		b := e.bot("ann", onlySites(full...))
		e.eng.SiteBlocked(b.ID, "one.example", true)
		e.eng.SiteBlocked(b.ID, "two.example", true)
		synctest.Wait() // a card is made beside the call
		if why := e.eng.AllowSites(e.ctx, b.ID, "", domain.WebAddresses{Hosts: []string{"three.example"}}, ""); !strings.Contains(why, "the list is full") {
			t.Errorf("the bot reads %q", why)
		}
		if ps, _ := e.store.ApprovalRequests(e.ctx, "", 10); len(ps) != 0 {
			t.Errorf("%d cards", len(ps))
		}
		if items := e.items(b); len(items) != 1 || !strings.Contains(domain.Deref(items[0].Text), "list of websites is full") {
			t.Errorf("%+v", items)
		}
	})
}

// The user said yes, and it could not be stored: neither side may believe that
// the website is open.
func TestYesThatCannotBeStored(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", onlySites("a.example"))
	why := make(chan string, 1)
	go func() {
		why <- e.eng.AllowSites(e.ctx, b.ID, "", domain.WebAddresses{Hosts: []string{"b.example"}}, "")
	}()
	card := e.card()
	e.inStore(`CREATE TRIGGER full BEFORE UPDATE ON bots BEGIN SELECT RAISE(ABORT, 'no room'); END`)
	if _, err := e.appr.Decide(e.ctx, card.ID, domain.DecisionAllowOnce, "", "dev"); err != nil {
		t.Fatal(err)
	}
	if got := <-why; !strings.Contains(got, "could not put it on the list") {
		t.Errorf("the bot reads %q", got)
	}
	e.waitFor("a line for the user", func() bool { return e.said(b, "You allowed b.example for Ann, but Acorn could not") })
}

// What the user turns off during a turn is off for the rest of it.
func TestInternetTurnedOffDuringATurn(t *testing.T) {
	started, goOn := make(chan struct{}), make(chan struct{})
	e := siteEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, call string) (runtime.TurnResult, error) {
		close(started)
		<-goOn
		d := fetch(ctx, r, call)
		r.Say("tool: " + d.OptionID)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	b := e.bot("ann", domain.BotPermissions{Shell: true, Network: true, Internet: domain.InternetAll})
	e.say(b, `FETCH {"url":"https://a.example/x"}`)
	<-started
	e.permit(b, domain.BotPermissions{Shell: true, Internet: domain.InternetOff})
	close(goOn)
	e.waitFor("an answer", func() bool { return e.said(b, "tool: allow") || e.said(b, "tool: reject") })
	if !e.said(b, "tool: reject") {
		t.Error("the page was opened")
	}
}

// A yes to one website is no yes to the internet that the user turned off while
// the card was open.
func TestYesAfterTheInternetWasTurnedOff(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", onlySites("a.example"))
	why := make(chan string, 1)
	go func() {
		why <- e.eng.AllowSites(e.ctx, b.ID, "", domain.WebAddresses{Hosts: []string{"b.example"}}, "")
	}()
	card := e.card()
	e.permit(b, domain.BotPermissions{Shell: true, Internet: domain.InternetOff})
	if _, err := e.appr.Decide(e.ctx, card.ID, domain.DecisionAllowOnce, "", "dev"); err != nil {
		t.Fatal(err)
	}
	if got := <-why; !strings.Contains(got, "turned the internet off") {
		t.Errorf("the bot reads %q", got)
	}
}

// A rule that forbids the page decides first: a yes to the website would open
// it for good, and still not for this call.
func TestForbiddenPageMakesNoSiteCard(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", onlySites("a.example"))
	if _, err := e.appr.CreateRule(e.ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{Kind: approvals.KindFetch}, Action: domain.Ptr(domain.ActionDeny)}); err != nil {
		t.Fatal(err)
	}
	e.say(b, `FETCH {"url":"https://b.example/x"}`)
	e.waitFor("a no", func() bool { return e.said(b, "tool: reject") })
	if ps, _ := e.store.ApprovalRequests(e.ctx, "", 10); len(ps) != 0 {
		t.Errorf("a card %+v", ps)
	}
}

// Stop ends the wait for an answer, and the bot is not told of a card that the
// user never answered.
func TestStopEndsTheWaitForASite(t *testing.T) {
	s := newSrv(t, fakeruntime.Echo, nil)
	b := s.bot("ann", onlySites("a.example"))
	s.eng.SiteBlocked(b.ID, "b.example", true)
	card := s.card()
	s.eng.Stop()
	r, err := s.store.ApprovalRequest(s.ctx, card.ID)
	if err != nil || r.State != domain.ApprovalCancelled {
		t.Errorf("after the stop: %s (%v)", r.State, err)
	}
	if news, _ := s.store.Setting(s.ctx, "beside_news:"+b.ID); news != "" {
		t.Errorf("the bot was told %s", news)
	}
	s.eng.SiteBlocked(b.ID, "c.example", true)
	if ps, _ := s.store.ApprovalRequests(s.ctx, "", 10); len(ps) != 1 {
		t.Errorf("%d cards after the stop", len(ps))
	}
}

func TestInternetOffAsksNobody(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", domain.BotPermissions{Shell: true, Internet: domain.InternetOff})
	e.eng.SiteBlocked(b.ID, "a.example", true)
	if n := len(e.items(b)); n != 0 {
		t.Errorf("%d items", n)
	}
	// An agent Acorn does not know may need it: one line, not one for each try.
	e.eng.SiteBlocked(b.ID, "api.agent.example", false)
	e.eng.SiteBlocked(b.ID, "api.agent.example", false)
	items := e.items(b)
	if len(items) != 1 || !strings.Contains(domain.Deref(items[0].Text), "Ann could not reach api.agent.example") {
		t.Errorf("%+v", items)
	}
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: `FETCH {"url":"https://a.example"}`})
	e.waitFor("a no", func() bool { return e.said(b, "tool: reject") })
	if ps, _ := e.store.ApprovalRequests(e.ctx, "", 10); len(ps) != 0 {
		t.Errorf("%d cards", len(ps))
	}
}

// The agent's own web tool waits for the answer.
func TestFetchAsksForTheSite(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", onlySites("a.example"))
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: `FETCH {"url":"https://www.b.example/x"}`})
	r := e.card()
	if r.Kind != approvals.KindSite || domain.Deref(r.Preview) != "www.b.example" || r.TurnID == "" {
		t.Fatalf("%+v", r)
	}
	if _, err := e.appr.Decide(e.ctx, r.ID, domain.DecisionAllowOnce, "", "dev"); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the tool went on", func() bool { return e.said(b, "tool: allow") })
	if got := e.sites(b); !slices.Equal(got, []string{"a.example", "www.b.example"}) {
		t.Error(got)
	}
}

func TestFetchAndSearch(t *testing.T) {
	for call, want := range map[string]string{
		`{"url":"https://docs.a.example/x"}`:                       "allow",
		`{"url":"https://api.brain.example/x"}`:                    "allow",
		`{"query":"cats"}`:                                         "reject",
		`{"query":"https://a.example/x"}`:                          "reject",
		`{"query":"cats","allowed_domains":["a.example"]}`:         "allow",
		`{"query":"cats","allowed_domains":["a.example","b.com"]}`: "reject",
		`{"url":"http://127.0.0.1:7777/"}`:                         "reject",
	} {
		t.Run(call, func(t *testing.T) {
			t.Parallel()
			e := newSiteEnv(t)
			b := e.bot("ann", onlySites("a.example"))
			e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "FETCH " + call})
			e.waitFor("an answer", func() bool { return e.said(b, "tool: allow") || e.said(b, "tool: reject") })
			if !e.said(b, "tool: "+want) {
				t.Errorf("not %s", want)
			}
			if ps, _ := e.store.ApprovalRequests(e.ctx, "", 10); len(ps) != 0 && ps[0].Kind == approvals.KindSite {
				t.Errorf("a card %+v", ps)
			}
		})
	}
}

// A longer list does not cost the bot its session, another choice does.
func TestSiteListKeepsTheSession(t *testing.T) {
	e := newSiteEnv(t)
	b := e.bot("ann", onlySites("a.example"))
	say := func(text string) {
		e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: text})
		e.waitFor(text, func() bool { return e.prompted(text) && e.idle(b) })
	}
	say("one")
	first := e.fake.Last()
	e.permit(b, onlySites("a.example", "b.example"))
	say("two")
	if e.fake.Last() != first {
		t.Error("a new session for a new website")
	}
	e.permit(b, domain.BotPermissions{Shell: true, Internet: domain.InternetOff})
	say("three")
	if e.fake.Last() == first {
		t.Error("the old session went on with the internet off")
	}
}
