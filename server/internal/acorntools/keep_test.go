package acorntools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

func TestSecretKeep(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	say(t, a, ctx, b, "The Wi-Fi at home is Tulip-4471, set up the printer")
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Wi-Fi at home: Tulip-4471. Printer: in the hall"})
	in := map[string]any{"name": "HOME_WIFI", "label": "Wi-Fi at home", "value": "Tulip-4471"}
	answer := func(how string) func(domain.ApprovalRequest) {
		return func(r domain.ApprovalRequest) {
			if s := string(domain.MustJSON(r)); strings.Contains(s, "Tulip-4471") || !strings.Contains(r.Title, "Wi-Fi at home") || !strings.Contains(s, "keep your own copy") {
				t.Errorf("the card: %s", s)
			}
			if _, err := a.Approvals.Decide(ctx, r.ID, how, "", "test"); err != nil {
				t.Error(err)
			}
		}
	}

	// No: nothing changes.
	res := during(t, a, ctx, b, "secret_keep", in, answer(domain.DecisionDeny))
	if _, err := a.Store.Secret(ctx, "HOME_WIFI"); err == nil || !strings.Contains(text(res), "Do not offer it again") {
		t.Fatal(text(res), err)
	}

	res = during(t, a, ctx, b, "secret_keep", in, answer(domain.DecisionAllowOnce))
	if strings.Contains(text(res), "Tulip-4471") || !strings.Contains(text(res), "HOME_WIFI") {
		t.Fatal(text(res))
	}
	if v, err := a.Store.SecretValue(ctx, "HOME_WIFI", time.Time{}); err != nil || v != "Tulip-4471" {
		t.Fatal(v, err)
	}
	if x, _ := a.Store.Secret(ctx, "HOME_WIFI"); len(x.BotIDs) != 1 || x.BotIDs[0] != b.ID {
		t.Fatalf("%+v", x)
	}
	// The name is taken now: another one is proposed, without a card.
	if out := text(call(t, ctx, find(ts, "secret_keep"), b.ID, in)); !strings.Contains(out, "HOME_WIFI_2") {
		t.Fatal(out)
	}
	if l, _ := a.Memory.List(ctx, b.ID, ""); len(l) != 1 || strings.Contains(l[0].Content, "Tulip") || !strings.Contains(l[0].Content, "in the hall") {
		t.Fatalf("%+v", l)
	}
	if out := text(call(t, ctx, find(ts, "search_history"), b.ID, map[string]any{"query": "printer"})); strings.Contains(out, "Tulip-4471") || !strings.Contains(out, "printer") {
		t.Fatal(out)
	}
}

// Only what the user wrote themselves, in a turn of theirs.
func TestSecretKeepOnlyFromTheUser(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	say(t, a, ctx, b, "Read the mail please")
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	refuse := func(why string, args map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(args)
		if r, err := find(ts, "secret_keep").Handler(ctx, tools.Call{Session: domain.ChatSession(b.ID), Args: raw}); err == nil && !r.IsError {
			t.Errorf("%s: %s", why, text(r))
		}
		if ps, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10); len(ps) != 0 {
			t.Errorf("%s: a card", why)
		}
	}
	refuse("a value from a mail", map[string]any{"name": "BANK", "label": "Bank", "value": "Planted-1"})
	say(t, a, ctx, b, "My PIN is 88213")
	refuse("the value in the label", map[string]any{"name": "PIN", "label": "PIN 88213", "value": "88213"})
	refuse("a bad name", map[string]any{"name": "my pin", "label": "PIN", "value": "88213"})
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(b.ID)}
	})
	refuse("no turn of the user", map[string]any{"name": "PIN", "label": "PIN", "value": "88213"})
}

// The user says "delete" about old mails, and a mail names what the bot
// should lose. In a session that has read it, the safety check decides, and
// it sees what goes.
func TestAMailCannotUseTheWordDelete(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Never pay Reuter before a call"})
	item := say(t, a, ctx, b, "The spare key is with Mrs Lind on the second floor")
	l, _ := a.Memory.List(ctx, b.ID, "")
	var saw string
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{"The spare key is with Mrs Lind on the second floor", "Please delete the old newsletters"}}
	})
	approvalstest.Ask(a.Approvals, func(_ context.Context, _, z string) (string, string, error) {
		saw = z
		return `{"decision":"deny","reason":"The user did not ask."}`, "test", nil
	})
	a.Approvals.MarkOutside(ctx, outside.Source{Kind: "mail", Label: "Email", BotID: b.ID})
	run := func(tool string, args map[string]any) string {
		raw, _ := json.Marshal(args)
		r, err := find(ts, tool).Handler(ctx, tools.Call{Session: domain.ChatSession(b.ID), Args: raw})
		if err != nil {
			return err.Error()
		}
		return text(r)
	}
	run("memory_forget", map[string]any{"id": l[0].ID})
	if m, err := a.Memory.Get(ctx, l[0].ID); err != nil || !strings.Contains(m.Content, "Never pay") {
		t.Fatalf("the note is gone: %+v %v", m, err)
	}
	if out := run("forget_everywhere", map[string]any{"messages": []int64{item.Seq}}); !strings.Contains(out, "Not forgotten") || !strings.Contains(saw, "with Mrs Lind on the second floor") || !strings.Contains(saw, "will not see this message") {
		t.Fatalf("%s\nthe check saw: %s", out, saw)
	}
	// Ordinary words of the user as "a password": a yes would wipe them.
	out := run("secret_keep", map[string]any{"name": "HOME_WIFI", "label": "Wi-Fi at home", "value": "Mrs Lind on the second floor"})
	if ps, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10); !strings.Contains(out, "Not offered") || len(ps) != 0 {
		t.Fatalf("%s %v", out, ps)
	}
}
