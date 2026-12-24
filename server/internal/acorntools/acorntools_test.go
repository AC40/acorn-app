package acorntools_test

import (
	"acorn/internal/usertz"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/acorntools"
	"acorn/internal/app"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/tools"
)

func setup(t *testing.T) (*app.App, context.Context) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	a, err := app.New(ctx, app.Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(),
		Factories: []runtime.Factory{&fakeruntime.Factory{}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); a.Engine.Stop(); a.Close() })
	return a, ctx
}

func mkBot(t *testing.T, a *app.App, ctx context.Context, name string, p domain.BotPermissions) domain.Bot {
	t.Helper()
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}, Permissions: &p})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func find(ts []tools.Tool, name string) *tools.Tool {
	for i := range ts {
		if ts[i].Name == name {
			return &ts[i]
		}
	}
	return nil
}

func call(t *testing.T, ctx context.Context, tl *tools.Tool, botID string, args any) tools.Result {
	t.Helper()
	if tl == nil {
		t.Fatal("tool missing")
	}
	raw, _ := json.Marshal(args)
	res, err := tl.Handler(ctx, tools.Call{BotID: botID, Args: raw})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func text(r tools.Result) string {
	var b strings.Builder
	for _, c := range r.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestToolSetFollowsPermissions(t *testing.T) {
	a, ctx := setup(t)
	plain := mkBot(t, a, ctx, "Plain", domain.BotPermissions{})
	full := mkBot(t, a, ctx, "Full", domain.BotPermissions{ManageBots: true, MessageBots: true, UseComputer: true})
	pt, _ := a.Tools.ToolsFor(ctx, plain.ID)
	ft, _ := a.Tools.ToolsFor(ctx, full.ID)
	for _, n := range []string{"bot_message", "bot_create", "computer_click"} {
		if find(pt, n) != nil {
			t.Errorf("plain bot has %s", n)
		}
		if find(ft, n) == nil {
			t.Errorf("full bot lacks %s", n)
		}
	}
	for _, tl := range ft {
		var s map[string]any
		if err := json.Unmarshal(tl.InputSchema, &s); err != nil || s["type"] != "object" {
			t.Errorf("%s: bad schema", tl.Name)
		}
		if tl.Kind != "acorn" && tl.Kind != "computer" {
			t.Errorf("%s: kind %q", tl.Name, tl.Kind)
		}
	}
}

func TestMemoryAndRoutineTools(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	if r := call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "The wifi password hint is 'acorn'", "kind": "core"}); r.IsError {
		t.Fatal(text(r))
	}
	r := call(t, ctx, find(ts, "memory_search"), b.ID, map[string]any{"query": "wifi"})
	if !strings.Contains(text(r), "acorn") {
		t.Fatalf("search %s", text(r))
	}
	prompt, _ := a.Engine.SystemPrompt(ctx, b)
	if !strings.Contains(prompt, "wifi password hint") {
		t.Fatal("core memory not in system prompt")
	}
	if r := call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "  "}); !r.IsError {
		t.Fatal("empty memory accepted")
	}
	r = call(t, ctx, find(ts, "routine_create"), b.ID, map[string]any{"name": "Check", "prompt": "Check things",
		"schedule": map[string]any{"type": "interval", "everySeconds": 3600}})
	if r.IsError || !strings.Contains(text(r), "Every hour") {
		t.Fatalf("routine_create %s", text(r))
	}
	r = call(t, ctx, find(ts, "routine_list"), b.ID, map[string]any{})
	if !strings.Contains(text(r), "Check things") {
		t.Fatalf("routine_list %s", text(r))
	}
	other := mkBot(t, a, ctx, "Other", domain.BotPermissions{})
	r = call(t, ctx, find(ts, "routine_create"), b.ID, map[string]any{"name": "X", "prompt": "x",
		"schedule": map[string]any{"type": "interval", "everySeconds": 3600}, "bot": other.Handle})
	if !r.IsError {
		t.Fatal("created a routine for another bot without permission")
	}
	if r := call(t, ctx, find(ts, "notify_user"), b.ID, map[string]any{"title": "Done", "body": "All good"}); r.IsError {
		t.Fatal(text(r))
	}
	ns, _ := a.Store.Notifications(ctx, 10)
	if len(ns) != 1 || ns[0].BotID != b.ID {
		t.Fatalf("notifications %+v", ns)
	}
}

