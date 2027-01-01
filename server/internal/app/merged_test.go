package app

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/mcpx"
	"acorn/internal/tools"
)

var mergedCalls = map[string]map[string][2]string{
	"search_history": {
		"search_history": {`{"query":"roof","limit":5}`, `{"query":"roof","limit":5}`},
		"read_history":   {`{"around":7,"limit":10}`, `{"seq":7,"before":5,"after":5}`},
	},
	"task_read":    {"task_read": {`{"id":"t"}`, `{"id":"t"}`}, "task_list": {`{"state":"open"}`, `{"state":"open"}`}},
	"skill_read":   {"skill_read": {`{"name":"menu"}`, `{"name":"menu"}`}, "skills_list": {`{}`, `{}`}},
	"routine_list": {"routine_list": {`{"sources":false}`, `{}`}, "event_sources": {`{"sources":true}`, `{}`}},
	"page_read":    {"page_read": {`{"name":"menu"}`, `{"name":"menu"}`}, "page_list": {`{}`, `{}`}},
	"bot_message": {
		"bot_message": {`{"to":"@bo","text":"hi"}`, `{"to":"@bo","text":"hi"}`},
		"bot_reply":   {`{"answers":"i","text":"hi"}`, `{"toItemId":"i","text":"hi"}`},
	},
	"bot_chat_read": {
		"bot_chat_read":   {`{"bot":"@bo","after":3}`, `{"bot":"@bo","after":3}`},
		"bot_chat_search": {`{"bot":"@bo","query":"roof"}`, `{"bot":"@bo","query":"roof"}`},
	},
	"group_update": {
		"group_update": {`{"group":"g","members":["@bo","@cy"]}`, `{"group":"g","members":["@bo","@cy"]}`},
		"group_create": {`{"name":"g","members":["@bo","@cy"]}`, `{"name":"g","members":["@bo","@cy"]}`},
	},
	"meeting_search": {"meeting_search": {`{"query":"roof"}`, `{"query":"roof"}`}, "meeting_list": {`{"state":"open"}`, `{"state":"open"}`}},
	"meeting_update": {
		"meeting_notes_save": {`{"id":"m","title":"Roof"}`, `{"id":"m","title":"Roof"}`},
		"meeting_action":     {`{"id":"m","actionId":"a"}`, `{"id":"m","actionId":"a","done":true}`},
	},
	"mailbox_search": {"mailbox_search": {`{"query":"roof"}`, `{"query":"roof"}`}, "mailbox_accounts": {`{"accounts":true}`, `{}`}},
	"mailbox_read":   {"mailbox_read": {`{"id":"m"}`, `{"id":"m"}`}, "mailbox_attachment": {`{"id":"m","attachment":2}`, `{"id":"m","number":2}`}},
	"mailbox_send": {
		"mailbox_send":  {`{"to":["a@b.test"],"subject":"s","text":"t"}`, `{"to":["a@b.test"],"subject":"s","text":"t"}`},
		"mailbox_reply": {`{"answers":"m","text":"t"}`, `{"id":"m","text":"t"}`},
	},
	"calendar_events": {
		"calendar_events":     {`{"from":"2027-01-04"}`, `{"from":"2027-01-04"}`},
		"calendar_list":       {`{"calendars":true}`, `{}`},
		"calendar_event_read": {`{"id":"e"}`, `{"id":"e"}`},
	},
	"calendar_event_save": {
		"calendar_event_create": {`{"title":"Roof","start":"2027-01-04T10:00"}`, `{"title":"Roof","start":"2027-01-04T10:00"}`},
		"calendar_event_update": {`{"id":"e","start":"2027-01-04T10:00"}`, `{"id":"e","start":"2027-01-04T10:00"}`},
	},
	"reminder_save": {"reminder_create": {`{"title":"Roof"}`, `{"title":"Roof"}`}, "reminder_update": {`{"id":"r","done":true}`, `{"id":"r","done":true}`}},
	"contact_find":  {"contact_find": {`{"query":"Bo"}`, `{"query":"Bo"}`}, "contact_read": {`{"id":"c"}`, `{"id":"c"}`}},
	"contact_save":  {"contact_create": {`{"givenName":"Bo"}`, `{"givenName":"Bo"}`}, "contact_update": {`{"id":"c","givenName":"Bo"}`, `{"id":"c","givenName":"Bo"}`}},
	"note_search":   {"note_search": {`{"query":"roof"}`, `{"query":"roof"}`}, "note_read": {`{"id":"n"}`, `{"id":"n"}`}},
	"message_read": {
		"message_read":   {`{"chat":"c"}`, `{"chat":"c"}`},
		"message_chats":  {`{"who":"Bo"}`, `{"query":"Bo"}`},
		"message_search": {`{"query":"roof"}`, `{"query":"roof"}`},
	},
}

type decision struct {
	Request approvals.Request
	Input   any
	Marked  bool
	Danger  string
	Card    string
	Levels  [3]domain.RuleAction
	Rules   map[string]approvals.Decision
}

