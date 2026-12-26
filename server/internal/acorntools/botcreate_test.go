package acorntools_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
)

// A bot with "Manage bots" cannot mint a bot with more rights than its own.
func TestBotCreateGivesAtMostTheCreatorsRights(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	now := domain.Now()
	for _, n := range []string{"MINE", "OTHER"} {
		if err := a.Store.CreateSecret(ctx, domain.Secret{ID: "s-" + n, Name: n, Label: n, CreatedAt: now, UpdatedAt: now}, "v-"+n); err != nil {
			t.Fatal(err)
		}
	}
	conn := domain.Connection{ID: "c-private", Status: "ok", Auth: "none", CreatedAt: now, UpdatedAt: now}
	conn.Name, conn.Transport, conn.URL, conn.BotIDs = "private", "http", domain.Ptr("http://x"), []string{}
	if err := a.Store.CreateConnection(ctx, conn); err != nil {
		t.Fatal(err)
	}

	creator := mkBot(t, a, ctx, "Creator", domain.BotPermissions{ManageBots: true, MessageBots: true, Shell: true})
	careful := domain.PresetCareful
	if _, err := a.Bots.Update(ctx, creator.ID, domain.BotInput{ApprovalPreset: &careful, SecretIDs: domain.Some([]string{"s-MINE"})}); err != nil {
		t.Fatal(err)
	}
	// careful asks for bot_create; a rule lets this test go on.
	if err := a.Store.CreateRule(ctx, domain.ApprovalRule{ID: "r1", Match: domain.RuleMatch{Server: "acorn", Tool: "bot_create"},
		Action: domain.ActionAllow, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.BotTools.ToolsFor(ctx, creator.ID)
	create := find(ts, "bot_create")

	// Asking for everything gets only what the creator has.
	res := call(t, ctx, create, creator.ID, map[string]any{"name": "Child", "role": "r", "instructions": "i",
		"approvalPreset": "autonomous",
		"permissions":    map[string]bool{"manageBots": true, "useComputer": true, "shell": true, "network": true, "messageBots": true}})
	if res.IsError {
		t.Fatalf("create: %s", text(res))
	}
	child, err := a.Bots.Get(ctx, "child")
	if err != nil {
		t.Fatal(err)
	}
	want := domain.BotPermissions{ManageBots: true, MessageBots: true, Shell: true}
	if !reflect.DeepEqual(child.Permissions, want) {
		t.Errorf("permissions %+v, want %+v", child.Permissions, want)
	}
	if child.ApprovalPreset != domain.PresetCareful {
		t.Errorf("preset %q, want careful", child.ApprovalPreset)
	}
	if child.SecretIDs == nil || len(child.SecretIDs) != 1 || child.SecretIDs[0] != "s-MINE" {
		t.Errorf("secrets %v, want [s-MINE]", child.SecretIDs)
	}
	if len(child.ConnectionIDs) != 0 {
		t.Errorf("connections %v, want none", child.ConnectionIDs)
	}

	// Defaults: no manageBots, secrets narrowed by an explicit list.
	res = call(t, ctx, create, creator.ID, map[string]any{"name": "Child2", "role": "r", "instructions": "i", "secrets": []string{}})
	if res.IsError {
		t.Fatalf("create 2: %s", text(res))
	}
	c2, _ := a.Bots.Get(ctx, "child2")
	if c2.Permissions.ManageBots || c2.Permissions.Network || c2.SecretIDs == nil || len(c2.SecretIDs) != 0 {
		t.Errorf("child2: %+v secrets %v", c2.Permissions, c2.SecretIDs)
	}

	// Secrets and connections the creator may not use are refused.
	for _, args := range []map[string]any{
		{"name": "Bad", "role": "r", "instructions": "i", "secrets": []string{"OTHER"}},
		{"name": "Bad", "role": "r", "instructions": "i", "connectionIds": []string{"c-private"}},
	} {
		tl := create
		raw := args
		res, err := tl.Handler(ctx, toolCall(creator.ID, raw))
		if err == nil && !res.IsError {
			t.Errorf("%v: created, want refused", args)
		} else if err != nil && !strings.Contains(err.Error(), "not one of yours") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := a.Bots.Get(ctx, "bad"); err == nil {
		t.Error("bot Bad exists")
	}
}

// A new bot is balanced unless something else is asked for, and never looser
// than the bot that makes it.
func TestBotCreateGivesNoLooserPreset(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	if err := a.Store.CreateRule(ctx, domain.ApprovalRule{ID: "r1", Match: domain.RuleMatch{Server: "acorn", Tool: "bot_create"},
		Action: domain.ActionAllow, CreatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	const careful, balanced, autonomous = domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous
	for i, c := range []struct{ mine, asked, want domain.Preset }{
		{autonomous, "", balanced}, {autonomous, autonomous, autonomous}, {autonomous, careful, careful},
		{balanced, autonomous, balanced}, {balanced, careful, careful}, {careful, "", careful}, {autonomous, "wild", ""},
	} {
		me := mkBotWith(t, a, ctx, fmt.Sprint("Maker", i), domain.BotPermissions{ManageBots: true}, c.mine)
		ts, _ := a.BotTools.ToolsFor(ctx, me.ID)
		name := fmt.Sprint("Kid", i)
		r := call(t, ctx, find(ts, "bot_create"), me.ID, map[string]any{"name": name, "role": "r", "instructions": "i", "approvalPreset": c.asked})
		kid, err := a.Bots.Get(ctx, strings.ToLower(name))
		if r.IsError != (c.want == "") || (err == nil) != (c.want != "") || kid.ApprovalPreset != c.want {
			t.Errorf("a %s bot asks for %q: %q, %s", c.mine, c.asked, kid.ApprovalPreset, text(r))
		}
	}
}

// A bot that opens only some websites cannot make one that opens more.
func TestBotCreateKeepsTheWebsites(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	creator := mkBot(t, a, ctx, "Creator", domain.BotPermissions{ManageBots: true, Shell: true, Network: true,
		Internet: domain.InternetSites, Sites: []string{"example.com"}})
	if err := a.Store.CreateRule(ctx, domain.ApprovalRule{ID: "r1", Match: domain.RuleMatch{Server: "acorn", Tool: "bot_create"},
		Action: domain.ActionAllow, CreatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, creator.ID)
	create := find(ts, "bot_create")
	for name, tc := range map[string]struct {
		ask  map[string]any
		mode domain.InternetMode
		want []string
	}{
		"one":   {map[string]any{"shell": true, "network": true}, domain.InternetSites, []string{"example.com"}},
		"two":   {map[string]any{"shell": true, "internet": "all"}, domain.InternetSites, []string{"example.com"}},
		"three": {map[string]any{"internet": "sites", "sites": []string{"docs.example.com", "evil.example"}}, domain.InternetSites, []string{"docs.example.com"}},
	} {
		res := call(t, ctx, create, creator.ID, map[string]any{"name": name, "role": "r", "instructions": "i", "permissions": tc.ask})
		if res.IsError {
			t.Fatalf("%s: %s", name, text(res))
		}
		child, err := a.Bots.Get(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if p := child.Permissions; p.Internet != tc.mode || !slices.Equal(p.Sites, tc.want) {
			t.Errorf("%s: %+v", name, p)
		}
	}
}
