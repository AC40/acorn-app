package app

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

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
	"task_read":  {"task_read": {`{"id":"t"}`, `{"id":"t"}`}, "task_list": {`{"state":"open"}`, `{"state":"open"}`}},
	"skill_read": {"skill_read": {`{"name":"menu"}`, `{"name":"menu"}`}, "skills_list": {`{}`, `{}`}},
	"calendar_events": {
		"calendar_events":     {`{"from":"2027-01-04"}`, `{"from":"2027-01-04"}`},
		"calendar_list":       {`{"calendars":true}`, `{}`},
		"calendar_event_read": {`{"id":"e"}`, `{"id":"e"}`},
	},
	"calendar_event_save": {
		"calendar_event_create": {`{"title":"Roof","start":"2027-01-04T10:00"}`, `{"title":"Roof","start":"2027-01-04T10:00"}`},
		"calendar_event_update": {`{"id":"e","start":"2027-01-04T10:00"}`, `{"id":"e","start":"2027-01-04T10:00"}`},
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