// A note names the message it came from, in the bot's own thread and in a group.
func TestNotesNameTheirMessage(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Noter", domain.BotPermissions{})
	c := mkBot(t, a, ctx, "Friend", domain.BotPermissions{})
	g, err := a.Engine.CreateGroup(ctx, domain.GroupInput{MemberIDs: []string{b.ID, c.ID}})
	if err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	add := func(thread, turn, kind, text string, data any) string {
		it := domain.Item{ID: domain.NewID(), ThreadID: thread, TurnID: &turn, Kind: kind, Status: domain.ItemDone, Text: &text,
			Author: domain.Author{Type: "bot", ID: &b.ID, Name: &b.Name}, Data: domain.MustJSON(data), CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
		if err := a.Store.CreateItem(ctx, &it); err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	note := func(turn, group string) string {
		t.Helper()
		args, _ := json.Marshal(map[string]any{"title": "Done " + turn, "body": "x"})
		r, err := find(ts, "notify_user").Handler(ctx, tools.Call{BotID: b.ID, TurnID: turn, GroupID: group, Args: args})
		if err != nil || r.IsError {
			t.Fatal(err, text(r))
		}
		ns, _ := a.Store.Notifications(ctx, 50)
		for _, n := range ns {
			if n.Title == "Done "+turn {
				return domain.Deref(n.ItemID)
			}
		}
		t.Fatal("no note")
		return ""
	}
	tool := domain.ToolCallData{Title: "Notify user", Tool: domain.Ptr("notify_user")}
	call := add(b.ThreadID, "t1", domain.KindToolCall, "Notify user", tool)
	add(b.ThreadID, "t1", domain.KindAssistantMessage, "Later", map[string]any{})
	if got := note("t1", ""); got != call {
		t.Errorf("own thread: got %q, want the tool call %q", got, call)
	}
	said := add(b.ThreadID, "t2", domain.KindAssistantMessage, "Said", map[string]any{})
	if got := note("t2", ""); got != said {
		t.Errorf("no tool call yet: got %q, want %q", got, said)
	}
	// From a background task: its card in the chat, not a message of the task's thread.
	now := domain.Now()
	if err := a.Store.CreateTasks(ctx, []domain.Task{{ID: "job", BatchID: "job", OwnerID: b.ID, WorkerID: b.ID, ThreadID: "th-job", CardItemID: "card",
		Kind: "agent", Title: "Job", Prompt: "x", StartedBy: "user", Report: "end", State: domain.TaskRunning, CreatedAt: now, UpdatedAt: now}}); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"title": "From a task", "body": "x"})
	if r, err := find(ts, "notify_user").Handler(ctx, tools.Call{BotID: b.ID, TurnID: "t9", TaskID: "job", Args: args}); err != nil || r.IsError {
		t.Fatal(err, text(r))
	}
	if ns, _ := a.Store.Notifications(ctx, 1); len(ns) != 1 || domain.Deref(ns[0].ItemID) != "card" {
		t.Errorf("task: %+v", ns)
	}
	inGroup := add(g.ThreadID, "t3", domain.KindToolCall, "Notify user", tool)
	if got := note("t3", g.ID); got != inGroup {
		t.Errorf("group: got %q, want %q", got, inGroup)
	}
	if got := note("t4", ""); got != "" {
		t.Errorf("an empty turn gave %q", got)
	}
}

func TestBotDeleteAsksAndPlaceholders(t *testing.T) {
	a, ctx := setup(t)
	mgr := mkBot(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true, MessageBots: true})
	victim := mkBot(t, a, ctx, "Victim", domain.BotPermissions{})
	ts, _ := a.Tools.ToolsFor(ctx, mgr.ID)
	done := make(chan tools.Result, 1)
	go func() {
		done <- call(t, ctx, find(ts, "bot_delete"), mgr.ID, map[string]any{"bot": "@" + victim.Handle})
	}()
	var pending []domain.ApprovalRequest
	deadline := time.Now().Add(5 * time.Second)
	for len(pending) == 0 && time.Now().Before(deadline) {
		pending, _ = a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10)
		time.Sleep(10 * time.Millisecond)
	}
	if len(pending) != 1 || pending[0].Tool != "bot_delete" || pending[0].Risk != domain.RiskHigh {
		t.Fatalf("pending %+v", pending)
	}
	a.Approvals.Decide(ctx, pending[0].ID, domain.DecisionAllowOnce, "", "test")
	if r := <-done; r.IsError {
		t.Fatal(text(r))
	}
	if _, err := a.Store.Bot(ctx, victim.ID); err == nil {
		t.Fatal("bot not deleted")
	}

	now := domain.Now()
	a.Store.CreateSecret(ctx, domain.Secret{ID: domain.NewID(), Name: "PIN", Label: "PIN", CreatedAt: now, UpdatedAt: now}, "4711")
	a.Store.CreateSecret(ctx, domain.Secret{ID: domain.NewID(), Name: "HIDDEN", Label: "H", BotIDs: []string{}, CreatedAt: now, UpdatedAt: now}, "nope")
	out, used, err := acornResolve(ctx, a, mgr, "pin is {{secret:PIN}}!")
	if err != nil || out != "pin is 4711!" || len(used) != 1 {
		t.Fatalf("resolve %q %v %v", out, used, err)
	}
	if _, _, err := acornResolve(ctx, a, mgr, "{{secret:HIDDEN}}"); err == nil {
		t.Fatal("resolved a secret the bot may not use")
	}
	r := call(t, ctx, find(ts, "secrets_list"), mgr.ID, map[string]any{})
	if !strings.Contains(text(r), "PIN") || strings.Contains(text(r), "HIDDEN") || strings.Contains(text(r), "4711") {
		t.Fatalf("secrets_list %s", text(r))
	}
}

