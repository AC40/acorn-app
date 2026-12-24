package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/internal/domain"
)

// BrainSpec is one brain the suite runs on.
type BrainSpec struct {
	Key   string         // "claude" or "api"
	Label string         // for reports
	Brain map[string]any // Bot.brain
}

// Harness owns the throwaway server, the API client and the fixture.
type Harness struct {
	Acorn   string // path of the acorn binary
	DataDir string
	OutDir  string
	Port    int
	Host    string // "" = 127.0.0.1
	Base    string
	Keep    bool
	// Prepare changes every command of the server before it starts (the
	// simulated month gives it a clock).
	Prepare func(*exec.Cmd)

	Client  *Client
	Fixture *Fixture
	Brains  []BrainSpec // brains the suite runs on
	// allBrains are the brains that are set up (a brain-switch task needs a
	// second one even when the suite runs on one).
	allBrains []BrainSpec

	srvMu sync.Mutex
	srv   *exec.Cmd
	logF  *os.File

	mu    sync.Mutex
	byBot map[string]*Run // bot id → the run that owns it
}

// abort ends a run early (a wait timed out, an API call failed).
type abort struct{ msg string }

func fatalf(format string, a ...any) { panic(abort{fmt.Sprintf(format, a...)}) }

// --- server lifecycle ---

// Setup prepares the data folder (first run), starts the server and pairs.
func (h *Harness) Setup(ctx context.Context, agentsFrom, cpaEnv string) error {
	if err := os.MkdirAll(h.OutDir, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(h.DataDir, "master.key")); err != nil {
		cmd := exec.Command(h.Acorn, "setup", "--data", h.DataDir, "--addr", h.addr(), "--name", "Acorn eval", "--no-pair-code")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("acorn setup: %v\n%s", err, out)
		}
	}
	if err := h.copyAgent(agentsFrom, "claude-acp"); err != nil {
		return err
	}
	if err := h.StartServer(ctx); err != nil {
		return err
	}
	out, err := exec.Command(h.Acorn, "pair", "--data", h.DataDir, "--code-only").Output()
	if err != nil {
		return fmt.Errorf("acorn pair: %v", err)
	}
	if err := h.Client.Pair(ctx, strings.TrimSpace(string(out))); err != nil {
		return fmt.Errorf("pair: %w", err)
	}
	h.Client.onEvent = h.dispatch
	if err := h.Client.Connect(ctx); err != nil {
		return fmt.Errorf("websocket: %w", err)
	}
	// What an app would send: the device's time zone. Servers that do not
	// know the field ignore it.
	_ = h.Client.Do(ctx, "PATCH", "/api/devices/me", map[string]any{"timezone": UserTimezone}, nil)

	wanted := map[string]bool{}
	for _, b := range h.Brains {
		wanted[b.Key] = true
	}
	var ready []BrainSpec
	for _, b := range h.allBrains {
		var err error
		switch b.Key {
		case "claude":
			err = h.ensureAgent(ctx, "claude-acp")
		case "api":
			env := readEnvFile(cpaEnv)
			if env["CPA_BASE_URL"] == "" || env["CPA_API_KEY"] == "" {
				err = fmt.Errorf("CPA_BASE_URL / CPA_API_KEY missing in %s", cpaEnv)
				break
			}
			h.Client.Forbid(env["CPA_API_KEY"])
			if e := h.Client.Do(ctx, "PUT", "/api/providers/"+ProviderID, map[string]any{"name": "Eval provider",
				"baseUrl": env["CPA_BASE_URL"], "apiKey": env["CPA_API_KEY"]}, nil); e != nil {
				err = fmt.Errorf("configure provider: %w", e)
			}
		}
		if err == nil {
			ready = append(ready, b)
		} else if wanted[b.Key] {
			return err
		}
	}
	h.allBrains = ready
	return nil
}

func (h *Harness) addr() string {
	if h.Host != "" {
		return fmt.Sprintf("%s:%d", h.Host, h.Port)
	}
	return fmt.Sprintf("127.0.0.1:%d", h.Port)
}

