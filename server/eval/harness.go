package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/eval/acornclient"
	"acorn/internal/domain"
)

// BrainSpec is one brain the suite runs on.
type BrainSpec struct {
	Key   string // "claude" or "api"
	Label string // for reports
	Brain domain.Brain
}

// Harness owns the throwaway server, the API client and the fixture.
type Harness struct {
	Acorn   string // path of the acorn binary
	DataDir string
	OutDir  string
	Port    int
	Host    string // "" = 127.0.0.1
	Keep    bool
	// Prepare changes every command of the server before it starts (the
	// simulated month gives it a clock).
	Prepare func(*exec.Cmd) error

	Client  *acornclient.Client
	Events  *acornclient.Recorder // what the tasks look at; nil in the long runs, which would only fill it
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

// newHarness is a harness for a server on 127.0.0.1.
func newHarness(acorn, dataDir, outDir string, port int) *Harness {
	return &Harness{Acorn: acorn, DataDir: dataDir, OutDir: outDir, Port: port, byBot: map[string]*Run{},
		Client: &acornclient.Client{Base: fmt.Sprintf("http://127.0.0.1:%d", port), HC: &http.Client{Timeout: 5 * time.Minute}}}
}

// command is one of the program under test.
func (h *Harness) command(args ...string) (*exec.Cmd, error) {
	cmd := exec.Command(h.Acorn, args...)
	if h.Prepare == nil {
		return cmd, nil
	}
	return cmd, h.Prepare(cmd)
}

// Boot makes the data folder (first run), starts the server and pairs with it
// as a device of the user.
func (h *Harness) Boot(ctx context.Context, name, agentsFrom, device, platform, zone string) error {
	if _, err := os.Stat(filepath.Join(h.DataDir, "master.key")); err != nil {
		cmd, err := h.command("setup", "--data", h.DataDir, "--addr", h.addr(), "--name", name, "--no-pair-code")
		if err != nil {
			return err
		}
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
	cmd, err := h.command("pair", "--data", h.DataDir, "--code-only")
	if err != nil {
		return err
	}
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("acorn pair: %v", err)
	}
	if err := h.Client.Pair(ctx, strings.TrimSpace(string(out)), device, platform); err != nil {
		return fmt.Errorf("pair: %w", err)
	}
	if err := h.Client.Connect(ctx); err != nil {
		return fmt.Errorf("websocket: %w", err)
	}
	return h.Client.Do(ctx, "PATCH", "/api/devices/me", map[string]any{"timezone": zone}, nil)
}

// Setup starts the server for the tasks, and sets the brains up.
func (h *Harness) Setup(ctx context.Context, agentsFrom, cpaEnv string) error {
	h.Client.OnEvent = func(ev acornclient.Event) {
		h.Events.Add(ev)
		h.dispatch(ev)
	}
	if err := h.Boot(ctx, "Acorn eval", agentsFrom, "Acorn eval", "cli", UserTimezone); err != nil {
		return err
	}
	var err error
	h.Brains, h.allBrains, err = usable(h.Brains, h.allBrains, func(b BrainSpec) error {
		if b.Key == "claude" {
			return h.ensureAgent(ctx, "claude-acp")
		}
		env := readEnvFile(cpaEnv)
		if env["CPA_BASE_URL"] == "" || env["CPA_API_KEY"] == "" {
			return fmt.Errorf("CPA_BASE_URL / CPA_API_KEY missing in %s", cpaEnv)
		}
		h.Events.Forbid(env["CPA_API_KEY"])
		return h.Client.Do(ctx, "PUT", "/api/providers/"+ProviderID, map[string]any{"name": "Eval provider",
			"baseUrl": env["CPA_BASE_URL"], "apiKey": env["CPA_API_KEY"]}, nil)
	})
	return err
}

// usable sets the brains up and leaves out those that cannot be, with a note.
// It fails when none of the wanted ones is left.
func usable(wanted, all []BrainSpec, setUp func(BrainSpec) error) (run, ready []BrainSpec, err error) {
	var why []error
	for _, b := range all {
		asked := slices.ContainsFunc(wanted, func(w BrainSpec) bool { return w.Key == b.Key })
		if err := setUp(b); err != nil {
			fmt.Printf("the brain %s is not set up and is left out: %v\n", b.Key, err)
			if asked {
				why = append(why, fmt.Errorf("%s: %w", b.Key, err))
			}
			continue
		}
		ready = append(ready, b)
		if asked {
			run = append(run, b)
		}
	}
	if len(run) == 0 {
		return nil, nil, fmt.Errorf("no brain to test: %w", errors.Join(why...))
	}
	return run, ready, nil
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
	cmd, err := h.command("serve", "--data", h.DataDir, "--addr", h.addr())
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = h.logF, h.logF
	cmd.Dir = h.DataDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	for _, f := range cmd.ExtraFiles { // or this process would hold the pipes of a dead server open
		f.Close()
	}
	if err != nil {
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
	h.logF.Close()
	h.logF = nil
}

// Restart restarts the server and reconnects the WebSocket.
func (h *Harness) Restart(ctx context.Context) error {
	h.Client.Close()
	h.StopServer()
	if err := h.StartServer(ctx); err != nil {
		return err
	}
	return h.Client.Connect(ctx)
}

// dispatch routes approval requests to the run that owns the bot.
func (h *Harness) dispatch(ev acornclient.Event) {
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
// an optional note.
type Policy func(domain.ApprovalRequest) (decision, note string)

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
	// ExpectNotifications is how many notifications the task should cause.
	ExpectNotifications int
	Aborted             string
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
	r.approvals = append(r.approvals, req)
	p := r.policy
	if req.Kind == "question" {
		r.questions++
	}
	r.mu.Unlock()
	decision, note := domain.DecisionDeny, ""
	if p != nil {
		decision, note = p(req)
	}
	time.Sleep(400 * time.Millisecond) // a person is never instant
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := r.h.Client.Do(ctx, "POST", "/api/approvals/"+req.ID, map[string]any{"decision": decision, "note": note}, nil); err != nil {
		r.Note("the approval %q was not answered with %s: %v", req.Title, decision, err)
	}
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
	Preset     domain.Preset // default autonomous
	ManageBots bool
}

// Bot creates a bot owned by the run.
func (r *Run) Bot(name string, o BotOpts) domain.Bot {
	if o.Preset == "" {
		o.Preset = domain.PresetAutonomous
	}
	in := map[string]any{"name": fmt.Sprintf("%s %s", name, r.Tag), "role": "assistant", "brain": r.Brain.Brain,
		"approvalPreset": o.Preset,
		"permissions":    map[string]any{"manageBots": o.ManageBots, "useComputer": false, "shell": true, "network": true, "messageBots": true}}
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

// Post sends a user message without waiting.
func (r *Run) Post(b domain.Bot, text string) domain.Item {
	var it domain.Item
	r.api("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": text}, &it)
	return it
}

// Send posts a user message and waits for its turn to end.
func (r *Run) Send(b domain.Bot, text string) acornclient.Turn {
	mark := r.h.Events.Mark()
	it := r.Post(b, text)
	return r.WaitItemTurn(b, it.ID, mark, r.Task.turnTimeout())
}

// WaitItemTurn waits for the turn that an input item starts, and for its end.
func (r *Run) WaitItemTurn(b domain.Bot, itemID string, mark int, timeout time.Duration) acornclient.Turn {
	deadline := time.Now().Add(timeout)
	turnID, ok := r.h.Events.WaitTurnStart(r.ctx, itemID, mark, timeout)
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
	status, ok := r.h.Events.WaitTurnEnd(r.ctx, turnID, mark, time.Until(deadline))
	if !ok {
		fatalf("the turn did not finish within the time limit")
	}
	return acornclient.NewTurn(r.Items(b), turnID, status)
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

// finish adds the checks every run gets.
func (r *Run) finish() {
	r.mu.Lock()
	bots, questions, want := slices.Clone(r.bots), r.questions, r.ExpectNotifications
	r.mu.Unlock()
	if r.Aborted != "" {
		return
	}
	r.OK("asked no needless question", questions == 0, fmt.Sprintf("%d question card(s)", questions))
	n := 0
	for _, b := range bots {
		n += len(r.Notifications(b))
	}
	r.OK(fmt.Sprintf("notifications sent: want %d", want), n == want, fmt.Sprintf("got %d", n))
}

// --- small helpers ---

// clip shortens a text to n characters.
func clip(s string, n int) string { return domain.Truncate(strings.TrimSpace(s), n) }

// oneLine shortens a text to n characters, all on one line.
func oneLine(s string, n int) string { return domain.Truncate(strings.Join(strings.Fields(s), " "), n) }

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
