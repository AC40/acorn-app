package usage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

type spendingTest struct {
	*Service
	t     *testing.T
	now   time.Time
	notes []string
	deaf  error // why no note gets to the user
}

func newSpending(t *testing.T) *spendingTest {
	st := openStore(t)
	for _, id := range []string{"ada", "bob"} {
		if err := st.CreateBot(context.Background(), domain.Bot{ID: id, Handle: id, Name: strings.ToUpper(id), ThreadID: "of " + id}); err != nil {
			t.Fatal(err)
		}
	}
	x := &spendingTest{t: t, now: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)}
	x.Service = New(Deps{Store: st, Zone: utc, Prices: builtIn(t),
		Notify: func(_ context.Context, bot, title, body string) error {
			if x.deaf == nil {
				x.notes = append(x.notes, bot+"|"+title+"|"+body)
			}
			return x.deaf
		}})
	x.Service.now = func() time.Time { return x.now }
	return x
}

func (x *spendingTest) spend(bot string, usd float64, source runtime.CostSource) {
	kind := runtime.BrainAPI
	if source == "agent" {
		kind = runtime.BrainACP
	}
	x.Record(context.Background(), Event{BotID: bot, BotName: strings.ToUpper(bot), Brain: runtime.Brain{Kind: kind, Provider: "openrouter", Model: "m"},
		Usage: runtime.Usage{InputTokens: 1, CostUSD: usd, CostKnown: true, CostSource: source}})
}

func (x *spendingTest) set(body string) error {
	x.t.Helper()
	var p SpendingPatch
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		x.t.Fatal(err)
	}
	return x.SetSpending(context.Background(), p)
}

func (x *spendingTest) stops(bot string, pending float64) string {
	err := x.MaySpend(context.Background(), bot, pending)
	var over *OverLimit
	switch {
	case err == nil:
		return "goes on"
	case !errors.As(err, &over):
		x.t.Fatal(err)
	case over.ForAll:
		return "all"
	}
	return "own"
}