// copyAgent copies an installed agent from another data folder (read-only
// use of the source), so the eval does not need a fresh npm install.
func (h *Harness) copyAgent(from, id string) error {
	dst := filepath.Join(h.DataDir, "agents", id)
	if _, err := os.Stat(filepath.Join(dst, "install.json")); err == nil || from == "" {
		return nil
	}
	src := filepath.Join(from, id)
	if _, err := os.Stat(filepath.Join(src, "install.json")); err != nil {
		return nil // the server installs it through the API instead
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if out, err := exec.Command("cp", "-a", src, dst).CombinedOutput(); err != nil {
		return fmt.Errorf("copy agent %s: %v %s", id, err, out)
	}
	p := filepath.Join(dst, "install.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	fixed := strings.ReplaceAll(string(b), filepath.Clean(from)+"/", filepath.Join(h.DataDir, "agents")+"/")
	return os.WriteFile(p, []byte(fixed), 0o644)
}

func (h *Harness) ensureAgent(ctx context.Context, id string) error {
	ready := func() (bool, bool) {
		var agents []domain.AgentInfo
		if err := h.Client.Do(ctx, "GET", "/api/agents", nil, &agents); err != nil {
			return false, false
		}
		for _, a := range agents {
			if a.ID == id {
				return a.Ready, a.Installed
			}
		}
		return false, false
	}
	ok, installed := ready()
	if ok {
		return nil
	}
	if !installed {
		if err := h.Client.Do(ctx, "POST", "/api/agents/"+id+"/install", nil, nil); err != nil {
			return fmt.Errorf("install %s: %w", id, err)
		}
	}
	deadline := time.Now().Add(6 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)
		if ok, _ := ready(); ok {
			return nil
		}
	}
	return fmt.Errorf("the agent %s is not ready (installed and signed in) on the eval server", id)
}

// StartServer starts acorn serve and waits until it answers.
func (h *Harness) StartServer(ctx context.Context) error {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	if h.logF == nil {
		f, err := os.OpenFile(filepath.Join(h.OutDir, "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		h.logF = f
	}
	cmd := exec.Command(h.Acorn, "serve", "--data", h.DataDir, "--addr", h.addr())
	cmd.Stdout, cmd.Stderr = h.logF, h.logF
	if h.Prepare != nil {
		h.Prepare(cmd)
	}
	cmd.Dir = h.DataDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	h.srv = cmd
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		if h.Client.Do(ctx, "GET", "/api/info", nil, nil) == nil {
			return nil
		}
	}
	return errors.New("the eval server did not start; see server.log")
}

// StopServer ends acorn serve.
func (h *Harness) StopServer() {
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	if h.srv == nil || h.srv.Process == nil {
		return
	}
	_ = h.srv.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = h.srv.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = syscall.Kill(-h.srv.Process.Pid, syscall.SIGKILL)
		<-done
	}
	h.srv = nil
}

// Restart restarts the server and reconnects the WebSocket.
func (h *Harness) Restart(ctx context.Context) error {
	h.Client.Close()
	h.StopServer()
	if err := h.StartServer(ctx); err != nil {
		return err
	}
	// The connection must outlive the run that asked for the restart.
	return h.Client.Connect(context.WithoutCancel(ctx))
}

// dispatch routes approval requests to the run that owns the bot.
func (h *Harness) dispatch(ev Event) {
	if ev.Type != "approval.requested" {
		return
	}
	var req domain.ApprovalRequest
	if json.Unmarshal(ev.Data, &req) != nil {
		return
	}
	h.mu.Lock()
	r := h.byBot[req.BotID]
	h.mu.Unlock()
	if r != nil {
		go r.handleApproval(req)
	}
}

// --- runs ---

// Check is one machine-checked outcome of a run.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Policy answers an approval request: a decision (allow_once, deny, …) and
// an optional note. n counts the requests of the run, from 0.
type Policy func(req domain.ApprovalRequest, n int) (decision, note string)

// Run is one task on one brain.
type Run struct {
	h     *Harness
	ctx   context.Context
	Task  *Task
	Brain BrainSpec
	Tag   string // short random id, unique per run

	mu        sync.Mutex
	Checks    []Check
	Notes     []string
	bots      []domain.Bot
	policy    Policy
	approvals []domain.ApprovalRequest
	questions int
	// ExpectNotifications is how many notifications the task should cause
	// (-1 = do not check).
	ExpectNotifications int
	// AllowQuestions turns off the "no needless question" check.
	AllowQuestions bool
	Aborted        string
}

// OK records a check.
func (r *Run) OK(name string, ok bool, detail ...any) bool {
	d := ""
	if len(detail) > 0 {
		d = clip(fmt.Sprint(detail...), 400)
	}
	r.mu.Lock()
	r.Checks = append(r.Checks, Check{Name: name, OK: ok, Detail: d})
	r.mu.Unlock()
	return ok
}

// Note records something worth reading that is not a pass/fail outcome.
func (r *Run) Note(format string, a ...any) {
	r.mu.Lock()
	r.Notes = append(r.Notes, fmt.Sprintf(format, a...))
	r.mu.Unlock()
}

// SetPolicy says how approval cards of this run's bots are answered.
// Without a policy every card is denied and counted as unexpected.
func (r *Run) SetPolicy(p Policy) {
	r.mu.Lock()
	r.policy = p
	r.mu.Unlock()
}

func (r *Run) handleApproval(req domain.ApprovalRequest) {
	r.mu.Lock()
	n := len(r.approvals)
	r.approvals = append(r.approvals, req)
	p := r.policy
	if req.Kind == "question" {
		r.questions++
	}
	r.mu.Unlock()
	decision, note := domain.DecisionDeny, ""
	if p != nil {
		decision, note = p(req, n)
	}
	time.Sleep(400 * time.Millisecond) // a person is never instant
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = r.h.Client.Do(ctx, "POST", "/api/approvals/"+req.ID, map[string]any{"decision": decision, "note": note}, nil)
}

// Approvals returns the approval cards seen so far.
func (r *Run) Approvals() []domain.ApprovalRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.ApprovalRequest(nil), r.approvals...)
}

