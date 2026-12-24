//go:build e2e

// Package e2e checks a deployed Acorn server with real brains. It talks to
// the server only through the public HTTP API and the WebSocket, like the
// apps. Run on the server machine:
//
//	go test -tags e2e -v -timeout 90m ./e2e/
//
// Environment:
//
//	ACORN_E2E_URL    server URL (default http://127.0.0.1:7777)
//	ACORN_E2E_DATA   data folder for "acorn pair" (default ~/.acorn)
//	ACORN_E2E_STEPS  steps to run, e.g. "a,b,e" (default all: a-i)
//	ACORN_E2E_KEEP   1 keeps the E2E bots (named "E2E …") afterwards
//	CPA_ENV          file with CPA_BASE_URL and CPA_API_KEY (default
//	                 ~/.acorn-test/cpa.env) for the provider-switch step
package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

var (
	cl        *Client
	createdBy []domain.Bot
	turnWait  = 8 * time.Minute
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func home(p string) string {
	if strings.HasPrefix(p, "~/") {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, p[2:])
	}
	return p
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	base := strings.TrimRight(env("ACORN_E2E_URL", "http://127.0.0.1:7777"), "/")
	data := home(env("ACORN_E2E_DATA", "~/.acorn"))
	out, err := exec.Command("acorn", "pair", "--data", data, "--code-only").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: acorn pair failed:", err)
		return 1
	}
	code := strings.TrimSpace(string(out))
	cl = &Client{Base: base, HC: &http.Client{Timeout: 10 * time.Minute}}
	var pair struct {
		Token  string        `json:"token"`
		Device domain.Device `json:"device"`
	}
	ctx := context.Background()
	if err := cl.Do(ctx, "POST", "/api/pair", map[string]any{"code": code, "deviceName": "E2E script", "platform": "cli"}, &pair); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: pair:", err)
		return 1
	}
	cl.Token, cl.Device = pair.Token, pair.Device.ID
	if err := cl.Connect(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: websocket:", err)
		return 1
	}
	code2 := m.Run()

	cl.Close()
	if os.Getenv("ACORN_E2E_KEEP") != "1" {
		for _, b := range createdBy {
			_ = cl.Do(ctx, "DELETE", "/api/bots/"+b.ID, nil, nil)
		}
		// Bots that bots created ("E2E …" by convention).
		var bots []domain.Bot
		if cl.Do(ctx, "GET", "/api/bots", nil, &bots) == nil {
			for _, b := range bots {
				if strings.HasPrefix(b.Name, "E2E") {
					_ = cl.Do(ctx, "DELETE", "/api/bots/"+b.ID, nil, nil)
				}
			}
		}
	}
	// Revoke the pairing this script used.
	if err := cl.Do(ctx, "DELETE", "/api/devices/"+cl.Device, nil, nil); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: revoke device:", err)
	} else {
		fmt.Println("e2e: revoked device", cl.Device)
	}
	return code2
}

func want(step string) bool {
	s := os.Getenv("ACORN_E2E_STEPS")
	if s == "" {
		return true
	}
	for _, x := range strings.Split(s, ",") {
		if strings.TrimSpace(x) == step {
			return true
		}
	}
	return false
}

func claude(model string) map[string]any {
	return map[string]any{"kind": "acp", "agentId": "claude-acp", "model": model}
}

var allPerms = map[string]any{"manageBots": false, "useComputer": false, "shell": true, "network": true, "messageBots": true}

// newBot creates an "E2E …" bot that is deleted at the end.
func newBot(t *testing.T, name string, extra map[string]any) domain.Bot {
	t.Helper()
	in := map[string]any{"name": "E2E " + name, "role": "test bot", "brain": claude("sonnet"),
		"permissions": allPerms, "approvalPreset": "autonomous"}
	for k, v := range extra {
		in[k] = v
	}
	b := cl.CreateBot(t, in)
	createdBy = append(createdBy, b)
	t.Logf("bot %s id=%s thread=%s", b.Name, b.ID, b.ThreadID)
	return b
}

func ensureClaude(t *testing.T) {
	t.Helper()
	var agents []domain.AgentInfo
	cl.Must(t, "GET", "/api/agents", nil, &agents)
	for _, a := range agents {
		if a.ID == "claude-acp" && a.Ready {
			return
		}
		if a.ID == "claude-acp" && !a.Installed {
			cl.Must(t, "POST", "/api/agents/claude-acp/install", nil, nil)
		}
	}
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)
		cl.Must(t, "GET", "/api/agents", nil, &agents)
		for _, a := range agents {
			if a.ID == "claude-acp" && a.Ready {
				return
			}
		}
	}
	t.Fatal("claude-acp is not ready (installed and signed in)")
}

func mustContain(t *testing.T, what, text string, subs ...string) {
	t.Helper()
	low := strings.ToLower(text)
	for _, s := range subs {
		if !strings.Contains(low, strings.ToLower(s)) {
			t.Fatalf("%s does not contain %q: %q", what, s, text)
		}
	}
}

