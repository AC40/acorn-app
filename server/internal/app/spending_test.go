package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/sandbox"
	"acorn/internal/store"
	"acorn/internal/usage"
)

// A limit on what a bot spends holds inside a turn and for the next one, the
// user hears of it, and the brain that they chose for this case takes over.
func TestASpendingLimitStopsAPaidBrain(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/registry.json":
			_, _ = io.WriteString(w, `{"agents":[{"id":"plan","name":"Plan","version":"1.0.0","distribution":{}}]}`)
			return
		case "/models":
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		// One call that costs far more than the limit and wants a second one.
		asked.Add(1)
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+
			"\n\n"+`data: {"choices":[],"usage":{"prompt_tokens":100000,"completion_tokens":1000000,"total_tokens":1100000}}`+"\n\ndata: [DONE]\n\n")
	}))
	defer model.Close()
	data := t.TempDir()
	plan := filepath.Join(AgentsDir(data), "plan")
	if err := os.MkdirAll(plan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plan, "install.json"), []byte(`{"id":"plan","version":"1.0.0","type":"binary","command":"/bin/true"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := New(t.Context(), Options{DataDir: data, Sealer: store.NewDevSealer(), Full: true, AgentHome: t.TempDir(), RegistryURL: model.URL + "/registry.json", SandboxMode: sandbox.ModeOff,
		Factories: []runtime.Factory{&fakeruntime.Factory{Kind: "acp", AgentID: "plan", Script: fakeruntime.Echo}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Engine.Stop(); a.Close() })
	if _, err := a.ProviderSvc.Put(t.Context(), "paid", domain.ProviderInput{APIKey: domain.Ptr("sk-123456"), BaseURL: &model.URL}); err != nil {
		t.Fatal(err)
	}
	bot, err := a.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "api", Provider: "paid", Model: "claude-opus-5-6"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.UpdateBot(t.Context(), bot.ID, func(b *domain.Bot) error {
		b.Fallback = &domain.Fallback{Mode: domain.FallbackOwn, Brain: &domain.Brain{Kind: "acp", AgentID: "plan"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.Usage.SetSpending(t.Context(), usage.SpendingPatch{LimitUSD: domain.Optional[*float64]{Set: true, Value: domain.Ptr(1.0)}}); err != nil {
		t.Fatal(err)
	}
	if err := a.Engine.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	say := func(text string, kind domain.ItemKind) domain.Item {
		t.Helper()
		if _, err := a.Engine.SendUserMessage(t.Context(), bot.ID, engine.MessageInput{Text: text}); err != nil {
			t.Fatal(err)
		}
		var items []domain.Item
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			items, _, _ = a.Store.ListItems(t.Context(), bot.ThreadID, 0, 0, 100)
			for _, it := range items {
				if it.Kind == kind && it.Status != domain.ItemStreaming { // the words come one by one
					return it
				}
			}
		}
		t.Fatalf("no %s in %+v", kind, items)
		return domain.Item{}
	}
	if it := say("look around", domain.KindError); !strings.Contains(domain.Deref(it.Text), "limit") {
		t.Errorf("the turn ended with %q", domain.Deref(it.Text))
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the paid brain was asked %d times", n)
	}
	told := func() bool {
		ns, err := a.Store.Notifications(t.Context(), 10)
		return err == nil && len(ns) > 0 && strings.Contains(ns[len(ns)-1].Title, "spending limit")
	}
	for end := time.Now().Add(10 * time.Second); !told(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the user does not hear of the limit")
		}
	}

	if err := a.Usage.SetSpending(t.Context(), usage.SpendingPatch{BotID: bot.ID, UseFallback: domain.Ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if it := say("and now", domain.KindAssistantMessage); !strings.Contains(domain.Deref(it.Text), "and now") {
		t.Errorf("the answer is %q", domain.Deref(it.Text))
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the paid brain was asked %d times", n)
	}
}