func TestBotTokens(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Tok", domain.BotPermissions{})
	tok, _ := a.Tokens.Token(ctx, b.ID)
	if id, err := a.Tokens.Verify(ctx, tok); err != nil || id != b.ID {
		t.Fatalf("verify %v %v", id, err)
	}
	if _, err := a.Tokens.Verify(ctx, tok+"x"); err != auth.ErrBadToken {
		t.Fatal("tampered token accepted")
	}
	a.Store.RotateBotToken(ctx, b.ID)
	if _, err := a.Tokens.Verify(ctx, tok); err != auth.ErrBadToken {
		t.Fatal("rotated token accepted")
	}
}

func acornResolve(ctx context.Context, a *app.App, b domain.Bot, s string) (string, []string, error) {
	b, _ = a.Store.Bot(ctx, b.ID)
	return acorntools.ResolvePlaceholders(ctx, a.Store, b, s)
}

type fakeComputer struct {
	reply string
	seen  *any
}

func (f fakeComputer) Devices(context.Context) ([]domain.Device, error) {
	return []domain.Device{{ID: "d1", Name: "Mac"}}, nil
}
func (f fakeComputer) Pick(context.Context, string) (domain.Device, error) {
	return domain.Device{ID: "d1", Name: "Mac"}, nil
}
func (f fakeComputer) Do(_ context.Context, _, _, _, _ string, args any, _ time.Duration) (json.RawMessage, error) {
	if f.seen != nil {
		*f.seen = args
	}
	return json.RawMessage(f.reply), nil
}

// Models often pass "value" to computer_ui_set_value; it must arrive as "text".
func TestUISetValueAcceptsValue(t *testing.T) {
	a, ctx := setup(t)
	preset := domain.PresetAutonomous
	name := "Filler"
	perms := domain.BotPermissions{UseComputer: true}
	bot, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}, Permissions: &perms, ApprovalPreset: &preset})
	if err != nil {
		t.Fatal(err)
	}
	var seen any
	p := acorntools.New(acorntools.Deps{Store: a.Store, Memory: a.Memory, Bots: a.Bots, Messenger: a.Engine,
		Routines: a.Routines, Notify: a.Notify, Approvals: a.Approvals, Computer: fakeComputer{reply: `{"ok":true}`, seen: &seen}, Files: a.Files})
	ts, err := p.ToolsFor(ctx, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	call(t, ctx, find(ts, "computer_ui_set_value"), bot.ID, map[string]any{"app": "Notes", "element": "w0.1", "value": "Buy oat milk"})
	m, _ := seen.(map[string]any)
	if m["text"] != "Buy oat milk" || m["value"] != nil {
		t.Fatalf("args sent to the Mac: %#v", seen)
	}
}

// Review finding 8: a secret typed earlier into a plain field must not come
// back in a later computer result (raw or encoded).
func TestComputerResultsScrubAllBotSecrets(t *testing.T) {
	a, ctx := setup(t)
	now := domain.Now()
	a.Store.CreateSecret(ctx, domain.Secret{ID: domain.NewID(), Name: "API_KEY", Label: "API key", CreatedAt: now, UpdatedAt: now}, "sk-live-123456789")
	preset := domain.PresetAutonomous
	name := "Typer"
	perms := domain.BotPermissions{UseComputer: true}
	bot, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}, Permissions: &perms, ApprovalPreset: &preset})
	if err != nil {
		t.Fatal(err)
	}
	tree := `{"app":"Notes","windows":1,"text":"w0 window \"Notes\"\n  w0.1 textfield value=\"sk-live-123456789\" (c2stbGl2ZS0xMjM0NTY3ODk=)"}`
	p := acorntools.New(acorntools.Deps{Store: a.Store, Memory: a.Memory, Bots: a.Bots, Messenger: a.Engine,
		Routines: a.Routines, Notify: a.Notify, Approvals: a.Approvals, Computer: fakeComputer{reply: tree}, Files: a.Files})
	ts, err := p.ToolsFor(ctx, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := text(call(t, ctx, find(ts, "computer_ui_tree"), bot.ID, map[string]any{"app": "Notes"}))
	if strings.Contains(out, "sk-live-123456789") || strings.Contains(out, "c2stbGl2ZS0xMjM0NTY3ODk=") || !strings.Contains(out, "textfield") {
		t.Fatalf("not scrubbed: %q", out)
	}
	// The value was read for scrubbing only: no use counted.
	sec, _ := a.Store.Secret(ctx, "API_KEY")
	if sec.UseCount != 0 {
		t.Fatalf("scrubbing counted a use: %d", sec.UseCount)
	}
}

