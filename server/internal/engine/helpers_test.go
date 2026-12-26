package engine_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/approvals"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/enginetest"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/groups"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/threads"
)

// What the tests of this package share: a server on an empty folder (env), one
// that can be stopped and started again (srv), and short words for what a user
// does and sees.

type env struct {
	t      *testing.T
	ctx    context.Context
	dir    string
	store  *store.Store
	bus    *events.Bus
	appr   *approvals.Service
	eng    *engine.Engine
	groups *groups.Service
	fake   *fakeruntime.Factory
	other  *fakeruntime.Factory
}

// sink records what the engine reports about routine runs.
type sink struct {
	mu     sync.Mutex
	finals []string
	oks    []bool
}

func (s *sink) RetryRun(context.Context, string, func(string)) (domain.RoutineRun, error) {
	return domain.RoutineRun{}, errors.New("the test has no routines")
}

func (s *sink) SetRunItem(ctx context.Context, runID, itemID string) {}

func (s *sink) FinishRun(ctx context.Context, runID string, res routines.RunResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finals, s.oks = append(s.finals, res.FinalText), append(s.oks, res.OK)
}

func (s *sink) last() (string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.finals) == 0 {
		return "", 0
	}
	return s.finals[len(s.finals)-1], len(s.finals)
}

// testDeps are the services of an engine on the folder dir. ref is where the
// approvals find it.
func testDeps(st *store.Store, bus *events.Bus, ref *engine.Ref, dir string) engine.Deps {
	w := threads.New(st, bus)
	appr := approvals.New(approvals.Deps{Store: st, Bus: bus, Writer: w, Engine: ref,
		Scrub: func(_ context.Context, text string) string { return text }})
	return engine.Deps{Store: st, Bus: bus, Writer: w, Approvals: appr, Memory: memory.New(st, w), Files: files.New(dir),
		Tokens: auth.NewBotTokens([]byte("k"), st), Routines: &sink{}, Skills: skills.New(filepath.Join(dir, "skills"), bus, http.DefaultClient),
		Usage: &usageRec{}, Notify: notify.New(st, bus),
		Sites: enginetest.OpenSites{}, Spending: enginetest.NoLimits{}, LimitNote: enginetest.NoNote}
}

func newEnv(t *testing.T, script fakeruntime.Script) *env {
	t.Helper()
	return newEnvWith(t, script, nil)
}

func newEnvWith(t *testing.T, script fakeruntime.Script, routines engine.RoutineSink, opts ...func(dir string, d *engine.Deps)) *env {
	t.Helper()
	return newEnvCfg(t, script, routines, engine.Config{}, opts...)
}

func newEnvCfg(t *testing.T, script fakeruntime.Script, routines engine.RoutineSink, cfg engine.Config, opts ...func(dir string, d *engine.Deps)) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(dir, "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(8192)
	ref := new(engine.Ref)
	deps := testDeps(st, bus, ref, dir)
	fake := &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script, SummaryText: "SUMMARY FROM OLD BRAIN"}
	other := &fakeruntime.Factory{Kind: "api", AgentID: "other"}
	if routines != nil {
		deps.Routines = routines
	}
	for _, o := range opts {
		o(dir, &deps)
	}
	cfg.BaseURL, cfg.CancelGrace = "http://127.0.0.1:7777", time.Second
	cfg.Factories = []runtime.Factory{fake, other}
	eng := engine.New(ref, deps, cfg)
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Stop(); st.Close() })
	return &env{t: t, ctx: ctx, dir: dir, store: st, bus: bus, appr: deps.Approvals, eng: eng, groups: groups.New(st, bus, deps.Approvals, eng), fake: fake, other: other}
}

// srv is a server that can be stopped and started again on the same data.
type srv struct {
	*env
	routines *routines.Service
	purse    *purse
}

func startSrv(t *testing.T, dir string, script fakeruntime.Script, cfg func(*engine.Config), prep func(*srv)) *srv {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(dir, "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(8192)
	ref := new(engine.Ref)
	deps := testDeps(st, bus, ref, dir)
	s := &srv{env: &env{t: t, ctx: ctx, dir: dir, store: st, bus: bus, appr: deps.Approvals,
		fake:  &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script, SummaryText: "SUMMARY FROM OLD BRAIN", Resume: true, SetModelOK: true},
		other: &fakeruntime.Factory{Kind: "api", AgentID: "other"}}}
	s.routines = routines.New(routines.Deps{Store: st, Bus: bus, Notify: deps.Notify, Engine: ref,
		Env: struct{ routines.WatchEnv }{}, Apps: struct{ routines.EventSource }{}, // these tests have no such triggers
		Sender: func(context.Context, string, domain.EventConfig, appevents.Event) string { return "" }})
	c := engine.Config{Factories: []runtime.Factory{s.fake, s.other}, BaseURL: "http://127.0.0.1:7777", CancelGrace: time.Second, ResumeDelay: 20 * time.Millisecond, ResumeStart: 10 * time.Millisecond}
	if cfg != nil {
		cfg(&c)
	}
	s.purse = &purse{}
	deps.Routines, deps.Spending = s.routines, s.purse
	s.eng = engine.New(ref, deps, c)
	s.groups = groups.New(st, bus, deps.Approvals, s.eng)
	if prep != nil {
		prep(s)
	}
	if err := s.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *srv) stop() { s.eng.Stop(); s.store.Close() }