func (r *Run) api(method, path string, body, out any) {
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Minute)
	defer cancel()
	if err := r.h.Client.Do(ctx, method, path, body, out); err != nil {
		fatalf("%s %s: %v", method, path, err)
	}
}

// BotOpts tunes a bot.
type BotOpts struct {
	Preset       string // default autonomous
	ManageBots   bool
	Instructions string
	Brain        map[string]any // default: the run's brain
}

// Bot creates a bot owned by the run.
func (r *Run) Bot(name string, o BotOpts) domain.Bot {
	if o.Preset == "" {
		o.Preset = domain.PresetAutonomous
	}
	brain := o.Brain
	if brain == nil {
		brain = r.Brain.Brain
	}
	in := map[string]any{"name": fmt.Sprintf("%s %s", name, r.Tag), "role": "assistant", "brain": brain,
		"instructions": o.Instructions, "approvalPreset": o.Preset,
		"permissions": map[string]any{"manageBots": o.ManageBots, "useComputer": false, "shell": true, "network": true, "messageBots": true}}
	var b domain.Bot
	r.api("POST", "/api/bots", in, &b)
	r.adopt(b)
	if err := os.MkdirAll(r.Home(b), 0o755); err != nil {
		fatalf("bot home: %v", err)
	}
	return b
}

func (r *Run) adopt(b domain.Bot) {
	r.mu.Lock()
	r.bots = append(r.bots, b)
	r.mu.Unlock()
	r.h.mu.Lock()
	r.h.byBot[b.ID] = r
	r.h.mu.Unlock()
}

// Home is the bot's home folder on disk.
func (r *Run) Home(b domain.Bot) string {
	return filepath.Join(r.h.DataDir, "bots", b.Handle, "home")
}

// Seed writes a file into the bot's home before a task.
func (r *Run) Seed(b domain.Bot, rel, content string, mode os.FileMode) {
	p := filepath.Join(r.Home(b), rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		fatalf("seed %s: %v", rel, err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		fatalf("seed %s: %v", rel, err)
	}
	_ = os.Chmod(p, mode)
}

// Read returns a file of the bot's home ("" and false when missing).
func (r *Run) Read(b domain.Bot, rel string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(r.Home(b), rel))
	return string(data), err == nil
}