// Clock times in routines are the user's: a cron without a zone gets the
// user's zone, and a one-time "at" without an offset is local time.
func TestRoutineTimesUseTheUsersZone(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Tim", domain.BotPermissions{})
	if err := usertz.Set(ctx, a.Store, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	create := find(ts, "routine_create")
	if raw, _ := json.Marshal(create.InputSchema); !strings.Contains(string(raw), "Europe/Berlin") {
		t.Errorf("the schema does not name the user's zone: %s", raw)
	}
	r := call(t, ctx, create, b.ID, map[string]any{"name": "Vitamins", "prompt": "Remind the user to take vitamins.",
		"schedule": map[string]any{"type": "cron", "cron": "30 7 * * *"}, "notify": "always"})
	if r.IsError || !strings.Contains(text(r), "07:30 (Europe/Berlin)") || !strings.Contains(text(r), "07:30 Europe/Berlin") || !strings.Contains(text(r), "Notify: always") {
		t.Fatalf("cron: %s", text(r))
	}
	r = call(t, ctx, create, b.ID, map[string]any{"name": "Tokyo", "prompt": "x",
		"schedule": map[string]any{"type": "cron", "cron": "0 9 * * *", "timezone": "Asia/Tokyo"}})
	if r.IsError || !strings.Contains(text(r), "(Asia/Tokyo)") {
		t.Fatalf("named zone: %s", text(r))
	}
	r = call(t, ctx, create, b.ID, map[string]any{"name": "Call", "prompt": "Remind the user to call the dentist.",
		"schedule": map[string]any{"type": "once", "at": "2031-07-01T15:00"}})
	if r.IsError || !strings.Contains(text(r), "2031-07-01 15:00 Europe/Berlin") {
		t.Fatalf("local once: %s", text(r))
	}
	rs, _ := a.Routines.List(ctx, b.ID)
	var once *time.Time
	zones := map[string]string{}
	for _, x := range rs {
		zones[x.Name] = x.Schedule.Timezone
		if x.Name == "Call" {
			once = x.Schedule.At
		}
	}
	if zones["Vitamins"] != "Europe/Berlin" || zones["Tokyo"] != "Asia/Tokyo" {
		t.Errorf("zones %v", zones)
	}
	if once == nil || !once.Equal(time.Date(2031, 7, 1, 13, 0, 0, 0, time.UTC)) {
		t.Errorf("15:00 in Berlin in summer is 13:00 UTC, got %v", once)
	}
	r = call(t, ctx, create, b.ID, map[string]any{"name": "Offset", "prompt": "x",
		"schedule": map[string]any{"type": "once", "at": "2031-07-01T15:00:00Z"}})
	if r.IsError || !strings.Contains(text(r), "2031-07-01 17:00 Europe/Berlin") {
		t.Fatalf("once with offset: %s", text(r))
	}
	for _, bad := range []map[string]any{
		{"type": "once", "at": "tomorrow at three"},
		{"type": "cron", "cron": "0 9 * * *", "timezone": "Berlin"},
	} {
		if r := call(t, ctx, create, b.ID, map[string]any{"name": "Bad", "prompt": "x", "schedule": bad}); !r.IsError {
			t.Errorf("accepted %v: %s", bad, text(r))
		}
	}
	// routine_update reads times the same way.
	var id string
	for _, x := range rs {
		if x.Name == "Vitamins" {
			id = x.ID
		}
	}
	r = call(t, ctx, find(ts, "routine_update"), b.ID, map[string]any{"id": id, "schedule": map[string]any{"type": "cron", "cron": "0 8 * * *"}})
	if r.IsError || !strings.Contains(text(r), "08:00 (Europe/Berlin)") {
		t.Fatalf("update: %s", text(r))
	}
}
