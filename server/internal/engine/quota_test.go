package engine_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/acp"
	"acorn/internal/appevents"
	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/usertz"
)

const (
	quotaText   = "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 1h34m19s."
	ownReset    = time.Hour + 34*time.Minute + 19*time.Second
	job         = "Pay the baker"
	mailText    = "The baker wants 20 euros"
	alreadyDone = "Send mail to Bob: completed"
	antigravity = "ACORN_FAKE_ANTIGRAVITY"
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(antigravity); dir != "" {
		playAntigravity(dir)
		return
	}
	os.Exit(m.Run())
}

func playAntigravity(dir string) {
	out, in := json.NewEncoder(os.Stdout), bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<24)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Prompt []runtime.ContentBlock `json:"prompt"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil || m.ID == nil {
			continue
		}
		result := map[string]any{"protocolVersion": 1, "sessionId": "s1"}
		if m.Method == "session/prompt" {
			f, _ := os.OpenFile(filepath.Join(dir, "prompts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			_ = json.NewEncoder(f).Encode(fakeruntime.PromptText(runtime.PromptRequest{Content: m.Params.Prompt}))
			f.Close()
			raw, _ := os.ReadFile(filepath.Join(dir, "says"))
			var updates []any
			_ = json.Unmarshal(raw, &updates)
			for _, u := range updates {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s1", "update": u}})
			}
			result = map[string]any{"stopReason": "end_turn"}
		}
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	}
}

type antigravityBrain struct {
	t   *testing.T
	dir string
}

func (a antigravityBrain) Supports(b runtime.Brain) bool { return b.AgentID == "antigravity-acp" }

func (a antigravityBrain) New(b runtime.Brain) (runtime.Runtime, error) {
	exe, err := os.Executable()
	return acp.New(b, acp.Options{AgentID: b.AgentID, Command: acp.Command{Path: exe, Env: append(os.Environ(), antigravity+"="+a.dir)}}), err
}

func (a antigravityBrain) says(updates ...any) {
	a.t.Helper()
	if err := os.WriteFile(filepath.Join(a.dir, "says"), domain.MustJSON(updates), 0o600); err != nil {
		a.t.Fatal(err)
	}
}

func (a antigravityBrain) prompts() []string {
	raw, _ := os.ReadFile(filepath.Join(a.dir, "prompts"))
	var out []string
	for d := json.NewDecoder(strings.NewReader(string(raw))); ; {
		var p string
		if d.Decode(&p) != nil {
			return out
		}
		out = append(out, p)
	}
}

func chunk(text string) any {
	return map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}
}

func (a antigravityBrain) answers() {
	a.says(chunk("Done."), map[string]any{"sessionUpdate": "usage_update", "used": 15, "size": 1000,
		"_meta": map[string]any{"antigravity": map[string]any{"turnUsage": map[string]any{"totalTokens": 15}}}})
}

func (a antigravityBrain) runsOut() {
	a.says(chunk("I start."), map[string]any{"sessionUpdate": "tool_call", "toolCallId": "m1", "title": "Send mail to Bob", "kind": "other", "status": "completed"},
		chunk("\n⚠ "+quotaText+"\n"), map[string]any{"sessionUpdate": "usage_update", "used": 15, "size": 1000})
}

type oneMail struct{}

func (oneMail) Normalize(context.Context, *domain.EventConfig) error { return nil }
func (oneMail) AccountName(context.Context, string) string           { return "me@home.test" }
func (oneMail) Read(context.Context, string, domain.EventConfig, json.RawMessage) (appsources.Reading, error) {
	return appsources.Reading{Next: time.Hour, Take: func(mem json.RawMessage, now time.Time) ([]appevents.Event, json.RawMessage) {
		if mem != nil {
			return nil, mem
		}
		return []appevents.Event{{Source: appevents.Email, Name: "message.received", Key: "1", At: now, Title: "Bill", Actor: "bob@firma.test", Text: mailText}}, json.RawMessage(`1`)
	}}, nil
}

type quotaSrv struct {
	*srv
	own          antigravityBrain
	ada          domain.Bot
	later        atomic.Int64
	fallbackFail atomic.Pointer[error]
	stop         func()
}

func startQuota(t *testing.T, dir string, later time.Duration) *quotaSrv {
	t.Helper()
	q := &quotaSrv{own: antigravityBrain{t, dir}}
	q.later.Store(int64(later))
	q.srv = startSrv(t, dir, nil, func(c *engine.Config) {
		c.Factories = append(c.Factories, q.own)
		c.Now = func() time.Time { return domain.Now().Add(time.Duration(q.later.Load())) }
	}, func(s *srv) {
		s.other.Script = func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
			if err := q.fallbackFail.Load(); err != nil {
				return runtime.TurnResult{}, *err
			}
			return answer(r, "Paid.")
		}
	})
	ctx, end := context.WithCancel(q.ctx)
	var loop sync.WaitGroup
	loop.Go(func() { q.routines.Run(ctx, time.Now()) })
	q.stop = sync.OnceFunc(func() { end(); loop.Wait(); q.srv.stop() })
	t.Cleanup(q.stop)
	return q
}

func newQuota(t *testing.T, fb *domain.Fallback) *quotaSrv {
	t.Helper()
	q := startQuota(t, t.TempDir(), 0)
	q.ada = q.useBrain(q.bot("ada", domain.BotPermissions{}), domain.Brain{Kind: "acp", AgentID: "antigravity-acp"}, fb)
	q.own.runsOut()
	return q
}

func (q *quotaSrv) fallbackFails(err error) { q.fallbackFail.Store(&err) }

type place struct{ thread, routine, task string }

func (q *quotaSrv) at(p place) domain.Bot { return domain.Bot{ThreadID: p.thread} }

func (q *quotaSrv) routine(tr domain.Trigger, notify string, beside bool) place {
	q.t.Helper()
	r, err := q.routines.Create(q.ctx, domain.RoutineInput{BotID: q.ada.ID, Name: "Bills", Prompt: job, Enabled: true, Notify: notify,
		RoutineOptions: domain.RoutineOptions{Beside: beside}, Triggers: []domain.Trigger{tr}}, "user")
	if err != nil {
		q.t.Fatal(err)
	}
	return place{thread: q.ada.ThreadID, routine: r.ID}
}

func dueNow() domain.Trigger {
	return domain.Trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleOnce, At: domain.Ptr(domain.Now())}}
}

func newMail() domain.Trigger {
	return domain.Trigger{Type: domain.TriggerEvent, Event: &domain.EventConfig{Source: appevents.Email, AccountID: "m1", Events: []string{"message.received"}}}
}

var quotaPaths = map[string]func(q *quotaSrv) place{
	"chat": func(q *quotaSrv) place { q.say(q.ada, job); return place{thread: q.ada.ThreadID} },
	"group": func(q *quotaSrv) place {
		g := q.group(q.ada, q.bot("cy", domain.BotPermissions{}))
		q.sendGroup(g, engine.MessageInput{Text: "@ada " + job})
		return place{thread: g.ThreadID}
	},
	"routine by schedule": func(q *quotaSrv) place { return q.routine(dueNow(), domain.NotifyOnFindings, false) },
	"routine by mail":     func(q *quotaSrv) place { return q.routine(newMail(), domain.NotifyAlways, true) },
	"background task": func(q *quotaSrv) place {
		ts, err := q.eng.StartTasks(q.ctx, engine.TaskStart{OwnerID: q.ada.ID, Specs: prompts(job)})
		if err != nil {
			q.t.Fatal(err)
		}
		return place{thread: ts[0].ThreadID, task: ts[0].ID}
	},
}

func (q *quotaSrv) runs(p place) (states []string) {
	q.t.Helper()
	runs, err := q.routines.Runs(q.ctx, p.routine)
	if err != nil {
		q.t.Fatal(err)
	}
	for _, r := range runs {
		states = append(states, string(r.Status))
	}
	return states
}

func (q *quotaSrv) waitEnd(p place, answers, failures int) {
	q.t.Helper()
	q.waitFor("the end of the work", func() bool {
		items := q.items(q.at(p))
		if count(items, domain.KindTurnSummary) < answers || count(items, domain.KindError) < failures {
			return false
		}
		if p.task != "" {
			t, err := q.store.Task(q.ctx, p.task)
			return err == nil && t.Ended()
		}
		return p.routine == "" || !slices.Contains(q.runs(p), string(domain.RunRunning))
	})
	if items := q.items(q.at(p)); count(items, domain.KindTurnSummary) != answers || count(items, domain.KindError) != failures {
		q.t.Fatalf("want %d answers and %d failures in %v", answers, failures, kinds(items))
	}
}

func (q *quotaSrv) notes() []domain.Notification {
	q.t.Helper()
	ns, err := q.store.Notifications(q.ctx, 0)
	if err != nil {
		q.t.Fatal(err)
	}
	return ns
}

func goesOn(t *testing.T, path, prompt string) {
	t.Helper()
	want := []string{job, alreadyDone, "Do not do them again"}
	if path == "routine by mail" {
		want = append(want, mailText)
	}
	for _, w := range want {
		if !strings.Contains(prompt, w) {
			t.Errorf("the prompt lacks %q:\n%s", w, prompt)
		}
	}
}

func (q *quotaSrv) card(p place, resets time.Duration) domain.Recovery {
	q.t.Helper()
	it := q.last(q.at(p), domain.KindError)
	r, hint := recovery(q.t, it), decodeData[domain.ErrorData](q.t, it).Hint
	if r.ResetsAt == nil || time.Until(r.ResetsAt.Add(-resets)).Abs() > time.Minute {
		q.t.Fatalf("the limit starts again %v, want in %s", r.ResetsAt, resets)
	}
	if at := r.ResetsAt.In(usertz.Location(q.ctx, q.store)).Format("15:04"); !strings.Contains(hint, at) {
		q.t.Errorf("the hint does not name %s: %q", at, hint)
	}
	return r
}

var errDown = errors.New("connection refused")

func TestQuotaOnEveryPath(t *testing.T) {
	t.Parallel()
	fallback := &domain.Fallback{Mode: domain.FallbackOwn, Brain: &otherBrain}
	in := func(d time.Duration) error { return quotaError(time.Now().Add(d)) }
	for name, c := range map[string]struct {
		fallback *domain.Fallback
		prepare  func(q *quotaSrv)
		resets   time.Duration
	}{
		"fallback works":                 {fallback, func(*quotaSrv) {}, 0},
		"fallback is down":               {fallback, func(q *quotaSrv) { q.fallbackFails(errDown) }, ownReset},
		"fallback is out for longer":     {fallback, func(q *quotaSrv) { q.fallbackFails(in(5 * time.Hour)) }, ownReset},
		"fallback is back first":         {fallback, func(q *quotaSrv) { q.fallbackFails(in(30 * time.Minute)) }, 30 * time.Minute},
		"fallback was out already":       {fallback, func(q *quotaSrv) { q.fallbackFails(in(30 * time.Minute)); q.useUp(otherBrain) }, 30 * time.Minute},
		"none set":                       {nil, func(*quotaSrv) {}, ownReset},
		"off, though the server has one": {&domain.Fallback{Mode: domain.FallbackOff}, func(q *quotaSrv) { _ = q.eng.SetTurnSettings(q.ctx, domain.TurnSettings{Fallback: &otherBrain}) }, ownReset},
	} {
		for path, start := range quotaPaths {
			t.Run(name+"/"+path, func(t *testing.T) {
				q := newQuota(t, c.fallback)
				c.prepare(q)
				p := start(q)
				works := c.resets == 0
				if works {
					q.waitEnd(p, 1, 0)
					goesOn(t, path, fakeruntime.PromptText(q.other.Runtimes()[0].Prompts()[0]))
				} else {
					q.waitEnd(p, 0, 1)
					q.card(p, c.resets)
				}
				if p.task != "" {
					if task, _ := q.store.Task(q.ctx, p.task); (task.State == domain.TaskDone) != works {
						t.Errorf("the task is %s", task.State)
					}
				}
				if p.routine != "" {
					want, title := string(domain.RunError), "Bills failed"
					if works {
						want, title = string(domain.RunOK), "Bills"
					}
					if got := q.runs(p); len(got) != 1 || got[0] != want {
						t.Errorf("runs %v, want one %s", got, want)
					}
					q.waitFor("the notification", func() bool { return len(q.notes()) > 0 })
					if ns := q.notes(); len(ns) != 1 || ns[0].Title != title {
						t.Errorf("notifications %+v", ns)
					}
				}
			})
		}
	}
}

func (q *quotaSrv) useUp(b domain.Brain) {
	q.t.Helper()
	bea := q.useBrain(q.bot("bea", domain.BotPermissions{}), b, nil)
	q.say(bea, "hello")
	q.waitFor("the limit of the fallback", func() bool { return count(q.items(bea), domain.KindError) == 1 })
}

func TestAFailedRunSaysWhyOnce(t *testing.T) {
	t.Parallel()
	for notify, told := range map[string]int{domain.NotifyOnFindings: 1, domain.NotifyAlways: 1, domain.NotifyNever: 0} {
		t.Run(notify, func(t *testing.T) {
			q := newQuota(t, nil)
			p := q.routine(dueNow(), notify, false)
			q.waitEnd(p, 0, 1)
			if err := q.settled(); err != nil {
				t.Fatal(err)
			}
			if r := q.card(p, ownReset); r.State != domain.RecoveryOpen || !r.CanRetry || r.Routine == nil {
				t.Errorf("card %+v", r)
			}
			if got := q.runs(p); len(got) != 1 || got[0] != string(domain.RunError) {
				t.Errorf("runs %v", got)
			}
			ns := q.notes()
			if len(ns) != told || told > 0 && ns[0].Body != quotaText {
				t.Errorf("notifications %+v", ns)
			}
		})
	}
}

func (q *quotaSrv) settled() error {
	ctx, cancel := context.WithTimeout(q.ctx, 30*time.Second)
	defer cancel()
	if !q.eng.Quiet(ctx) {
		return errors.New("the bots do not come to rest")
	}
	return nil
}

func TestQuotaWorkGoesOnOnceAfterTheReset(t *testing.T) {
	t.Parallel()
	for path, start := range quotaPaths {
		if path == "background task" {
			continue
		}
		for name, restart := range map[string]bool{"running": false, "restarted": true} {
			t.Run(path+"/"+name, func(t *testing.T) {
				q := newQuota(t, &domain.Fallback{Mode: domain.FallbackOwn, Brain: &otherBrain})
				q.fallbackFails(errDown)
				if err := q.eng.SetTurnSettings(q.ctx, domain.TurnSettings{AutoResume: true}); err != nil {
					t.Fatal(err)
				}
				p := start(q)
				q.waitEnd(p, 0, 1)
				if r := q.card(p, ownReset); r.State != domain.RecoveryWaiting || r.ResumeAt == nil {
					t.Fatalf("it does not wait: %+v", r)
				}
				q.own.answers()
				if restart {
					q.stop()
					q = startQuota(t, q.dir, 2*time.Hour)
				} else {
					q.later.Store(int64(2 * time.Hour))
					q.eng.LookAtTheClock()
				}
				q.waitEnd(p, 1, 1)
				q.eng.LookAtTheClock()
				if err := q.settled(); err != nil {
					t.Fatal(err)
				}
				asked := q.own.prompts()
				if len(asked) != 2 {
					t.Fatalf("the brain was asked %d times", len(asked))
				}
				goesOn(t, path, asked[1])
				if left, err := q.store.SettingsWithPrefix(q.ctx, "turn_resume:"); err != nil || len(left) != 0 {
					t.Errorf("still waits: %v %v", left, err)
				}
				if p.routine != "" {
					if got := q.runs(p); !slices.Equal(got, []string{string(domain.RunOK), string(domain.RunError)}) {
						t.Errorf("runs %v", got)
					}
				}
			})
		}
	}
}

func TestLaterTurnOnAFallbackThatFails(t *testing.T) {
	t.Parallel()
	q := newQuota(t, &domain.Fallback{Mode: domain.FallbackOwn, Brain: &otherBrain})
	q.talk(q.ada, "first")
	q.fallbackFails(errDown)
	q.say(q.ada, job)
	p := place{thread: q.ada.ThreadID}
	q.waitEnd(p, 1, 1)
	q.card(p, ownReset)
	it, err := q.eng.SetAutoResume(q.ctx, q.last(q.ada, domain.KindError).ID, true)
	if err != nil || recovery(t, it).State != domain.RecoveryWaiting {
		t.Fatalf("%v %s", err, it.Data)
	}
}

func TestAnotherFaultBeforeTheResetIsNoLimit(t *testing.T) {
	t.Parallel()
	q := newQuota(t, nil)
	p := place{thread: q.ada.ThreadID}
	q.say(q.ada, job)
	q.waitEnd(p, 0, 1)
	q.own.says(chunk("\n⚠ agent executor error: Error 400, Status: INVALID_ARGUMENT\n"))
	q.say(q.ada, job)
	q.waitEnd(p, 0, 2)
	if r := recovery(t, q.last(q.ada, domain.KindError)); r.ResetsAt != nil {
		t.Errorf("card %+v", r)
	}
}

func TestTaskResultsOfARunThatHitTheQuota(t *testing.T) {
	t.Parallel()
	var s *srv
	s = startSrv(t, t.TempDir(), func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		text := fakeruntime.PromptText(req)
		switch {
		case fakeruntime.SessionOf(r.Config()).TaskID() != "":
			return answer(r, "paid")
		case strings.Contains(text, "tasks have ended"):
			return runtime.TurnResult{}, quotaError(time.Now().Add(time.Hour))
		}
		if _, err := s.eng.StartTasks(ctx, engine.TaskStart{OwnerID: r.Config().BotID, Specs: prompts("pay")}); err != nil {
			return runtime.TurnResult{}, err
		}
		return answer(r, "started")
	}, nil, nil)
	t.Cleanup(s.stop)
	b := s.bot("ada", domain.BotPermissions{})
	rt, err := s.routines.Create(s.ctx, domain.RoutineInput{BotID: b.ID, Name: "Bills", Prompt: job, Notify: domain.NotifyAlways, Triggers: []domain.Trigger{newMail()}}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.routines.RunNow(s.ctx, rt.ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("the end of the run", func() bool {
		runs, err := s.routines.Runs(s.ctx, rt.ID)
		return err == nil && runs[0].Status == domain.RunError
	})
	s.waitFor("the notification", func() bool {
		ns, err := s.store.Notifications(s.ctx, 0)
		return err == nil && len(ns) == 1 && ns[0].Title == "Bills failed" && strings.Contains(ns[0].Body, "limit")
	})
	if r := recovery(t, s.last(b, domain.KindError)); r.Cause != domain.CauseLimit {
		t.Errorf("card %+v", r)
	}
}

func TestQuotaWarningIsNoSummary(t *testing.T) {
	t.Parallel()
	q := newQuota(t, nil)
	q.own.answers()
	q.talk(q.ada, "We talk about bees")
	q.own.runsOut()
	if _, err := q.eng.Compact(q.ctx, q.ada.ID); err != nil {
		t.Fatal(err)
	}
	q.waitFor("the end of the compaction", func() bool {
		items := q.items(q.ada)
		return count(items, domain.KindCompaction) == 1 && q.last(q.ada, domain.KindCompaction).Status == domain.ItemError
	})
	if text := domain.Deref(q.last(q.ada, domain.KindCompaction).Text); text != "" {
		t.Errorf("summary %q", text)
	}
	if _, err := q.eng.SwitchBrain(q.ctx, q.ada.ID, otherBrain); err != nil {
		t.Fatal(err)
	}
	q.waitFor("the switch", func() bool { modes, _ := handoffs(t, q.items(q.ada)); return len(modes) == 1 })
	if modes, _ := handoffs(t, q.items(q.ada)); modes[0] != domain.HandoffTranscript {
		t.Errorf("handoff %v", modes)
	}
	if text := domain.Deref(q.last(q.ada, domain.KindCompaction).Text); strings.Contains(text, "quota") || !strings.Contains(text, "bees") {
		t.Errorf("summary %q", text)
	}
}

func TestAFailedRunNamesBothBrains(t *testing.T) {
	t.Parallel()
	const both = " has reached its limit, and the fallback brain failed as well. "
	for name, c := range map[string]struct {
		prepare func(q *quotaSrv)
		answers int
		note    string
		reason  []string
	}{
		"fallback fails":         {func(*quotaSrv) {}, 0, both, []string{both, errDown.Error()}},
		"fallback goes on first": {func(q *quotaSrv) { q.fallbackFail.Store(nil); q.talk(q.ada, "first") }, 1, "This was the fallback brain.", []string{both, errDown.Error()}},
		"fallback was out": {func(q *quotaSrv) { q.fallbackFails(quotaError(time.Now().Add(5 * time.Hour))); q.useUp(otherBrain) }, 0, "is no help",
			[]string{"is no help: it has reached its limit. ", quotaText}},
	} {
		t.Run(name, func(t *testing.T) {
			q := newQuota(t, &domain.Fallback{Mode: domain.FallbackOwn, Brain: &otherBrain})
			c.prepare(q)
			q.fallbackFails(errDown)
			p := q.routine(dueNow(), domain.NotifyAlways, false)
			q.waitEnd(p, c.answers, 1)
			if note := q.card(p, ownReset).Note; !strings.Contains(note+" ", c.note) {
				t.Errorf("the card says %q", note)
			}
			q.waitFor("the notification", func() bool { return len(q.notes()) > 0 })
			runs, err := q.routines.Runs(q.ctx, p.routine)
			if err != nil {
				t.Fatal(err)
			}
			body := q.notes()[0].Body
			if body != domain.Deref(runs[0].Reason) {
				t.Errorf("the notification says %q, the run %q", body, domain.Deref(runs[0].Reason))
			}
			for _, w := range c.reason {
				if strings.Count(body, w) != 1 {
					t.Errorf("want %q once in %q", w, body)
				}
			}
		})
	}
}