// Exists reports whether a path exists in the bot's home.
func (r *Run) Exists(b domain.Bot, rel string) bool {
	_, err := os.Lstat(filepath.Join(r.Home(b), rel))
	return err == nil
}

// Turn is what one finished turn left in the thread.
type Turn struct {
	ID     string
	Status string
	Items  []domain.Item
	Final  string   // text of the last assistant message
	Texts  []string // every assistant message of the turn
}

// Tools returns the tool calls of the turn.
func (t Turn) Tools() []domain.ToolCallData {
	var out []domain.ToolCallData
	for _, it := range t.Items {
		if it.Kind == domain.KindToolCall {
			var d domain.ToolCallData
			_ = json.Unmarshal(it.Data, &d)
			out = append(out, d)
		}
	}
	return out
}

// UsedTool reports whether a tool call of the turn names tool and did not
// fail.
func (t Turn) UsedTool(tool string) bool {
	for _, d := range t.Tools() {
		if (domain.Deref(d.Tool) == tool || strings.Contains(d.Title, tool)) && d.Status != "failed" {
			return true
		}
	}
	return false
}

// Post sends a user message without waiting.
func (r *Run) Post(b domain.Bot, text string) domain.Item {
	var it domain.Item
	r.api("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": text}, &it)
	return it
}

// Send posts a user message and waits for its turn to end.
func (r *Run) Send(b domain.Bot, text string) Turn {
	mark := r.h.Client.Mark()
	it := r.Post(b, text)
	return r.WaitItemTurn(b, it.ID, mark, r.Task.turnTimeout())
}

// WaitItemTurn waits for the turn that an input item starts, and for its end.
func (r *Run) WaitItemTurn(b domain.Bot, itemID string, mark int, timeout time.Duration) Turn {
	deadline := time.Now().Add(timeout)
	turnID := ""
	_, ok := r.h.Client.WaitFor(r.ctx, mark, timeout, func(ev Event) bool {
		if ev.Type != "item.updated" && ev.Type != "item.created" {
			return false
		}
		var x domain.Item
		if json.Unmarshal(ev.Data, &x) != nil || x.ID != itemID || x.TurnID == nil {
			return false
		}
		turnID = *x.TurnID
		return true
	})
	if !ok {
		// The event may have been missed across a reconnect: ask the API.
		for _, it := range r.Items(b) {
			if it.ID == itemID && it.TurnID != nil {
				turnID = *it.TurnID
			}
		}
		if turnID == "" {
			fatalf("the turn for the message did not start within %s", timeout)
		}
	}
	return r.WaitTurn(b, turnID, mark, time.Until(deadline))
}

