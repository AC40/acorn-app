package approvals

import (
	"encoding/json"
	"testing"

	"acorn/internal/domain"
)

const (
	yes = domain.ActionAllow
	no  = domain.ActionDeny
	ask = domain.ActionAsk
)

func mergedRequest(tool string, bot string) Request {
	return Request{BotID: bot, Kind: KindApple, Server: "acorn", Tool: tool, Class: classWorks, Title: "Add to the calendar: Dentist", Preview: "Dentist\nMonday", Input: json.RawMessage(`{"title":"Dentist"}`)}
}

func TestRulesKeepTheirMeaningForAMergedTool(t *testing.T) {
	t.Parallel()
	bot, other := "ann", "bob"
	rule := func(botID *string, action domain.RuleAction, m domain.RuleMatch) domain.ApprovalRule {
		return domain.ApprovalRule{ID: domain.NewID(), BotID: botID, Match: m, Action: action}
	}
	named := func(action domain.RuleAction, tool string) []domain.ApprovalRule {
		return []domain.ApprovalRule{rule(nil, action, domain.RuleMatch{Tool: tool})}
	}
	exact := func(action domain.RuleAction, tool, pattern string) []domain.ApprovalRule {
		return []domain.ApprovalRule{rule(nil, action, domain.RuleMatch{Kind: KindApple, Server: "acorn", Tool: tool, Pattern: pattern, Exact: true})}
	}
	for name, c := range map[string]struct {
		rules          []domain.ApprovalRule
		create, update domain.RuleAction
	}{
		"allow the old name for adding":      {named(yes, "calendar_event_create"), yes, ""},
		"allow the old name for changing":    {named(yes, "calendar_event_update"), "", yes},
		"deny the old name for adding":       {named(no, "calendar_event_create"), no, ""},
		"ask for the old name for changing":  {named(ask, "calendar_event_update"), "", ask},
		"allow all of the calendar":          {named(yes, "calendar_*"), yes, yes},
		"deny all of the calendar":           {named(no, "calendar_*"), no, no},
		"ask for all events":                 {named(ask, "calendar_event_*"), ask, ask},
		"allow the new name":                 {named(yes, "calendar_event_save"), yes, yes},
		"allow the new name, large letters":  {named(yes, "Calendar_Event_Save"), yes, yes},
		"allow a glob of the new name":       {named(yes, "calendar_event_s*"), "", ""},
		"allow a glob of the new name's end": {named(yes, "*_save"), "", ""},
		"deny a glob of the new name":        {named(no, "calendar_event_s*"), no, no},
		"ask for a glob of the new name":     {named(ask, "*_save"), ask, ask},
		"deny the new name":                  {named(no, "calendar_event_save"), no, no},
		"no beats yes":                       {append(named(yes, "calendar_event_save"), named(no, "calendar_event_create")...), no, yes},
		"exactly the old name":               {exact(yes, "calendar_event_create", ""), yes, ""},
		"exactly the new name":               {exact(yes, "calendar_event_save", ""), yes, yes},
		"exactly a glob":                     {exact(yes, "calendar_event_*", ""), "", ""},
		"exactly the old name and a title":   {exact(yes, "calendar_event_update", "Dentist\nMonday"), "", yes},
		"exactly the old name, other title":  {exact(no, "calendar_event_update", "Dentist"), "", ""},
		"the old name with a pattern":        {[]domain.ApprovalRule{rule(nil, no, domain.RuleMatch{Tool: "calendar_event_create", Pattern: "Dent*"})}, no, ""},
		"the new name with a pattern":        {[]domain.ApprovalRule{rule(nil, yes, domain.RuleMatch{Tool: "calendar_event_save", Pattern: "Dent*"})}, yes, yes},
		"the new name, other pattern":        {[]domain.ApprovalRule{rule(nil, yes, domain.RuleMatch{Tool: "calendar_event_save", Pattern: "Lunch*"})}, "", ""},
		"the new name on another server":     {[]domain.ApprovalRule{rule(nil, no, domain.RuleMatch{Server: "github", Tool: "calendar_event_save"})}, "", ""},
		"a rule of this bot":                 {[]domain.ApprovalRule{rule(&bot, yes, domain.RuleMatch{Tool: "calendar_event_create"}), rule(nil, no, domain.RuleMatch{Tool: "calendar_*"})}, yes, no},
		"a rule of another bot":              {[]domain.ApprovalRule{rule(&other, yes, domain.RuleMatch{Tool: "calendar_event_save"})}, "", ""},
	} {
		for tool, want := range map[string]domain.RuleAction{"calendar_event_create": c.create, "calendar_event_update": c.update} {
			var got domain.RuleAction
			if r := bestRule(c.rules, mergedRequest(tool, bot)); r != nil {
				got = r.Action
			}
			if got != want {
				t.Errorf("%s: %s gets %q, want %q", name, tool, got, want)
			}
		}
	}
	foreign := mergedRequest("calendar_event_create", bot)
	foreign.Kind, foreign.Server = KindMCP, "github"
	if r := bestRule(named(yes, "calendar_event_save"), foreign); r != nil {
		t.Error("a rule for the new name allows a tool of another server")
	}
}

func TestAlwaysAllowOnACardCoversOnlyItsForm(t *testing.T) {
	t.Parallel()
	svc, st, b := newService(t)
	ctx := t.Context()
	for _, preset := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
		if err := st.UpdateBot(ctx, b.ID, func(b *domain.Bot) error { b.ApprovalPreset = preset; return nil }); err != nil {
			t.Fatal(err)
		}
		decide := func(rules []domain.ApprovalRule, tool string) domain.RuleAction {
			t.Helper()
			action, _, err := svc.evaluateWith(ctx, rules, mergedRequest(tool, b.ID))
			if err != nil {
				t.Fatal(err)
			}
			return action
		}
		usual := map[domain.Preset]domain.RuleAction{domain.PresetCareful: ask, domain.PresetBalanced: ask, domain.PresetAutonomous: yes}[preset]
		for tool, other := range map[string]string{"calendar_event_create": "calendar_event_update", "calendar_event_update": "calendar_event_create"} {
			if got := decide(nil, tool); got != usual {
				t.Errorf("%s: %s without a rule: %s", preset, tool, got)
			}
			req := mergedRequest(tool, b.ID)
			rule := alwaysRule(t, domain.ApprovalRequest{BotID: b.ID, Kind: req.Kind, Server: req.Server, Tool: req.Tool, Class: req.Class, Title: req.Title, Preview: &req.Preview, Input: req.Input})
			if got := decide([]domain.ApprovalRule{rule}, tool); got != yes {
				t.Errorf("%s: %s after “Always allow”: %s", preset, tool, got)
			}
			if got := decide([]domain.ApprovalRule{rule}, other); got != usual {
				t.Errorf("%s: “Always allow” for %s makes %s: %s", preset, tool, other, got)
			}
		}
	}
}