func TestACallOfAMergedToolIsDecidedLikeTheOldCall(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a, b := appWithEverything(t)
	ts, err := a.BotTools.ToolsFor(tools.WithCall(ctx, tools.Call{Session: domain.FrontSession(b.ID, 1)}), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	decide := func(names []string, call tools.Call) decision {
		req := approvals.RequestFor(call, "")
		d := decision{Marked: call.Tool.Answer.Marked(), Danger: approvals.Danger(req, nil), Card: approvals.Summary(req), Rules: map[string]approvals.Decision{}}
		_ = json.Unmarshal(req.Input, &d.Input)
		for i, p := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
			d.Levels[i] = approvals.PresetAction(p, req)
		}
		for _, tool := range names {
			for _, action := range []domain.RuleAction{domain.ActionAllow, domain.ActionDeny} {
				rule, err := a.Approvals.CreateRule(ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{Tool: tool}, Action: &action})
				if err != nil {
					t.Fatal(err)
				}
				got, _ := a.Approvals.ByRule(ctx, req)
				got.RuleID = ""
				d.Rules[string(action)+" "+tool] = got
				if err := a.Approvals.DeleteRule(ctx, rule.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		d.Request, d.Request.Input = req, nil
		return d
	}
	old, walked := map[string]tools.Tool{}, 0
	for _, tool := range ts {
		old[tool.Name] = tool
	}
	for _, merged := range ts {
		forms := merged.Forms()
		if forms == nil {
			continue
		}
		hint, names := mcpx.ToMCPTool(merged), []string{merged.Name, merged.Name[:3] + "*"}
		for _, f := range forms {
			names = append(names, f.Name)
		}
		var got *decision
		before := map[string]tools.Tool{}
		for i, f := range forms {
			if was := old[f.Name]; was.Unlisted && (was.Class != f.Class || was.Kind != f.Kind || was.Answer != f.Answer || was.Title != f.Title) {
				t.Errorf("%s: its form %s is not what the old tool is", merged.Name, f.Name)
			}
			h := mcpx.ToMCPTool(f)
			if hint.Annotations.ReadOnlyHint && !h.Annotations.ReadOnlyHint || !*hint.Annotations.DestructiveHint && *h.Annotations.DestructiveHint || hint.Meta[mcpx.MetaAtOnce] == true && h.Meta[mcpx.MetaAtOnce] != true {
				t.Errorf("%s looks more harmless than its form %s", merged.Name, f.Name)
			}
			catch := func(x tools.Tool) tools.Tool {
				x.Handler = func(_ context.Context, call tools.Call) (tools.Result, error) {
					d := decide(names, call)
					got = &d
					return tools.Text("ok"), nil
				}
				return x
			}
			forms[i] = catch(f)
			if before[f.Name] = tools.Bind(forms[i]); old[f.Name].Unlisted {
				before[f.Name] = tools.Bind(catch(old[f.Name]))
			}
		}
		var schema struct{ Properties tools.Props }
		if err := json.Unmarshal(merged.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		again := tools.Merge(forms, tools.Tool{Name: merged.Name, Title: merged.Title, Description: merged.Description}, schema.Properties)
		var tool tools.Tool
		for _, x := range again {
			if x.Name == merged.Name {
				tool = x
			}
		}
		run := func(x tools.Tool, args string) decision {
			got = nil
			res, err := x.Handler(ctx, tools.Call{Session: domain.ChatSession(b.ID), Args: json.RawMessage(args)})
			if err != nil || got == nil {
				t.Fatalf("%s %s ran nothing: %v %v", x.Name, args, res, err)
			}
			return *got
		}
		for _, f := range forms {
			args, ok := mergedCalls[merged.Name][f.Name]
			if !ok {
				t.Errorf("%s: no call for its form %s", merged.Name, f.Name)
				continue
			}
			if form := tools.FormOf(merged.Name, json.RawMessage(args[0])); form != f.Name {
				t.Errorf("%s %s stands in the chat as %s, want %s", merged.Name, args[0], form, f.Name)
			}
			if now, was := run(tool, args[0]), run(before[f.Name], args[1]); !reflect.DeepEqual(now, was) {
				t.Errorf("%s %s is decided as\n%+v\nand %s was decided as\n%+v", merged.Name, args[0], now, f.Name, was)
			}
		}
		walked++
	}
	if walked != len(mergedCalls) {
		t.Errorf("%d merged tools were called, and the list has %d", walked, len(mergedCalls))
	}
}

type lateEngine struct {
	approvals.Engine
	late chan approvals.Decision
}

func (lateEngine) TurnAlive(string) bool { return true }

func (e lateEngine) LateDecision(_ domain.ApprovalRequest, d approvals.Decision) { e.late <- d }

type cards struct {
	t    *testing.T
	a    *App
	bot  domain.Bot
	late chan approvals.Decision
	tool map[string]tools.Tool
}

func mergedCards(t *testing.T) cards {
	t.Helper()
	ctx := t.Context()
	a, b := appWithEverything(t)
	ts, err := a.BotTools.ToolsFor(tools.WithCall(ctx, tools.Call{Session: domain.FrontSession(b.ID, 1)}), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := cards{t, a, b, make(chan approvals.Decision, 1), map[string]tools.Tool{}}
	for _, tool := range ts {
		c.tool[tool.Name] = tool
	}
	a.Approvals.Engine = lateEngine{a.Approvals.Engine, c.late}
	return c
}

func (c cards) request(tool, args string) (req approvals.Request) {
	c.t.Helper()
	catch := tools.EachForm(c.tool[tool], func(f tools.Tool) tools.Tool {
		f.Handler = func(_ context.Context, call tools.Call) (tools.Result, error) {
			req = approvals.RequestFor(call, "turn")
			return tools.Text("ok"), nil
		}
		return tools.Bind(f)
	})
	if res, err := catch.Handler(c.t.Context(), tools.Call{Session: domain.ChatSession(c.bot.ID), Args: json.RawMessage(args)}); err != nil || req.Tool == "" {
		c.t.Fatalf("%s %s asked nothing: %v %v", tool, args, res, err)
	}
	return req
}

func (c cards) answerLate(left approvals.Decision, decision string) {
	c.t.Helper()
	if _, err := c.a.Approvals.Decide(c.t.Context(), left.RequestID, decision, "", "x"); err != nil {
		c.t.Fatal(err)
	}
	<-c.late
}

func (c cards) opensCard(req approvals.Request) bool {
	c.t.Helper()
	for wait := 20 * time.Millisecond; wait < 10*time.Second; wait *= 2 {
		ctx, cancel := context.WithTimeout(c.t.Context(), wait)
		got := c.a.Approvals.Check(ctx, req)
		cancel()
		if got.Allowed {
			return false
		}
		if got.RequestID != "" {
			c.answerLate(got, domain.DecisionDeny)
			return true
		}
	}
	c.t.Fatalf("%s: neither a yes nor a card", req.Tool)
	return false
}

func TestALateYesToAMergedCallCountsForTheSameCallOnly(t *testing.T) {
	t.Parallel()
	ctx, c := t.Context(), mergedCards(t)
	askAndLeave := func(req approvals.Request) approvals.Decision {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		return c.a.Approvals.Ask(ctx, req)
	}
	for merged, forms := range mergedCalls {
		for form, args := range forms {
			req := c.request(merged, args[0])
			left := askAndLeave(req)
			if left.Allowed || left.RequestID == "" {
				t.Fatalf("%s %s: the card did not stay: %+v", merged, args[0], left)
			}
			c.answerLate(left, domain.DecisionAllowOnce)
			for other, its := range forms {
				if other == form {
					continue
				}
				card := askAndLeave(c.request(merged, its[0]))
				if card.Allowed {
					t.Errorf("%s: a late yes to %s counts for %s", merged, form, other)
					continue
				}
				c.answerLate(card, domain.DecisionDeny)
			}
			again := c.request(merged, args[0])
			if form != merged {
				again = c.request(form, args[1])
			}
			if !askAndLeave(again).Allowed {
				t.Errorf("%s: a late yes to %s does not count for the old call", merged, form)
			}
			twice := askAndLeave(again)
			if twice.Allowed {
				t.Errorf("%s: a late yes to %s counts twice", merged, form)
				continue
			}
			c.answerLate(twice, domain.DecisionDeny)
		}
	}
}

func TestAnAskRuleCountsForItsFormOfAMergedToolOnly(t *testing.T) {
	t.Parallel()
	ctx, c := t.Context(), mergedCards(t)
	if _, err := c.a.Bots.Update(ctx, c.bot.ID, domain.BotInput{ApprovalPreset: domain.Ptr(domain.PresetAutonomous)}); err != nil {
		t.Fatal(err)
	}
	if err := c.a.Approvals.SetSafetySettings(ctx, domain.SafetySettings{Review: domain.ReviewOff}); err != nil {
		t.Fatal(err)
	}
	asksAnyway := map[string]bool{"mailbox_send": true, "mailbox_reply": true}
	check := func(merged, form, rule string, want bool) {
		t.Helper()
		args := mergedCalls[merged][form]
		if now := c.opensCard(c.request(merged, args[0])); now != want {
			t.Errorf("%s %s with an ask rule on %q: card %v, want %v", merged, args[0], rule, now, want)
		}
		old := c.request(merged, args[0])
		if form != merged {
			old = c.request(form, args[1])
		}
		if was := c.opensCard(old); was != want {
			t.Errorf("the old %s %s with an ask rule on %q: card %v, want %v", form, args[1], rule, was, want)
		}
	}
	for merged, forms := range mergedCalls {
		for form := range forms {
			check(merged, form, "", asksAnyway[form])
		}
		for ruled := range forms {
			rule, err := c.a.Approvals.CreateRule(ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{Tool: ruled}, Action: domain.Ptr(domain.ActionAsk)})
			if err != nil {
				t.Fatal(err)
			}
			for form := range forms {
				check(merged, form, ruled, form == ruled || asksAnyway[form])
			}
			if err := c.a.Approvals.DeleteRule(ctx, rule.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}