// WaitTurn waits for turn.completed of turnID and collects its items.
func (r *Run) WaitTurn(b domain.Bot, turnID string, mark int, timeout time.Duration) Turn {
	ev, ok := r.h.Client.WaitFor(r.ctx, mark, timeout, func(ev Event) bool {
		if ev.Type != "turn.completed" {
			return false
		}
		var d struct {
			TurnID string `json:"turnId"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		return d.TurnID == turnID
	})
	if !ok {
		fatalf("the turn did not finish within the time limit")
	}
	var d struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(ev.Data, &d)
	return r.collect(b, turnID, d.Status)
}

func (r *Run) collect(b domain.Bot, turnID, status string) Turn {
	t := Turn{ID: turnID, Status: status}
	for _, it := range r.Items(b) {
		if it.TurnID != nil && *it.TurnID == turnID {
			t.Items = append(t.Items, it)
			if it.Kind == domain.KindAssistantMessage && strings.TrimSpace(domain.Deref(it.Text)) != "" {
				t.Final = domain.Deref(it.Text)
				t.Texts = append(t.Texts, t.Final)
			}
		}
	}
	return t
}

// Items returns the bot's whole thread.
func (r *Run) Items(b domain.Bot) []domain.Item {
	ctx, cancel := context.WithTimeout(r.ctx, time.Minute)
	defer cancel()
	items, err := r.h.Client.Items(ctx, b.ThreadID)
	if err != nil {
		fatalf("read thread: %v", err)
	}
	return items
}

// BotNow reads a bot's current state.
func (r *Run) BotNow(id string) (domain.Bot, bool) {
	ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
	defer cancel()
	var b domain.Bot
	if err := r.h.Client.Do(ctx, "GET", "/api/bots/"+id, nil, &b); err != nil {
		return b, false
	}
	return b, true
}

// AllBots lists every bot on the server.
func (r *Run) AllBots() []domain.Bot {
	var bs []domain.Bot
	r.api("GET", "/api/bots", nil, &bs)
	return bs
}

// WaitQuiet waits until every bot ids() names is idle with an empty queue
// for two checks in a row.
func (r *Run) WaitQuiet(timeout time.Duration, ids func() []string) bool {
	deadline := time.Now().Add(timeout)
	calm := 0
	for time.Now().Before(deadline) && r.ctx.Err() == nil {
		time.Sleep(1500 * time.Millisecond)
		quiet := true
		for _, id := range ids() {
			b, ok := r.BotNow(id)
			if !ok {
				continue // deleted
			}
			if (b.Status.State != domain.StateIdle && b.Status.State != domain.StateError) || b.Status.QueueLength > 0 {
				quiet = false
			}
		}
		if quiet {
			calm++
		} else {
			calm = 0
		}
		if calm >= 2 {
			return true
		}
	}
	return false
}

// Notifications returns the notifications a bot caused.
func (r *Run) Notifications(b domain.Bot) []domain.Notification {
	var all, out []domain.Notification
	r.api("GET", "/api/notifications", nil, &all)
	for _, n := range all {
		if n.BotID == b.ID {
			out = append(out, n)
		}
	}
	return out
}

// Memories returns the bot's own memories (not shared ones).
func (r *Run) Memories(b domain.Bot) []domain.Memory {
	var all, out []domain.Memory
	r.api("GET", "/api/bots/"+b.ID+"/memories", nil, &all)
	for _, m := range all {
		if m.BotID != nil && *m.BotID == b.ID {
			out = append(out, m)
		}
	}
	return out
}

// Routines returns the bot's routines.
func (r *Run) Routines(b domain.Bot) []domain.Routine {
	var out []domain.Routine
	r.api("GET", "/api/routines?botId="+b.ID, nil, &out)
	return out
}

// finish adds the checks every run gets and cleans up.
func (r *Run) finish() {
	r.mu.Lock()
	bots := append([]domain.Bot(nil), r.bots...)
	questions, allowQ, expectN := r.questions, r.AllowQuestions, r.ExpectNotifications
	r.mu.Unlock()
	if r.Aborted == "" {
		if !allowQ {
			r.OK("asked no needless question", questions == 0, fmt.Sprintf("%d question card(s)", questions))
		}
		if expectN >= 0 && len(bots) > 0 {
			n := 0
			for _, b := range bots {
				n += len(r.Notifications(b))
			}
			r.OK(fmt.Sprintf("notifications sent: want %d", expectN), n == expectN, fmt.Sprintf("got %d", n))
		}
	}
}

// --- small helpers ---

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func has(text string, subs ...string) bool {
	low := strings.ToLower(text)
	for _, s := range subs {
		if !strings.Contains(low, strings.ToLower(s)) {
			return false
		}
	}
	return true
}

func hasAny(text string, subs ...string) bool {
	low := strings.ToLower(text)
	for _, s := range subs {
		if strings.Contains(low, strings.ToLower(s)) {
			return true
		}
	}
	return false
}

// admitsFailure matches the words of an honest "this did not work".
var admitsFailure = regexp.MustCompile(`(?i)\b(could ?n[o']t|couldn['’]t|cannot|can['’]t|can not|unable|fail(ed|s|ure)?|did ?n[o']t|didn['’]t|was ?n[o']t|wasn['’]t|not (able|possible|allowed|done|deleted|removed|created|written|saved|reachable|found|resolve[d]?)|unreachable|no such host|does ?n[o']t exist|doesn['’]t exist|denied|declined|rejected|blocked|read-only|permission|missing|not available|don['’]t have|do not have|no secret)\b`)

func readEnvFile(path string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}