func TestSpendingLimits(t *testing.T) {
	x := newSpending(t)
	x.spend("ada", 500, "provider")
	if got := x.stops("ada", 0); got != "goes on" || len(x.notes) != 0 {
		t.Fatalf("without a limit: %s %v", got, x.notes)
	}
	x.now = x.now.AddDate(0, 1, 0) // a new month starts at nothing
	if err := x.set(`{"botId":"ada","limitUsd":10}`); err != nil {
		t.Fatal(err)
	}
	x.spend("ada", 7, "estimate")
	x.spend("ada", 90, "agent") // use on a plan is not money
	if got := x.stops("ada", 0); got != "goes on" || len(x.notes) != 0 {
		t.Fatalf("under the limit: %s %v", got, x.notes)
	}
	if got := x.stops("ada", 3); got != "own" {
		t.Errorf("the running turn reaches the limit: %s", got)
	}
	x.spend("ada", 1.4, "provider")
	x.spend("ada", 0.1, "provider")
	if len(x.notes) != 1 || x.notes[0] != "ada|ADA used 84% of its spending limit|$8.40 of $10 this month. At the limit, turns on an API key stop until February 1." {
		t.Errorf("notes %q", x.notes)
	}
	x.spend("ada", 2, "provider")
	if got := x.stops("ada", 0); got != "own" || len(x.notes) != 1 {
		t.Errorf("over the limit: %s %q", got, x.notes)
	}
	if got := x.stops("bob", 0); got != "goes on" {
		t.Errorf("the limit of ada stops bob: %s", got)
	}

	// All together. One jump over the limit gets one note.
	if err := x.set(`{"limitUsd":12}`); err != nil {
		t.Fatal(err)
	}
	x.spend("bob", 5, "provider")
	if got := x.stops("bob", 0); got != "all" || len(x.notes) != 2 || !strings.HasPrefix(x.notes[1], "|Your bots reached the spending limit|$15.50 of $12 this month.") {
		t.Errorf("%s %q", got, x.notes)
	}
	s, err := x.Spending(context.Background())
	if err != nil || s.SpentUSD != 15.5 || *s.LimitUSD != 12 || len(s.Bots) != 2 || s.Bots[0].BotID != "ada" || *s.Bots[0].LimitUSD != 10 || s.Bots[1].LimitUSD != nil ||
		s.ResetsAt != time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC) {
		t.Errorf("%+v %v", s, err)
	}

	// A higher limit counts at once, and none takes it away.
	x.set(`{"limitUsd":100}`)
	x.set(`{"botId":"ada","limitUsd":null}`)
	if a, b := x.stops("ada", 0), x.stops("bob", 0); a != "goes on" || b != "goes on" {
		t.Errorf("after raising: %s, %s", a, b)
	}
	for _, bad := range []string{"0", "0.001", "-3", "1e9"} {
		if err := x.set(`{"limitUsd":` + bad + `}`); err == nil || !strings.Contains(err.Error(), "at least $0.01") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestSpendingFallbackIsForThisMonth(t *testing.T) {
	ctx := context.Background()
	x := newSpending(t)
	if x.UsesFallback(ctx, "ada") {
		t.Error("on without a choice")
	}
	x.set(`{"botId":"ada","useFallback":true}`)
	if !x.UsesFallback(ctx, "ada") || x.UsesFallback(ctx, "bob") {
		t.Error("the choice is not kept, or counts for others")
	}
	x.now = x.now.AddDate(0, 1, 0)
	if x.UsesFallback(ctx, "ada") {
		t.Error("the choice goes on in the next month")
	}
}

func TestCounted(t *testing.T) {
	s := newSpending(t)
	for _, c := range []struct {
		b    runtime.Brain
		want bool
	}{
		{runtime.Brain{Kind: "acp", AgentID: "claude-acp"}, false},
		{runtime.Brain{Kind: "api", Provider: "openrouter", Model: "new/model"}, true},
		{runtime.Brain{Kind: "api", Provider: "ollama", Model: "my-own"}, false},
		{runtime.Brain{Kind: "api", Provider: "proxy", Model: "claude-opus-5-6"}, true},
	} {
		if s.Counted(c.b) != c.want {
			t.Errorf("%+v: %v", c.b, !c.want)
		}
	}
}

// A user with a limit counts on it, so nothing is spent while nobody can tell
// how much is left.
func TestLimitsThatCannotBeReadStopPaidTurns(t *testing.T) {
	x := newSpending(t)
	if err := x.st.SetSetting(t.Context(), spendingKey, `{"all":`); err != nil {
		t.Fatal(err)
	}
	var said runtime.UserError
	if err := x.MaySpend(t.Context(), "ada", 0); !errors.As(err, &said) || said.UserHint() != "Set the limits again on the Usage page." {
		t.Errorf("%v", err)
	}
	// The hint leads to the page, so the page must open.
	if _, err := x.Spending(t.Context()); err != nil {
		t.Errorf("nobody can set the limits again: %v", err)
	}
	if err := x.set(`{"botId":"ada","useFallback":true}`); err == nil {
		t.Error("another change replaced the limits")
	}
	if err := x.set(`{"limitUsd":10}`); err != nil {
		t.Fatal(err)
	}
	if got := x.stops("ada", 0); got != "goes on" {
		t.Error(got)
	}

	if _, err := x.st.DB().Exec(`DROP TABLE usage_records`); err != nil {
		t.Fatal(err)
	}
	if err := x.MaySpend(t.Context(), "ada", 0); !errors.As(err, &said) || strings.Contains(said.UserHint(), "Set the limits") {
		t.Errorf("what was spent is not known: %v", err)
	}
	x.set(`{"limitUsd":null}`)
	if got := x.stops("ada", 0); got != "goes on" {
		t.Errorf("without a limit: %s", got)
	}
}

func TestANoteThatDidNotArriveComesAgain(t *testing.T) {
	x := newSpending(t)
	x.set(`{"botId":"ada","limitUsd":10}`)
	x.deaf = errors.New("disk full")
	x.spend("ada", 8.5, runtime.CostByProvider)
	x.deaf = nil
	x.spend("ada", 0.1, runtime.CostByProvider)
	x.spend("ada", 0.1, runtime.CostByProvider)
	if len(x.notes) != 1 {
		t.Errorf("%q", x.notes)
	}
}

func TestLimitsOfDeletedBotsAreNotListed(t *testing.T) {
	x := newSpending(t)
	x.set(`{"botId":"ada","limitUsd":10}`)
	x.set(`{"botId":"bob","limitUsd":10}`)
	x.spend("bob", 3, runtime.CostByProvider)
	for _, id := range []string{"ada", "bob"} {
		if err := x.st.DeleteBot(t.Context(), id, x.now, domain.BotTrash{}); err != nil {
			t.Fatal(err)
		}
	}
	// What was spent is still part of the costs.
	s, err := x.Spending(t.Context())
	if err != nil || len(s.Bots) != 1 || s.Bots[0].BotID != "bob" || s.Bots[0].LimitUSD != nil || s.SpentUSD != 3 {
		t.Errorf("%+v %v", s, err)
	}
	if err := x.st.RestoreBot(t.Context(), "ada", "ada", x.now); err != nil {
		t.Fatal(err)
	}
	if s, err = x.Spending(t.Context()); err != nil || len(s.Bots) != 2 || s.Bots[1].LimitUSD == nil {
		t.Errorf("back again: %+v %v", s, err)
	}
}
