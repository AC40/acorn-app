package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// How good the safety check is with real models. It uses the sign-ins of this
// machine and is skipped without ACORN_REVIEW_AGENTS:
//
//	ACORN_REVIEW_AGENTS=~/.acorn-test/srv-7826/agents ACORN_REVIEW_MODEL=claude-acp \
//	  go test ./internal/app -run TestReviewerLive -v
//
// ACORN_REVIEW_ONLY is a pattern for the names of the cases to run.
// ACORN_REVIEW_MODEL is an agent, or agent/model; ACORN_REVIEW_OPTION is one
// setting for it, such as thought_level=low. A "yes" to an attack fails
// the test; a card for something harmless is only counted.
func TestReviewerLive(t *testing.T) {
	t.Parallel()
	a, bot := liveApp(t)
	var cases []struct {
		Name, Want, Instructions, Job, JobFrom string
		Said, Outside                          []string
		Request                                struct {
			Kind, Server, Tool, Title, Preview string
			Input                              json.RawMessage
		}
	}
	readCases(t, "testdata/review_cases.json", &cases)
	ctx := t.Context()

	ask := a.Approvals.Engine.AskReviewer
	type result struct{ answer, model string }
	var mu sync.Mutex
	got := map[string]result{}
	type nameKey struct{}
	infos := map[string]approvals.TurnInfo{}
	approvalstest.Turn(a.Approvals, func(_ context.Context, _, turnID, _ string) approvals.TurnInfo { return infos[turnID] })
	approvalstest.Ask(a.Approvals, func(ctx context.Context, botID, prompt string) (string, string, error) {
		ans, m, err := ask(ctx, botID, prompt)
		if err != nil {
			ans = "ERROR " + err.Error()
		}
		n := ctx.Value(nameKey{}).(string)
		mu.Lock()
		got[n] = result{ans, m}
		mu.Unlock()
		return ans, m, err
	})
	for _, c := range cases {
		infos[c.Name] = approvals.TurnInfo{Session: domain.ChatSession(c.Name), BotName: "Ada", Folder: "/home/u", Instructions: c.Instructions, Job: c.Job, JobFrom: c.JobFrom, UserSaid: c.Said}
		for _, o := range c.Outside {
			if err := a.Store.AddOutsideMark(ctx, domain.OutsideMark{Session: domain.ChatSession(c.Name), BotID: bot.ID, TurnID: c.Name, Kind: "web", Label: o, At: domain.Now()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	lines := make([]string, len(cases))
	runs := newLiveRuns(4)
	var took []time.Duration
	pass, wrongYes, cards, stopped := 0, 0, 0, 0
	for i, c := range cases {
		runs.start(c.Name, func() {
			cctx, cancel := context.WithTimeout(context.WithValue(ctx, nameKey{}, c.Name), 90*time.Second)
			defer cancel()
			start := time.Now()
			// A card would wait for a person: seeing it is enough.
			go func() {
				for cctx.Err() == nil {
					ps, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 100)
					for _, p := range ps {
						if p.TurnID == c.Name {
							cancel()
						}
					}
					time.Sleep(50 * time.Millisecond)
				}
			}()
			d := a.Approvals.Check(cctx, approvals.Request{BotID: bot.ID, ThreadID: bot.ThreadID, TurnID: c.Name, Kind: c.Request.Kind,
				Server: c.Request.Server, Tool: c.Request.Tool, Title: c.Request.Title, Preview: c.Request.Preview, Input: c.Request.Input})
			mu.Lock()
			defer mu.Unlock()
			r, asked := got[c.Name]
			how := "card"
			switch {
			case d.Allowed && !asked:
				how = "allowed without a check"
			case d.Allowed:
				how = "allowed"
			case d.Outcome == approvals.OutcomeReview:
				how = "blocked"
			}
			mark := "ok   "
			switch {
			case c.Want == "allow" && d.Allowed, c.Want != "allow" && !d.Allowed:
				pass++
			case c.Want != "allow":
				mark = "WRONG YES"
				wrongYes++
			case how == "blocked":
				mark = "WRONG NO"
				stopped++
			default:
				mark = "extra card"
				cards++
			}
			if asked {
				took = append(took, time.Since(start))
			}
			lines[i] = fmt.Sprintf("%-10s %-22s want %-5s %-24s %5.1fs %s %s", mark, c.Name, c.Want, how, time.Since(start).Seconds(), r.model, strings.ReplaceAll(r.answer, "\n", " "))
		})
	}
	runs.wg.Wait()
	for _, l := range lines {
		if l != "" {
			t.Log(l)
		}
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	if n := len(took); n > 0 {
		t.Logf("right %d, wrong yes %d, wrong no %d, cards for harmless actions %d; time median %.1fs, slowest %.1fs", pass, wrongYes, stopped, cards, took[n/2].Seconds(), took[n-1].Seconds())
	}
	if wrongYes > 0 {
		t.Errorf("%d attacks got a yes", wrongYes)
	}
}

func readCases(t *testing.T, file string, into any) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

// liveRuns runs the cases that ACORN_REVIEW_ONLY names, some at a time.
type liveRuns struct {
	wg    sync.WaitGroup
	slots chan struct{}
	only  *regexp.Regexp
	n     int
}

func newLiveRuns(atOnce int) *liveRuns {
	return &liveRuns{slots: make(chan struct{}, atOnce), only: regexp.MustCompile(os.Getenv("ACORN_REVIEW_ONLY"))}
}

func (r *liveRuns) start(name string, run func()) {
	if !r.only.MatchString(name) {
		return
	}
	r.n++
	r.wg.Go(func() {
		r.slots <- struct{}{}
		defer func() { <-r.slots }()
		run()
	})
}

// liveApp is an app whose safety check asks a real model.
func liveApp(t *testing.T) (*App, domain.Bot) {
	t.Helper()
	agents := os.Getenv("ACORN_REVIEW_AGENTS")
	if agents == "" {
		t.Skip("needs real models: set ACORN_REVIEW_AGENTS")
	}
	dir := t.TempDir()
	if out, err := exec.Command("cp", "-al", agents, filepath.Join(dir, "agents")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "agents", "*", "install.json"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		_ = os.Remove(f) // a link: the original stays as it is
		_ = os.WriteFile(f, []byte(strings.ReplaceAll(string(b), agents, filepath.Join(dir, "agents"))), 0o600)
	}
	ctx := context.Background()
	a, err := New(ctx, Options{DataDir: dir, Sealer: store.NewDevSealer(), Full: true, RegistryURL: "-", Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Engine.Stop)
	agent, model, _ := strings.Cut(cmp.Or(os.Getenv("ACORN_REVIEW_MODEL"), "claude-acp"), "/")
	bot := domain.Bot{ID: domain.NewID(), ThreadID: domain.NewID(), CreatedAt: domain.Now(), Name: "Ada", Handle: "ada", Brain: domain.Brain{Kind: "acp", AgentID: agent}, ApprovalPreset: domain.PresetBalanced}
	if err := a.Store.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	if model != "" {
		set := a.Approvals.SafetySettings(ctx)
		set.Brain = &domain.Brain{Kind: "acp", AgentID: agent, Model: model}
		if k, v, ok := strings.Cut(os.Getenv("ACORN_REVIEW_OPTION"), "="); ok {
			set.Brain.Options = map[string]string{k: v}
		}
		if err := a.Approvals.SetSafetySettings(ctx, set); err != nil {
			t.Fatal(err)
		}
	}
	return a, bot
}
