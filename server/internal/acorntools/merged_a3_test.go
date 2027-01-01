package acorntools_test

import (
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestOneToolWritesToBotsAndAnswersThem(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	talks := domain.BotPermissions{MessageBots: true}
	ada, bob, eve := mkBot(t, a, ctx, "Ada", talks), mkBot(t, a, ctx, "Bob", talks), mkBot(t, a, ctx, "Eve", talks)
	from := func(b domain.Bot, x args) (string, bool) {
		ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
		r := call(t, ctx, find(ts, "bot_message"), b.ID, x)
		return text(r), r.IsError
	}
	messages := func(b domain.Bot, direction string) (out []domain.Item) {
		items, _ := a.Store.ItemsByKind(ctx, b.ThreadID, []domain.ItemKind{domain.KindBotMessage}, 0, 50)
		for _, it := range items {
			var d domain.BotMessageData
			if json.Unmarshal(it.Data, &d) == nil && d.Direction == direction {
				out = append(out, it)
			}
		}
		return out
	}
	if out, bad := from(ada, args{"to": "@bob", "text": "What is the answer?", "answers": ""}); bad || !strings.HasPrefix(out, "Sent") {
		t.Fatalf("a new message: %s", out)
	}
	until(t, "message at Bob", func() bool { return len(messages(bob, "in")) == 1 })
	id := messages(bob, "in")[0].ID
	if out, bad := from(bob, args{"to": "@eve", "answers": id, "text": "42"}); !bad || !strings.Contains(out, "not from @eve") {
		t.Errorf("an answer to the wrong bot: %s", out)
	}
	if out, bad := from(bob, args{"answers": id, "text": "42", "expectReply": true}); !bad || !strings.Contains(out, "expectReply does not go with") {
		t.Errorf("an answer that wants an answer: %s", out)
	}
	if n := len(messages(bob, "out")) + len(messages(eve, "in")); n != 0 {
		t.Fatalf("%d messages went out", n)
	}
	for i, x := range []args{{"answers": id, "text": "42"}, {"to": "@ada", "answers": id, "text": "43"}} {
		if out, bad := from(bob, x); bad || out != "Reply sent." {
			t.Errorf("%v: %s", x, out)
		}
		var d domain.BotMessageData
		if sent := messages(bob, "out"); len(sent) != i+1 || json.Unmarshal(sent[len(sent)-1].Data, &d) != nil || domain.Deref(d.ReplyToItemID) != id || d.ToBotID != ada.ID {
			t.Errorf("%v sent %d messages, the last %+v", x, len(sent), d)
		}
	}
}

func TestOneToolReadsAndSearchesOtherChats(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	boss, ada := mkBot(t, a, ctx, "Boss", managerRights), mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	say(t, a, ctx, ada, "The lease ends in March")
	say(t, a, ctx, ada, "Buy milk")
	ts, _ := a.BotTools.ToolsFor(ctx, boss.ID)
	for _, x := range []args{{"query": "lease"}, {"query": "lease", "bot": "@ada", "show": "all", "after": 0}, {"query": "lease", "limit": 1}} {
		old := args{"query": "lease"}
		if x["bot"] != nil || x["limit"] != nil {
			old["bot"], old["limit"] = x["bot"], x["limit"]
		}
		if out := sameAnswer(t, ctx, ts, boss.ID, "bot_chat_read", x, "bot_chat_search", old); !strings.Contains(out, "[[lease]]") || strings.Contains(out, "milk") {
			t.Errorf("%v: %s", x, out)
		}
	}
	read := find(ts, "bot_chat_read")
	if out := text(call(t, ctx, read, boss.ID, args{"query": "lease", "bot": "@ada", "around": 4})); !strings.Contains(out, "milk") || strings.Contains(out, "[[") {
		t.Errorf("around a hit: %s", out)
	}
	if out := text(call(t, ctx, read, boss.ID, args{"query": ""})); !strings.HasPrefix(out, "Chats of the other bots") {
		t.Errorf("the overview: %s", out)
	}
}

func TestOneToolMakesAndChangesGroups(t *testing.T) {
	t.Parallel()
	for _, level := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
		t.Run(string(level), func(t *testing.T) {
			t.Parallel()
			a, ctx := setup(t)
			mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
			mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
			boss := mkBotWith(t, a, ctx, "Boss", managerRights, level)
			asked := map[bool]int{true: 1}[level != domain.PresetAutonomous]
			members := []string{"@ada", "@bob"}
			create := func(name, decision, tool string, cards int, done bool) {
				t.Helper()
				got, res := cardsFor(t, a, ctx, boss, "group_update", args{"name": name, "members": members}, decision)
				if len(got) != cards || res.IsError == done {
					t.Errorf("creating %s: %d cards, %s", name, len(got), text(res))
				}
				if cards == 1 && (got[0].Tool != tool || !strings.Contains(got[0].Summary, "group")) {
					t.Errorf("the card for %s says %+v", name, got[0])
				}
			}
			create("One", domain.DecisionAllowOnce, "group_create", asked, true)
			cards, res := cardsFor(t, a, ctx, boss, "group_update", args{"group": "One", "name": "Uno"}, domain.DecisionAllowAlways)
			if len(cards) != asked || res.IsError || asked == 1 && cards[0].Tool != "group_update" {
				t.Errorf("a change: %+v, %s", cards, text(res))
			}
			if cards, _ = cardsFor(t, a, ctx, boss, "group_update", args{"group": "Uno", "name": "One"}, domain.DecisionDeny); len(cards) != 0 {
				t.Errorf("“Always allow” for changes does not count: %+v", cards)
			}
			create("Two", domain.DecisionAllowAlways, "group_create", asked, true)
			create("Three", domain.DecisionDeny, "group_create", 0, true)
			saved, err := a.Store.Rules(ctx)
			if err != nil || len(saved) != 2*asked {
				t.Fatalf("%d rules, %v", len(saved), err)
			}
			for _, r := range saved {
				if err := a.Store.DeleteRule(ctx, r.ID); err != nil {
					t.Fatal(err)
				}
			}
			for glob, makes := range map[string]bool{"group_create": false, "group_c*": false, "group_update": true} {
				rule := domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Server: "acorn", Tool: glob}, Action: domain.ActionDeny, Description: "x", CreatedAt: domain.Now()}
				if err := a.Store.CreateRule(ctx, rule); err != nil {
					t.Fatal(err)
				}
				cards, res := cardsFor(t, a, ctx, boss, "group_update", args{"name": "By " + glob, "members": members}, domain.DecisionAllowOnce)
				if res.IsError == makes || !makes && len(cards) != 0 {
					t.Errorf("no to %s: creating answers %s", glob, text(res))
				}
				cards, res = cardsFor(t, a, ctx, boss, "group_update", args{"group": "One", "maxAnswers": 3}, domain.DecisionAllowOnce)
				if res.IsError != makes || makes && len(cards) != 0 {
					t.Errorf("no to %s: changing answers %s", glob, text(res))
				}
				if err := a.Store.DeleteRule(ctx, rule.ID); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
