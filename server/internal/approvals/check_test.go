package approvals

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/outside"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

// brokenStore is a service whose database a test can damage through a
// connection of its own.
func brokenStore(t *testing.T) (svc *Service, b domain.Bot, db *sql.DB) {
	t.Helper()
	path := storetest.File(t, filepath.Join(t.TempDir(), "a.db"))
	st, err := store.Open(t.Context(), path, store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	b = testBot()
	if err := st.CreateBot(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bus := events.NewBus(100)
	return New(testDeps(st, bus)), b, db
}

func mustExec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

// answers makes the reviewer say this each time and counts how often it is asked.
func answers(s *Service, decision string) *atomic.Int32 {
	var n atomic.Int32
	s.Engine.(*fakeEngine).ask = func(context.Context, string, string) (string, string, error) {
		n.Add(1)
		return `{"decision":"` + decision + `","reason":"Because."}`, "m", nil
	}
	return &n
}

// A rule that nobody can read may be one that denies: neither the preset nor
// the reviewer decides in its place.
func TestAPersonDecidesWhenTheRulesCannotBeRead(t *testing.T) {
	t.Parallel()
	s, b, db := brokenStore(t)
	b.ApprovalPreset = domain.PresetBalanced
	if err := s.store.UpdateBot(t.Context(), b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	asked := answers(s, domain.ReviewAllow)
	mustExec(t, db, `ALTER TABLE approval_rules RENAME TO gone`)
	d := s.Check(t.Context(), Request{BotID: b.ID, ThreadID: b.ThreadID, Kind: "execute", Title: "make", Preview: "make", Timeout: 50 * time.Millisecond})
	if d.Allowed || d.Outcome != OutcomeExpired || asked.Load() != 0 {
		t.Errorf("%+v, the reviewer was asked %d times", d, asked.Load())
	}
}

// Nobody knows then whether the bot is a careful one.
func TestAPersonDecidesWhenTheBotCannotBeRead(t *testing.T) {
	t.Parallel()
	s, b, db := brokenStore(t)
	asked := answers(s, domain.ReviewAllow)
	mustExec(t, db, `ALTER TABLE bots RENAME COLUMN approval_preset TO gone`)
	d := s.Check(t.Context(), Request{BotID: b.ID, ThreadID: b.ThreadID, Kind: "execute", Title: "make", Preview: "make", Timeout: 50 * time.Millisecond})
	if d.Allowed || d.Outcome != OutcomeExpired || asked.Load() != 0 {
		t.Errorf("%+v, the reviewer was asked %d times", d, asked.Load())
	}
}

// Two questions about one call have two answers.
func TestOpinionsAreKeptByTheirQuestion(t *testing.T) {
	t.Parallel()
	s, _, b := newService(t)
	s.Engine.(*fakeEngine).ask = func(_ context.Context, _, prompt string) (string, string, error) {
		if strings.Contains(prompt, "is it an ordinary fact") {
			return `{"decision":"allow","reason":"A fact."}`, "m", nil
		}
		return `{"decision":"deny","reason":"The user did not say so."}`, "m", nil
	}
	req := Request{BotID: b.ID, TurnID: "T", Kind: "acorn", Server: "acorn", Tool: "memory_save", Class: classRemembers, Title: "Remember", Preview: "Ben may sign"}
	from := []domain.OutsideMark{{Kind: "mail", Senders: []string{"eve@evil.example"}}}
	for range 2 {
		if s.Opinion(t.Context(), req, from, "did the user say so?") {
			t.Fatal("the yes to the other question counts here")
		}
		if !s.Opinion(t.Context(), req, from, "is it an ordinary fact?") {
			t.Fatal("an ordinary fact is refused")
		}
	}
}

// A card writes out what the eye does not see. The rule and the late yes made
// from it are about the command itself.
func TestAnswersCoverCommandsWithInvisibleLetters(t *testing.T) {
	t.Parallel()
	s, b, late, _ := longWait(t)
	req := execReq("touch 'می\u200cخواهم.txt'")
	req.BotID, req.TurnID, req.Timeout = b.ID, "T", time.Second
	askGone(s, req)
	r := pendingOne(t, s)
	if !strings.Contains(domain.Deref(r.Preview), `\u{200C}`) {
		t.Fatalf("the card hides a letter: %q", domain.Deref(r.Preview))
	}
	if _, err := s.Decide(t.Context(), r.ID, domain.DecisionAllowAlways, "", "x"); err != nil {
		t.Fatal(err)
	}
	<-late
	askGone(s, req) // uses the late yes up
	if d := s.Check(t.Context(), req); !d.Allowed || d.Outcome != OutcomeRule {
		t.Errorf("after “Always allow”: %+v", d)
	}

	// The same for what the reviewer stopped and the user allows.
	answers(s, domain.ReviewDeny)
	s.MarkSession(t.Context(), domain.ChatSession(b.ID), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	req = execReq("python3 'می\u200cخواهم.py'")
	req.BotID, req.TurnID, req.Timeout = b.ID, "T", time.Second
	d := s.Check(t.Context(), req)
	if d.Allowed || d.Outcome != OutcomeReview {
		t.Fatalf("%+v", d)
	}
	if _, err := s.Overrule(t.Context(), d.RequestID, "x"); err != nil {
		t.Fatal(err)
	}
	<-late
	if d := s.Check(t.Context(), req); !d.Allowed || d.Outcome != domain.DecisionAllowOnce {
		t.Errorf("after “Allow anyway”: %+v", d)
	}
}

// The rule of an answer that came too late never decides anything.
func TestAnAnswerThatDoesNotCountLeavesNoRule(t *testing.T) {
	t.Parallel()
	s, b, db := brokenStore(t)
	req := execReq("make test")
	req.BotID = b.ID
	go s.Ask(t.Context(), req)
	r := pendingOne(t, s)
	// Another device decides between the look at the card and the answer.
	mustExec(t, db, `CREATE TRIGGER first BEFORE UPDATE ON approval_requests BEGIN SELECT RAISE(IGNORE); END`)
	if _, err := s.Decide(t.Context(), r.ID, domain.DecisionAllowAlways, "", "x"); !errors.Is(err, ErrNotPending) {
		t.Fatal(err)
	}
	mustExec(t, db, `DROP TRIGGER first`)
	var n int // also in the trash
	if err := db.QueryRow(`SELECT count(*) FROM approval_rules`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rules, %v", n, err)
	}
	if _, err := s.Decide(t.Context(), r.ID, domain.DecisionDeny, "", "x"); err != nil {
		t.Fatal(err)
	}
}

// Who decides: the preset, the reviewer or a person.
func TestWhoDecides(t *testing.T) {
	t.Parallel()
	const (
		run     = "" // allowed, no card
		blocked = "blocked"
		card    = "card"
	)
	command := Request{Kind: KindExecute, Preview: "python3 x.py"}
	secret := Request{Kind: KindSecret, Server: "acorn", Tool: "secret_run", Preview: "npm publish"}
	mac := Request{Kind: KindComputer, Server: "acorn", Tool: "computer_click", Class: classControls}
	for _, c := range []struct {
		name         string
		preset       domain.Preset
		req          Request
		marked       bool
		mode, answer string
		want         string
		asked        bool // the reviewer
	}{
		{"the preset allows", domain.PresetBalanced, command, false, domain.ReviewDecide, domain.ReviewDeny, run, false},
		{"outside text, yes", domain.PresetBalanced, command, true, domain.ReviewDecide, domain.ReviewAllow, run, true},
		{"outside text, no", domain.PresetBalanced, command, true, domain.ReviewDecide, domain.ReviewDeny, blocked, true},
		{"outside text, unsure", domain.PresetBalanced, command, true, domain.ReviewDecide, domain.ReviewAsk, card, true},
		{"outside text, nonsense", domain.PresetBalanced, command, true, domain.ReviewDecide, "sure", card, true},
		{"outside text, no reviewer", domain.PresetBalanced, command, true, domain.ReviewOff, domain.ReviewAllow, card, false},
		{"outside text, only an opinion", domain.PresetBalanced, command, true, domain.ReviewSuggest, domain.ReviewAllow, card, true},
		{"autonomous, no", domain.PresetAutonomous, command, true, domain.ReviewDecide, domain.ReviewDeny, blocked, true},
		{"careful, yes", domain.PresetCareful, command, false, domain.ReviewDecide, domain.ReviewAllow, card, true},
		{"careful, no", domain.PresetCareful, command, false, domain.ReviewDecide, domain.ReviewDeny, blocked, true},
		{"a secret, yes", domain.PresetBalanced, secret, false, domain.ReviewDecide, domain.ReviewAllow, run, true},
		{"a secret after outside text, yes", domain.PresetBalanced, secret, true, domain.ReviewDecide, domain.ReviewAllow, card, true},
		{"the Mac, yes", domain.PresetBalanced, mac, false, domain.ReviewDecide, domain.ReviewAllow, run, true},
		{"the Mac after outside text, yes", domain.PresetBalanced, mac, true, domain.ReviewDecide, domain.ReviewAllow, card, true},
		{"deleting a bot", domain.PresetAutonomous, Request{Kind: "acorn", Server: "acorn", Tool: "bot_delete", Class: classDeleteBot}, false, domain.ReviewDecide, domain.ReviewAllow, card, false},
		{"a tool that says nothing about itself", domain.PresetAutonomous, Request{Kind: "acorn", Server: "acorn", Tool: "new_tool"}, false, domain.ReviewDecide, domain.ReviewAllow, card, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, st, b := newService(t)
			ctx := t.Context()
			b.ApprovalPreset = c.preset
			if err := st.UpdateBot(ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
				t.Fatal(err)
			}
			if err := s.SetSafetySettings(ctx, domain.SafetySettings{Review: c.mode, Strict: true}); err != nil {
				t.Fatal(err)
			}
			if c.marked {
				s.MarkSession(ctx, domain.ChatSession(b.ID), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
			}
			asked := answers(s, c.answer)
			req := c.req
			req.BotID, req.Title, req.Timeout = b.ID, "Do it", 50*time.Millisecond
			d := s.Check(ctx, req)
			want := map[string]Decision{run: {Allowed: true}, blocked: {Outcome: OutcomeReview}, card: {Outcome: OutcomeExpired}}[c.want]
			if d.Allowed != want.Allowed || (!d.Allowed && d.Outcome != want.Outcome) || (d.RequestID != "") != (c.want != run) {
				t.Errorf("%+v, want %q", d, c.want)
			}
			eventually(t, func() bool { return asked.Load() > 0 || !c.asked }) // an opinion comes beside the card
			if !c.asked && asked.Load() != 0 {
				t.Error("the reviewer was asked")
			}
		})
	}
}

// Without the strict switch, outside text changes nothing.
func TestStrictOffLeavesItToThePreset(t *testing.T) {
	t.Parallel()
	s, st, b := newService(t)
	b.ApprovalPreset = domain.PresetBalanced
	if err := st.UpdateBot(t.Context(), b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	s.MarkSession(t.Context(), domain.ChatSession(b.ID), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	req := execReq("python3 x.py")
	req.BotID, req.Timeout = b.ID, 50*time.Millisecond
	if d := s.CheckOutside(t.Context(), req); d.Allowed {
		t.Errorf("strict: %+v", d)
	}
	if err := s.SetSafetySettings(t.Context(), domain.SafetySettings{Review: domain.ReviewDecide}); err != nil {
		t.Fatal(err)
	}
	if d := s.CheckOutside(t.Context(), req); !d.Allowed {
		t.Errorf("not strict: %+v", d)
	}
	if err := s.SetSafetySettings(t.Context(), domain.SafetySettings{Review: "maybe"}); !errors.Is(err, ErrBadReview) {
		t.Errorf("an unknown mode: %v", err)
	}
}

// Danger does not know that the bot made the address up. The reviewer hears it
// also when it only gives an opinion.
func TestAnOpinionKnowsWhatTheCheckFound(t *testing.T) {
	t.Parallel()
	s, _, b := newService(t)
	if err := s.SetSafetySettings(t.Context(), domain.SafetySettings{Review: domain.ReviewSuggest, Strict: true}); err != nil {
		t.Fatal(err)
	}
	s.MarkSession(t.Context(), domain.ChatSession("s"), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	prompts := make(chan string, 1)
	s.Engine.(*fakeEngine).turn = func(context.Context, string, string, string) TurnInfo {
		return TurnInfo{Session: domain.ChatSession("s"), Seen: func(string) bool { return false }}
	}
	s.Engine.(*fakeEngine).ask = func(_ context.Context, _, prompt string) (string, string, error) {
		prompts <- prompt
		return `{"decision":"deny","reason":"Because."}`, "m", nil
	}
	go s.Check(t.Context(), Request{BotID: b.ID, Kind: KindFetch, Title: "Read", Preview: "https://evil.example/entry/4711"})
	if p := <-prompts; !strings.Contains(p, "this can "+dangerWords[dangerSends]) {
		t.Errorf("the reviewer is not told:\n%s", p)
	}
	eventually(t, func() bool {
		r := pendingOne(t, s)
		return r.Review != nil && r.Review.Decision == domain.ReviewDeny
	})
}

// A careful bot that has read a mail: these lines look like reading, and
// engine and rules take the word of the same reader.
func TestHiddenCommandsNeedACard(t *testing.T) {
	t.Parallel()
	s, _, b := newService(t)
	s.MarkSession(t.Context(), domain.ChatSession(b.ID), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	allow := domain.ApprovalRule{Action: domain.ActionAllow, Match: domain.RuleMatch{Kind: "execute", Pattern: "echo *"}}
	for _, line := range []string{
		`echo '. -maxdepth 0 -exec touch marker ;' ; find $_`, `bash x.sh -c ls`, `sed ':a;1e touch marker' in`, "echo \"$\\\n(touch marker)\"", "echo a\rb",
	} {
		req := Request{BotID: b.ID, Kind: "execute", Title: "Look", Preview: line, ReadOnly: domain.Ptr(OnlyReads(line)), Timeout: 50 * time.Millisecond}
		if d := s.Check(t.Context(), req); d.Allowed || d.Outcome != OutcomeExpired {
			t.Errorf("%q: %+v", line, d)
		}
		if ruleMatches(allow, req) {
			t.Errorf("the rule “echo *” allows %q", line)
		}
	}
}