func newSrv(t *testing.T, script fakeruntime.Script, cfg func(*engine.Config)) *srv {
	s := startSrv(t, t.TempDir(), script, cfg, nil)
	t.Cleanup(s.stop)
	return s
}

func (e *env) bot(handle string, perms domain.BotPermissions) domain.Bot {
	e.t.Helper()
	now := domain.Now()
	b := domain.Bot{ID: domain.NewID(), Handle: handle, Name: strings.ToUpper(handle[:1]) + handle[1:], ThreadID: domain.NewID(),
		Brain: domain.Brain{Kind: "acp", AgentID: "fake", Model: "m1"}, Permissions: perms,
		ApprovalPreset: domain.PresetBalanced, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateBot(e.ctx, b); err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (e *env) waitFor(what string, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("timed out waiting for %s", what)
}

func (e *env) idle(b domain.Bot) bool {
	st := e.eng.StatusOf(b)
	return st.State == domain.StateIdle && st.QueueLength == 0 && st.CurrentTurnID == nil
}

// say sends a message and does not wait for the answer.
func (e *env) say(b domain.Bot, text string) domain.Item {
	e.t.Helper()
	it, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: text})
	if err != nil {
		e.t.Fatal(err)
	}
	return it
}

// talk sends messages one after another, each after the answer to the last.
func (e *env) talk(b domain.Bot, texts ...string) {
	e.t.Helper()
	n := count(e.items(b), domain.KindTurnSummary)
	for i, x := range texts {
		e.say(b, x)
		e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == n+i+1 && e.idle(b) })
	}
}

// send posts a user message and waits for its turn; it returns the text the
// brain got.
func (e *env) send(b domain.Bot, m engine.MessageInput) (domain.Item, runtime.PromptRequest) {
	e.t.Helper()
	before := count(e.items(b), domain.KindTurnSummary)
	it, err := e.eng.SendUserMessage(e.ctx, b.ID, m)
	if err != nil {
		e.t.Fatal(err)
	}
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == before+1 })
	ps := e.fake.Last().Prompts()
	return it, ps[len(ps)-1]
}

// promptTexts are the texts of all prompts the bot's brain got.
func (e *env) promptTexts() []string {
	var out []string
	for _, r := range e.fake.Runtimes() {
		for _, p := range r.Prompts() {
			out = append(out, fakeruntime.PromptText(p))
		}
	}
	return out
}

func (e *env) lastPrompt() runtime.PromptRequest {
	ps := e.fake.Last().Prompts()
	return ps[len(ps)-1]
}

func (e *env) items(b domain.Bot) []domain.Item {
	items, _, err := e.store.ListItems(e.ctx, b.ThreadID, 0, 0, 500)
	if err != nil {
		e.t.Fatal(err)
	}
	return items
}

func kinds(items []domain.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, string(it.Kind))
	}
	return out
}

func count(items []domain.Item, kind domain.ItemKind) int {
	n := 0
	for _, it := range items {
		if it.Kind == kind {
			n++
		}
	}
	return n
}

// last is the newest item of a kind in the chat of a bot; there must be one.
func (e *env) last(b domain.Bot, kind domain.ItemKind) domain.Item {
	e.t.Helper()
	items := e.items(b)
	for _, it := range slices.Backward(items) {
		if it.Kind == kind {
			return it
		}
	}
	e.t.Fatalf("no %s in %v", kind, kinds(items))
	return domain.Item{}
}

// lastAssistant is the newest answer of a bot in its chat, "" before the first.
func (e *env) lastAssistant(b domain.Bot) string {
	e.t.Helper()
	if count(e.items(b), domain.KindAssistantMessage) == 0 {
		return ""
	}
	return domain.Deref(e.last(b, domain.KindAssistantMessage).Text)
}

func decodeData[T any](t *testing.T, it domain.Item) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(it.Data, &v); err != nil {
		t.Fatalf("%s: %v", it.Data, err)
	}
	return v
}

func (e *env) group(members ...domain.Bot) domain.Group {
	e.t.Helper()
	var ids []string
	for _, b := range members {
		ids = append(ids, b.ID)
	}
	g, err := e.groups.Create(e.ctx, domain.GroupInput{MemberIDs: ids})
	if err != nil {
		e.t.Fatal(err)
	}
	return g
}

// marks are the labels of what a session has read of others, sorted.
func (e *env) marks(session domain.Session) []string {
	e.t.Helper()
	ms, err := e.store.OutsideMarks(e.ctx, session, time.Time{})
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, m := range ms {
		out = append(out, m.Label)
	}
	slices.Sort(out)
	return out
}

// inStore changes the database behind the back of the server. Tests make it
// fail this way: a trigger that refuses a row, a table that is gone.
func (e *env) inStore(statements string) {
	e.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(e.dir, "a.db"))
	if err != nil {
		e.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(e.ctx, "PRAGMA busy_timeout = 5000; "+statements); err != nil {
		e.t.Fatal(err)
	}
}

// readStore reads one row past the server, for a test that has broken what the
// server reads.
func (e *env) readStore(query string, into ...any) {
	e.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(e.dir, "a.db"))
	if err != nil {
		e.t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRowContext(e.ctx, query).Scan(into...); err != nil {
		e.t.Fatal(err)
	}
}

// answer ends a turn with one message.
func answer(r *fakeruntime.Runtime, text string) (runtime.TurnResult, error) {
	r.Say(text)
	return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: text}, nil
}