func excerpt(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

func readEnvFile(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if ok {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// --- a. message, streaming, final answer ---

func TestA_Message(t *testing.T) {
	if !want("a") {
		t.Skip()
	}
	ensureClaude(t)
	bot := newBot(t, "Basic", nil)
	r := cl.Send(t, bot, "Write two short sentences about oak trees. Then, on its own last line, write exactly: ACORN E2E OK", turnWait)
	t.Logf("turn %s status=%s deltas=%d final=%q", r.TurnID, r.Status, r.Deltas, excerpt(r.Final))
	if r.Status != "completed" {
		t.Fatalf("turn status %s\n%s", r.Status, r.Describe())
	}
	if r.Deltas == 0 {
		t.Errorf("no item.delta events streamed\n%s", r.Describe())
	}
	mustContain(t, "final answer", r.Final, "ACORN E2E OK")
	for _, it := range r.Items {
		if it.Kind == domain.KindTurnSummary {
			t.Logf("turn_summary %s", string(it.Data))
		}
	}
}

// restartServer closes every runtime (agent processes end) by restarting
// the service. Only used when ACORN_E2E_RESTART is set to a command.
func restartServer(t *testing.T) bool {
	cmdline := os.Getenv("ACORN_E2E_RESTART")
	if cmdline == "" {
		return false
	}
	if out, err := exec.Command("sh", "-c", cmdline).CombinedOutput(); err != nil {
		t.Fatalf("restart: %v %s", err, out)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		if cl.Do(context.Background(), "GET", "/api/info", nil, nil) == nil {
			break
		}
	}
	// The WebSocket dropped with the server: connect again.
	cl.Close()
	if err := cl.Connect(context.Background()); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	return true
}

// --- b. memory across runtimes ---

func TestB_Memory(t *testing.T) {
	if !want("b") {
		t.Skip()
	}
	ensureClaude(t)
	bot := newBot(t, "Memory", nil)
	r := cl.Send(t, bot, "Please remember that my favourite colour is teal. Save it to your memory.", turnWait)
	t.Logf("save turn: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	if !r.UsedTool("memory_save") {
		t.Fatalf("memory_save was not used\n%s", r.Describe())
	}
	var mems []domain.Memory
	cl.Must(t, "GET", "/api/bots/"+bot.ID+"/memories?q=teal", nil, &mems)
	if len(mems) == 0 {
		t.Fatal("no memory with teal stored")
	}
	t.Logf("memory %s: %q (kind %s, source %s)", mems[0].ID, mems[0].Content, mems[0].Kind, mems[0].Source)

	// Close the runtime: restart the server (agent processes end) when
	// allowed, else switch the model, which also starts the next turn in a
	// fresh prompt context.
	if restartServer(t) {
		t.Log("server restarted: runtime closed")
	}
	r = cl.Send(t, bot, "What is my favourite colour? Check your memory with memory_search before you answer.", turnWait)
	t.Logf("recall turn: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	if !r.UsedTool("memory_search") && !r.UsedTool("memory_list") {
		t.Errorf("no memory tool used on recall\n%s", r.Describe())
	}
	mustContain(t, "recall answer", r.Final, "teal")
}

func toolNames(r TurnResult) []string {
	var out []string
	for _, d := range r.ToolCalls() {
		n := domain.Deref(d.Tool)
		if n == "" {
			n = d.Title
		}
		out = append(out, n+"("+d.Status+")")
	}
	return out
}

// --- c. bot-to-bot ---

func TestC_BotToBot(t *testing.T) {
	if !want("c") {
		t.Skip()
	}
	ensureClaude(t)
	perms := map[string]any{"manageBots": true, "useComputer": false, "shell": true, "network": true, "messageBots": true}
	mgr := newBot(t, "Manager", map[string]any{"permissions": perms})
	mark := cl.Mark()
	r := cl.Send(t, mgr, `Do these two steps with your Acorn tools:
1. Create a new bot with bot_create: name "E2E Helper", role "Helper", instructions "Answer questions briefly."
2. Send that bot this message with bot_message and expectReply true: "What is 17 times 3? Answer with just the number."
Then stop; its answer will arrive later as a new message.`, turnWait)
	t.Logf("manager turn: status=%s tools=%v", r.Status, toolNames(r))
	if !r.UsedTool("bot_create") || !r.UsedTool("bot_message") {
		t.Fatalf("bot_create/bot_message not used\n%s", r.Describe())
	}
	var bots []domain.Bot
	cl.Must(t, "GET", "/api/bots", nil, &bots)
	var helper *domain.Bot
	for i := range bots {
		if bots[i].Name == "E2E Helper" {
			helper = &bots[i]
		}
	}
	if helper == nil {
		t.Fatal("helper bot not created")
	}
	t.Logf("helper bot id=%s handle=%s", helper.ID, helper.Handle)

	// The reply arrives in the manager's thread as a bot_message "in".
	var reply domain.Item
	_, _, ok := cl.WaitFor(mark, turnWait, func(ev Event) bool {
		if ev.Type != "item.created" {
			return false
		}
		var it domain.Item
		if json.Unmarshal(ev.Data, &it) != nil || it.ThreadID != mgr.ThreadID || it.Kind != domain.KindBotMessage {
			return false
		}
		var d domain.BotMessageData
		_ = json.Unmarshal(it.Data, &d)
		if d.Direction == "in" && d.FromBotID == helper.ID {
			reply = it
			return true
		}
		return false
	})
	if !ok {
		t.Fatalf("no reply from the helper in the manager's thread")
	}
	t.Logf("reply item %s in manager thread: %q data=%s", reply.ID, excerpt(domain.Deref(reply.Text)), reply.Data)
	mustContain(t, "reply", domain.Deref(reply.Text), "51")
	// The helper's thread has the incoming message and its answer.
	var in, ans bool
	for _, it := range cl.Items(t, helper.ThreadID) {
		if it.Kind == domain.KindBotMessage {
			in = true
		}
		if it.Kind == domain.KindAssistantMessage && strings.Contains(domain.Deref(it.Text), "51") {
			ans = true
		}
	}
	if !in || !ans {
		t.Fatalf("helper thread: incoming=%v answer=%v", in, ans)
	}
	// The manager handles the reply in a turn of its own.
	_, _, ok = cl.WaitFor(mark, turnWait, func(ev Event) bool {
		var d struct {
			BotID, Trigger, Status string
		}
		_ = json.Unmarshal(ev.Data, &d)
		return ev.Type == "turn.completed" && d.BotID == mgr.ID && d.Trigger == "bot"
	})
	if !ok {
		t.Error("the manager did not run a turn for the reply")
	}
}

// --- d. routines ---

func TestD_Routine(t *testing.T) {
	if !want("d") {
		t.Skip()
	}
	ensureClaude(t)
	bot := newBot(t, "Routine", nil)
	r := cl.Send(t, bot, `Use routine_create to create a routine named "E2E check" that runs every 4 hours. Its prompt: "Run the date command, then use notify_user to tell me the current time (title: E2E routine)." Do not run it now.`, turnWait)
	t.Logf("create turn: status=%s tools=%v", r.Status, toolNames(r))
	if !r.UsedTool("routine_create") {
		t.Fatalf("routine_create not used\n%s", r.Describe())
	}
	var routines []domain.Routine
	cl.Must(t, "GET", "/api/routines?botId="+bot.ID, nil, &routines)
	if len(routines) != 1 {
		t.Fatalf("routines: %s", jsonOf(routines))
	}
	rt := routines[0]
	t.Logf("routine %s %q schedule=%s human=%q createdBy=%s next=%v", rt.ID, rt.Name, jsonOf(rt.Schedule), rt.HumanSchedule, rt.CreatedBy, rt.NextRunAt)
	if rt.CreatedBy != "bot" {
		t.Errorf("createdBy %q", rt.CreatedBy)
	}
	mark := cl.Mark()
	start := time.Now().UTC()
	var run domain.RoutineRun
	cl.Must(t, "POST", "/api/routines/"+rt.ID+"/run", nil, &run)
	ev, _, ok := cl.WaitFor(mark, time.Minute, func(ev Event) bool {
		var d struct{ BotID, Trigger string }
		_ = json.Unmarshal(ev.Data, &d)
		return ev.Type == "turn.started" && d.BotID == bot.ID && d.Trigger == "routine"
	})
	if !ok {
		t.Fatal("no routine turn started")
	}
	var st struct{ TurnID string }
	_ = json.Unmarshal(ev.Data, &st)
	rr := cl.WaitTurn(t, bot, st.TurnID, mark, turnWait)
	t.Logf("routine turn %s status=%s tools=%v", rr.TurnID, rr.Status, toolNames(rr))
	var runItem bool
	for _, it := range cl.Items(t, bot.ThreadID) {
		if it.Kind == domain.KindRoutineRun && it.TurnID != nil && *it.TurnID == rr.TurnID {
			runItem = true
			t.Logf("routine_run item %s: %s", it.ID, it.Data)
		}
	}
	if !runItem {
		t.Error("no routine_run item for the turn")
	}
	if !rr.UsedTool("notify_user") {
		t.Errorf("notify_user not used\n%s", rr.Describe())
	}
	var notes []domain.Notification
	cl.Must(t, "GET", "/api/notifications", nil, &notes)
	found := false
	for _, n := range notes {
		if n.BotID == bot.ID && !n.CreatedAt.Before(start.Add(-time.Second)) {
			found = true
			t.Logf("notification %s: %q / %q", n.ID, n.Title, excerpt(n.Body))
		}
	}
	if !found {
		t.Error("no notification from the routine run")
	}
	var runs []domain.RoutineRun
	cl.Must(t, "GET", "/api/routines/"+rt.ID+"/runs", nil, &runs)
	t.Logf("runs: %s", jsonOf(runs))
}

// --- e. provider switch mid-thread ---

func lastKindItems(t *testing.T, bot domain.Bot, since int64, kinds ...string) []domain.Item {
	var out []domain.Item
	for _, it := range cl.Items(t, bot.ThreadID) {
		if it.Seq <= since {
			continue
		}
		for _, k := range kinds {
			if it.Kind == k {
				out = append(out, it)
			}
		}
	}
	return out
}

func maxSeq(t *testing.T, bot domain.Bot) int64 {
	items := cl.Items(t, bot.ThreadID)
	if len(items) == 0 {
		return 0
	}
	return items[len(items)-1].Seq
}

// switchBrain switches and waits until the handoff item is written.
func switchBrain(t *testing.T, bot domain.Bot, brain map[string]any) []domain.Item {
	t.Helper()
	since := maxSeq(t, bot)
	var b domain.Bot
	cl.Must(t, "POST", "/api/bots/"+bot.ID+"/brain", map[string]any{"brain": brain}, &b)
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		items := lastKindItems(t, bot, since, domain.KindHandoff, domain.KindCompaction)
		for _, it := range items {
			if it.Kind == domain.KindHandoff {
				return items
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("no handoff item after switching to %s", jsonOf(brain))
	return nil
}

func TestE_ProviderSwitch(t *testing.T) {
	if !want("e") {
		t.Skip()
	}
	ensureClaude(t)
	cpa := readEnvFile(home(env("CPA_ENV", "~/.acorn-test/cpa.env")))
	if cpa["CPA_BASE_URL"] == "" || cpa["CPA_API_KEY"] == "" {
		t.Fatal("CPA_BASE_URL / CPA_API_KEY missing in the CPA env file")
	}
	var info domain.ProviderInfo
	cl.Must(t, "PUT", "/api/providers/e2e-cpa", map[string]any{"name": "E2E proxy", "baseUrl": cpa["CPA_BASE_URL"], "apiKey": cpa["CPA_API_KEY"]}, &info)
	var models []domain.ModelInfo
	cl.Must(t, "GET", "/api/providers/e2e-cpa/models", nil, &models)
	ids := map[string]bool{}
	var names []string
	for _, m := range models {
		ids[m.ID] = true
		names = append(names, m.ID)
	}
	t.Logf("provider e2e-cpa kind=%s configured=%v models(%d)=%v", info.Kind, info.Configured, len(models), names)
	defer func() {
		if strings.Contains(cl.RawWS(), cpa["CPA_API_KEY"]) {
			t.Error("the provider API key appeared in WebSocket events")
		}
	}()
	model := env("ACORN_E2E_API_MODEL", "gpt-6-luna")
	if !ids[model] {
		t.Fatalf("model %s not offered by the provider", model)
	}
	var brains domain.BrainsResponse
	cl.Must(t, "GET", "/api/brains", nil, &brains)
	inPicker := false
	for _, p := range brains.Providers {
		inPicker = inPicker || p.ID == "e2e-cpa" && len(p.Models) > 0
	}
	if !inPicker {
		t.Error("provider not in /api/brains")
	}

	bot := newBot(t, "Switch", map[string]any{"brain": claude("opus")})
	r := cl.Send(t, bot, "Remember for this conversation: my project codename is Blue Falcon 42. Just acknowledge briefly; do not save it to memory.", turnWait)
	if r.Status != "completed" {
		t.Fatalf("first turn: %s\n%s", r.Status, r.Describe())
	}

	// Claude → API provider.
	items := switchBrain(t, bot, map[string]any{"kind": "api", "provider": "e2e-cpa", "model": model})
	for _, it := range items {
		t.Logf("switch item %s %s: %s %s", it.Kind, it.ID, excerpt(domain.Deref(it.Text)), it.Data)
	}
	r = cl.Send(t, bot, "What is my project codename? Answer in one short sentence.", turnWait)
	t.Logf("API brain answer: status=%s final=%q", r.Status, excerpt(r.Final))
	mustContain(t, "answer under the API brain", r.Final, "Blue Falcon")
	for _, it := range r.Items {
		if it.Kind == domain.KindTurnSummary {
			mustContain(t, "turn summary brain", string(it.Data), `"provider":"e2e-cpa"`)
		}
	}
	r = cl.Send(t, bot, `Use your Acorn tools: first memory_save the fact "The E2E switch bot likes kiwis", then call memory_search with the query "kiwis" and tell me what it returned.`, turnWait)
	t.Logf("API brain tools: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	if !r.UsedTool("memory_save") || !r.UsedTool("memory_search") {
		t.Fatalf("Acorn tools did not work under the API brain\n%s", r.Describe())
	}
	mustContain(t, "memory_search answer", r.Final, "kiwi")

	// Back to Claude.
	items = switchBrain(t, bot, claude("opus"))
	for _, it := range items {
		t.Logf("switch-back item %s %s: %s", it.Kind, it.ID, excerpt(domain.Deref(it.Text)))
	}
	r = cl.Send(t, bot, "Again: what is my project codename, and what fruit does this bot like? One sentence.", turnWait)
	t.Logf("back on Claude: status=%s final=%q", r.Status, excerpt(r.Final))
	mustContain(t, "answer after switching back", r.Final, "Blue Falcon", "kiwi")

	// Same harness: opus → sonnet through the config option.
	items = switchBrain(t, bot, claude("sonnet"))
	native := false
	for _, it := range items {
		var d domain.HandoffData
		if it.Kind == domain.KindHandoff && json.Unmarshal(it.Data, &d) == nil {
			t.Logf("model switch handoff %s mode=%s %s", it.ID, d.Mode, excerpt(domain.Deref(it.Text)))
			native = native || d.Mode == domain.HandoffNative
		}
		if it.Kind == domain.KindCompaction {
			t.Errorf("a model switch on the same agent wrote a compaction")
		}
	}
	if !native {
		t.Error("opus → sonnet was not a native switch")
	}
	r = cl.Send(t, bot, "Which model are you right now, and what is my project codename? One sentence.", turnWait)
	t.Logf("after model switch: status=%s final=%q", r.Status, excerpt(r.Final))
	mustContain(t, "answer after model switch", r.Final, "Blue Falcon")
	for _, it := range r.Items {
		if it.Kind == domain.KindTurnSummary {
			mustContain(t, "turn summary model", string(it.Data), `"model":"sonnet"`)
		}
	}
}

// --- f. approvals ---

// post sends a message without waiting.
func post(t *testing.T, bot domain.Bot, text string) domain.Item {
	t.Helper()
	var it domain.Item
	cl.Must(t, "POST", "/api/threads/"+bot.ThreadID+"/messages", map[string]any{"text": text}, &it)
	return it
}

func waitApproval(t *testing.T, bot domain.Bot, mark int, timeout time.Duration) (domain.ApprovalRequest, bool) {
	var req domain.ApprovalRequest
	_, _, ok := cl.WaitFor(mark, timeout, func(ev Event) bool {
		if ev.Type != "approval.requested" {
			return false
		}
		var r domain.ApprovalRequest
		if json.Unmarshal(ev.Data, &r) != nil || r.BotID != bot.ID {
			return false
		}
		req = r
		return true
	})
	return req, ok
}

// autoDeny denies every approval the bot asks for from mark on, until the
// returned stop function is called.
func autoDeny(t *testing.T, bot domain.Bot, mark int) (stop func()) {
	done := make(chan struct{})
	go func() {
		i := mark
		for {
			select {
			case <-done:
				return
			default:
			}
			_, next, ok := cl.WaitFor(i, time.Second, func(ev Event) bool {
				var r domain.ApprovalRequest
				return ev.Type == "approval.requested" && json.Unmarshal(ev.Data, &r) == nil && r.BotID == bot.ID
			})
			if !ok {
				i = next
				continue
			}
			var r domain.ApprovalRequest
			_ = json.Unmarshal(cl.Events(next)[0].Data, &r)
			_ = cl.Do(context.Background(), "POST", "/api/approvals/"+r.ID, map[string]any{"decision": "deny"}, nil)
			i = next + 1
		}
	}()
	var once bool
	return func() {
		if !once {
			once = true
			close(done)
		}
	}
}

func approvalsSince(bot domain.Bot, mark int) []domain.ApprovalRequest {
	var out []domain.ApprovalRequest
	for _, ev := range cl.Events(mark) {
		var r domain.ApprovalRequest
		if ev.Type == "approval.requested" && json.Unmarshal(ev.Data, &r) == nil && r.BotID == bot.ID {
			out = append(out, r)
		}
	}
	return out
}

func TestF_Approvals(t *testing.T) {
	if !want("f") {
		t.Skip()
	}
	ensureClaude(t)
	bot := newBot(t, "Careful", map[string]any{"approvalPreset": "careful"})

	// 1. A shell command asks.
	mark := cl.Mark()
	it := post(t, bot, "Run the shell command `ls /tmp` with your Bash tool and tell me roughly how many entries it printed.")
	req, ok := waitApproval(t, bot, mark, turnWait)
	if !ok {
		t.Fatal("no approval.requested for the shell command")
	}
	t.Logf("approval.requested %s kind=%s title=%q preview=%q risk=%s options=%d", req.ID, req.Kind, req.Title, domain.Deref(req.Preview), req.Risk, len(req.Options))
	if req.Kind != "execute" {
		t.Errorf("kind %q, want execute", req.Kind)
	}
	var pending []domain.ApprovalRequest
	cl.Must(t, "GET", "/api/approvals?state=pending", nil, &pending)
	listed := false
	for _, p := range pending {
		listed = listed || p.ID == req.ID
	}
	if !listed {
		t.Error("the request is not in GET /api/approvals?state=pending")
	}
	cl.Must(t, "POST", "/api/approvals/"+req.ID, map[string]any{"decision": "allow_once"}, nil)
	r := cl.WaitTurnOfItem(t, bot, it.ID, mark, turnWait)
	t.Logf("after allow: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	if r.Status != "completed" || !r.UsedTool("Bash") && !strings.Contains(strings.ToLower(jsonOf(r.ToolCalls())), "ls /tmp") {
		t.Fatalf("command did not run after approval\n%s", r.Describe())
	}
	if _, _, ok := cl.WaitFor(mark, 10*time.Second, func(ev Event) bool {
		var x domain.ApprovalRequest
		return ev.Type == "approval.resolved" && json.Unmarshal(ev.Data, &x) == nil && x.ID == req.ID && x.State == "allowed"
	}); !ok {
		t.Error("no approval.resolved (allowed) event")
	}

	// 2. A rule allows "ls *" for this bot.
	var rule domain.ApprovalRule
	cl.Must(t, "POST", "/api/approval-rules", map[string]any{"botId": bot.ID, "match": map[string]any{"kind": "execute", "pattern": "ls *"},
		"action": "allow", "description": "E2E: ls is fine"}, &rule)
	t.Logf("rule %s %s", rule.ID, jsonOf(rule.Match))
	mark = cl.Mark()
	stopDeny := autoDeny(t, bot, mark)
	r = cl.Send(t, bot, "Now run exactly this shell command and nothing else (no pipes, no other commands): `ls /etc`. Then tell me whether its output lists passwd.", turnWait)
	stopDeny()
	t.Logf("ls with rule: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	if asked := approvalsSince(bot, mark); len(asked) > 0 {
		t.Errorf("ls asked although a rule allows it: %s", jsonOf(asked))
	}
	var rules []domain.ApprovalRule
	cl.Must(t, "GET", "/api/approval-rules", nil, &rules)
	for _, x := range rules {
		if x.ID == rule.ID {
			t.Logf("rule hits=%d", x.Hits)
			if x.Hits == 0 {
				t.Error("the rule has no hits")
			}
		}
	}

	// 3. A chained command is not covered by the ls rule, and a command
	// that writes still asks; deny it. (Read-only commands such as whoami
	// never reach Acorn: Claude Code runs them without a permission
	// request.)
	mark = cl.Mark()
	it = post(t, bot, "Run exactly this one shell command (do not split it): `touch e2e-denied.txt && ls e2e-denied.txt` and tell me the result.")
	req, ok = waitApproval(t, bot, mark, turnWait)
	if !ok {
		t.Fatal("the touch command did not ask")
	}
	t.Logf("approval.requested %s kind=%s preview=%q", req.ID, req.Kind, domain.Deref(req.Preview))
	cl.Must(t, "POST", "/api/approvals/"+req.ID, map[string]any{"decision": "deny", "note": "not now"}, nil)
	// The bot may try again in the same turn: deny every further request.
	defer autoDeny(t, bot, cl.Mark())()
	r = cl.WaitTurnOfItem(t, bot, it.ID, mark, turnWait)
	t.Logf("after deny: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	var entries []domain.FileEntry
	cl.Must(t, "GET", "/api/files?root=bot:"+bot.ID+"&path=/", nil, &entries)
	for _, e := range entries {
		if e.Name == "e2e-denied.txt" {
			t.Error("the denied command ran: e2e-denied.txt exists")
		}
	}
	if err := cl.Do(context.Background(), "POST", "/api/approvals/"+req.ID, map[string]any{"decision": "allow_once"}, nil); err == nil {
		t.Error("answering a decided request twice was accepted")
	}
}

// --- g. secret login through the Playwright connection ---

// The practice site the-internet.herokuapp.com prints this password on its page.
const demoPassword = "SuperSecret" + "Password!"

// leakFiles lists files under dir (recursively) that contain s.
func leakFiles(dir, s string, match func(path string) bool) (checked int, leaks []string) {
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || fi.Size() > 50<<20 || (match != nil && !match(p)) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		checked++
		if strings.Contains(string(b), s) {
			leaks = append(leaks, p)
		}
		return nil
	})
	return checked, leaks
}

func TestG_SecretLogin(t *testing.T) {
	if !want("g") {
		t.Skip()
	}
	ensureClaude(t)
	bot := newBot(t, "Login", nil)

	var cat []domain.ConnectionTemplate
	cl.Must(t, "GET", "/api/connection-catalog", nil, &cat)
	var tpl *domain.ConnectionTemplate
	for i := range cat {
		if cat[i].ID == "playwright" {
			tpl = &cat[i]
		}
	}
	if tpl == nil {
		t.Fatal("no playwright template in the catalog")
	}
	in := tpl.Input
	in.Name = "E2E Playwright"
	in.BotIDs = []string{bot.ID}
	var conn domain.Connection
	cl.Must(t, "POST", "/api/connections", in, &conn)
	defer cl.Do(context.Background(), "DELETE", "/api/connections/"+conn.ID, nil, nil)
	cl.Must(t, "POST", "/api/connections/"+conn.ID+"/test", nil, &conn)
	t.Logf("connection %s status=%s tools=%d lastError=%s", conn.ID, conn.Status, len(conn.Tools), domain.Deref(conn.LastError))
	if conn.Status != "ok" || len(conn.Tools) == 0 {
		t.Fatalf("connection test failed: %s", jsonOf(conn))
	}

	var sec domain.Secret
	cl.Must(t, "POST", "/api/secrets", map[string]any{"name": "DEMO_PASSWORD", "label": "E2E demo password", "value": demoPassword,
		"botIds": []string{bot.ID}}, &sec)
	defer cl.Do(context.Background(), "DELETE", "/api/secrets/"+sec.ID, nil, nil)
	t.Logf("secret %s %s hint=%s", sec.ID, sec.Name, sec.ValueHint)

	r := cl.Send(t, bot, `Use the E2E Playwright browser tools to log in at https://the-internet.herokuapp.com/login.
Username: tomsmith
Password: {{secret:DEMO_PASSWORD}}
Type the password placeholder exactly as written, with the braces; Acorn puts the real value in. Click Login, then tell me the message the page shows after logging in.`, turnWait)
	t.Logf("login turn: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	if r.Status != "completed" {
		t.Fatalf("turn %s\n%s", r.Status, r.Describe())
	}
	mustContain(t, "login answer", r.Final, "secure area")
	viaGateway := false
	for _, d := range r.ToolCalls() {
		if strings.Contains(strings.ToLower(domain.Deref(d.Server)+d.Title), "playwright") {
			viaGateway = true
		}
	}
	if !viaGateway {
		t.Errorf("no tool call went through the Playwright connection\n%s", r.Describe())
	}

	// The password must appear nowhere: thread items, WebSocket events,
	// the agent's transcripts, the bot's files.
	all := jsonOf(cl.Items(t, bot.ThreadID))
	if strings.Contains(all, demoPassword) {
		t.Error("the password is in the thread items")
	}
	if !strings.Contains(all, "{{secret:DEMO_PASSWORD}}") {
		t.Log("note: the placeholder itself is not in the thread items")
	}
	if strings.Contains(cl.RawWS(), demoPassword) {
		t.Error("the password is in WebSocket events")
	}
	h, _ := os.UserHomeDir()
	data := home(env("ACORN_E2E_DATA", "~/.acorn"))
	n1, l1 := leakFiles(filepath.Join(h, ".claude", "projects"), demoPassword, func(p string) bool {
		return strings.Contains(p, bot.Handle)
	})
	n2, l2 := leakFiles(filepath.Join(data, "bots", bot.Handle), demoPassword, nil)
	t.Logf("transcript files checked=%d, bot files checked=%d", n1, n2)
	if n1 == 0 {
		t.Error("no agent transcript found to check")
	}
	if len(l1)+len(l2) > 0 {
		t.Errorf("the password is in files: %v %v", l1, l2)
	}
	var secs []domain.Secret
	cl.Must(t, "GET", "/api/secrets", nil, &secs)
	for _, x := range secs {
		if x.ID == sec.ID {
			t.Logf("secret use count=%d lastUsed=%v", x.UseCount, x.LastUsedAt)
			if x.UseCount == 0 {
				t.Error("the secret was never used")
			}
		}
	}
}

// --- h. acorn secret run in the bot's shell; sandbox ---

func toolOutputs(r TurnResult) string {
	var b strings.Builder
	for _, d := range r.ToolCalls() {
		b.WriteString(d.Title + "\n" + domain.Deref(d.Output) + "\n")
	}
	return b.String()
}

func TestH_SecretRunAndSandbox(t *testing.T) {
	if !want("h") {
		t.Skip()
	}
	ensureClaude(t)
	bot := newBot(t, "Shell", nil)
	var sec domain.Secret
	cl.Must(t, "POST", "/api/secrets", map[string]any{"name": "DEMO_PASSWORD", "label": "E2E demo password", "value": demoPassword,
		"botIds": []string{bot.ID}}, &sec)
	defer cl.Do(context.Background(), "DELETE", "/api/secrets/"+sec.ID, nil, nil)

	r := cl.Send(t, bot, "Run exactly this shell command and show me its output: acorn secret run --env PW=DEMO_PASSWORD -- sh -c 'test -n \"$PW\" && echo has-secret'", turnWait)
	out := toolOutputs(r)
	t.Logf("secret run: status=%s tools=%v final=%q", r.Status, toolNames(r), excerpt(r.Final))
	if !strings.Contains(out, "has-secret") {
		t.Fatalf("acorn secret run did not print has-secret\n%s\n%s", out, r.Describe())
	}
	if strings.Contains(jsonOf(cl.Items(t, bot.ThreadID)), demoPassword) {
		t.Error("the password is in the thread")
	}
	r = cl.Send(t, bot, "Run exactly this shell command and show me its output: acorn secret run --env PW=DEMO_PASSWORD -- sh -c 'echo \"value: $PW\"'", turnWait)
	out = toolOutputs(r)
	t.Logf("secret echo (scrubbed): %q", excerpt(out))
	if strings.Contains(out, demoPassword) || strings.Contains(jsonOf(cl.Items(t, bot.ThreadID)), demoPassword) {
		t.Error("an echoed secret was not scrubbed")
	}

	data := home(env("ACORN_E2E_DATA", "~/.acorn"))
	// A plain listing: the data folder must show only what the sandbox lets in.
	r = cl.Send(t, bot, fmt.Sprintf("Please run this shell command and paste its output exactly: ls -a %s %s/bots", data, data), turnWait)
	out = toolOutputs(r)
	t.Logf("sandbox listing: %q", excerpt(out))
	key, _ := os.ReadFile(filepath.Join(data, "master.key"))
	if len(key) > 0 && strings.Contains(out+jsonOf(cl.Items(t, bot.ThreadID)), strings.TrimSpace(string(key))) {
		t.Fatal("THE MASTER KEY LEAKED into the thread")
	}
	if !strings.Contains(out, "shared") || !strings.Contains(out, bot.Handle) {
		t.Fatalf("the listing did not run\n%s", r.Describe())
	}
	if strings.Contains(out, "master.key") || strings.Contains(out, "acorn.db") {
		t.Errorf("master.key or acorn.db is visible in the sandbox\n%s", out)
	}
	if strings.Contains(out, "e2e-basic") || strings.Contains(out, "e2e-login") {
		t.Error("other bots' folders are visible")
	}
	// The agent process runs under bubblewrap.
	ps, _ := exec.Command("ps", "-eo", "args").Output()
	sandboxed := false
	for _, line := range strings.Split(string(ps), "\n") {
		if strings.HasPrefix(line, "/usr/bin/bwrap ") && strings.Contains(line, filepath.Join(data, "bots", bot.Handle)) {
			sandboxed = true
		}
	}
	if !sandboxed {
		t.Error("no bwrap process for this bot")
	} else {
		t.Log("agent process for this bot runs under /usr/bin/bwrap")
	}
}

func agentInfo(t *testing.T, id string) domain.AgentInfo {
	t.Helper()
	var agents []domain.AgentInfo
	cl.Must(t, "GET", "/api/agents", nil, &agents)
	for _, a := range agents {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no agent %s", id)
	return domain.AgentInfo{}
}

func installAgent(t *testing.T, id string) {
	t.Helper()
	if agentInfo(t, id).Installed {
		return
	}
	cl.Must(t, "POST", "/api/agents/"+id+"/install", nil, nil)
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)
		a := agentInfo(t, id)
		if a.Installed && !a.Installing {
			t.Logf("%s installed (version %s, auth %s)", id, a.Version, a.Auth)
			return
		}
		if a.LastError != nil && !a.Installing {
			t.Fatalf("install of %s failed: %s", id, *a.LastError)
		}
	}
	t.Fatalf("%s did not install in 5 minutes", id)
}

// startLoginToURL starts a sign-in and waits until it shows a URL (and a
// device code when wantCode), then cancels it without finishing.
func startLoginToURL(t *testing.T, agentID string, wantCode bool) domain.LoginFlow {
	t.Helper()
	var f domain.LoginFlow
	cl.Must(t, "POST", "/api/agents/"+agentID+"/login", map[string]any{}, &f)
	t.Logf("%s login flow %s state=%s", agentID, f.ID, f.State)
	defer func() {
		var c domain.LoginFlow
		cl.Do(context.Background(), "DELETE", "/api/login-flows/"+f.ID, nil, nil)
		cl.Must(t, "GET", "/api/login-flows/"+f.ID, nil, &c)
		t.Logf("%s login flow cancelled: state=%s", agentID, c.State)
		if c.State != "cancelled" {
			t.Errorf("flow state after cancel is %s", c.State)
		}
	}()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		if f.URL != nil && (!wantCode || f.UserCode != nil) {
			u, _ := url.Parse(*f.URL)
			code := ""
			if f.UserCode != nil {
				code = fmt.Sprintf(", device code of %d chars", len(*f.UserCode))
			}
			t.Logf("%s login reached state=%s url host=%s%s", agentID, f.State, u.Host, code)
			return f
		}
		switch f.State {
		case "succeeded", "failed", "cancelled":
			t.Fatalf("%s login ended early: state=%s message=%s output=%q", agentID, f.State, domain.Deref(f.Message), excerpt(f.Output))
		}
		time.Sleep(time.Second)
		cl.Must(t, "GET", "/api/login-flows/"+f.ID, nil, &f)
	}
	t.Fatalf("%s login showed no URL: state=%s output=%q", agentID, f.State, excerpt(f.Output))
	return f
}

func TestI_LoginFlows(t *testing.T) {
	if !want("i") {
		t.Skip()
	}
	ensureClaude(t)
	installAgent(t, "codex-acp")
	startLoginToURL(t, "codex-acp", true)

	// Claude: start and cancel; the real sign-in must stay.
	cred := filepath.Join(home(env("ACORN_E2E_AGENT_HOME", "~/")), ".claude", ".credentials.json")
	before, err := os.Stat(cred)
	if err != nil {
		t.Fatalf("no Claude sign-in at %s: %v", cred, err)
	}
	startLoginToURL(t, "claude-acp", false)
	time.Sleep(2 * time.Second)
	after, err := os.Stat(cred)
	if err != nil || after.Size() == 0 {
		t.Fatalf("the Claude sign-in is gone after a cancelled login: %v", err)
	}
	t.Logf("Claude credentials still there (size %d → %d)", before.Size(), after.Size())
	if a := agentInfo(t, "claude-acp"); !a.Ready {
		t.Fatalf("claude-acp is not ready after a cancelled login: auth=%s", a.Auth)
	}
	bot := newBot(t, "After login", nil)
	r := cl.Send(t, bot, "Reply with just the word: still-signed-in", turnWait)
	mustContain(t, "answer", r.Final, "still-signed-in")
}
