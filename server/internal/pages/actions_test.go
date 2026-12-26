package pages_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/pages"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func TestButtons(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	r, err := a.Routines.Create(ctx, domain.RoutineInput{BotID: b.ID, Name: "Daily refresh", Prompt: "Refresh the numbers",
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "interval", EverySeconds: 36000}}}, Enabled: true}, "user")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, format, content string) domain.Page {
		t.Helper()
		p, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: name, Title: name, Format: format, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := write("home", "markdown", "```acorn\nbutton: Refresh\nroutine: daily refresh\nstyle: primary\nbutton: Ask\nmessage: How are the deals?\n```\n\n```acorn\nbutton: Broken\nroutine: Nope\n```\n\n```acorn\nbutton: New kind\nfly: x\n```\n\n    ```\n    button: not one\n    ```\n")
	acts, err := a.Pages.Actions(ctx, p)
	if err != nil || len(acts) != 4 {
		t.Fatalf("%d actions %v", len(acts), err)
	}
	if !acts[0].Primary || !strings.Contains(acts[0].Does, "Refresh the numbers") || acts[0].Confirmed || acts[1].Problem != "" ||
		!strings.Contains(acts[1].Does, "How are the deals?") || !strings.Contains(acts[2].Problem, "no routine named") || !strings.Contains(acts[3].Problem, "does not know") {
		t.Fatalf("actions %+v", acts)
	}
	// Nothing runs before the user agreed, and only what is on the page.
	if _, err := a.Pages.RunAction(ctx, p, acts[0].Key, false); !errors.Is(err, pages.ErrConfirm) {
		t.Fatalf("ran without confirmation: %v", err)
	}
	if _, err := a.Pages.RunAction(ctx, p, "0123", true); !errors.Is(err, pages.ErrNoAction) {
		t.Fatalf("made-up key: %v", err)
	}
	if _, err := a.Pages.RunAction(ctx, p, acts[2].Key, true); !refused(err) {
		t.Fatalf("broken button: %v", err)
	}
	press := func(list []domain.PageAction) {
		t.Helper()
		for _, act := range list {
			run, err := a.Pages.RunAction(ctx, p, act.Key, true)
			if err != nil || run.State != domain.ActionRunning {
				t.Fatalf("run %+v %v", run, err)
			}
		}
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if open, err := a.Pages.CheckActions(ctx); err != nil {
				t.Fatal(err)
			} else if open == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		acts, _ = a.Pages.Actions(ctx, p)
	}
	press(acts[:2])
	for _, act := range acts[:2] {
		if !act.Confirmed || act.Run == nil || act.Run.State != domain.ActionDone || act.Run.FinishedAt == nil {
			t.Fatalf("after the run %+v %+v", act, act.Run)
		}
	}
	runs, _ := a.Routines.Runs(ctx, r.ID)
	if len(runs) != 1 {
		t.Fatalf("%d routine runs", len(runs))
	}
	// A button that now does something else asks again.
	p = write("home", "markdown", "```acorn\nbutton: Ask\nmessage: Delete everything\n```")
	acts, _ = a.Pages.Actions(ctx, p)
	if acts[0].Confirmed {
		t.Fatal("a changed button kept its confirmation")
	}
	// Another bot's routine cannot be started.
	name := "Other"
	o, _ := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}})
	op, _, _ := a.Pages.Write(ctx, pages.WriteInput{BotID: o.ID, Name: "x", Title: "x", Format: "html",
		Content: `<script type="application/json" id="acorn-actions">{"go": {"label": "Go", "routine": "` + r.ID + `"}, "hi": {"label": "Hi", "message": "Hi"}}</script>`})
	acts, err = a.Pages.Actions(ctx, op)
	if err != nil || len(acts) != 2 || acts[0].Problem == "" || acts[1].Name != "hi" || acts[1].Problem != "" {
		t.Fatalf("html actions %+v %v", acts, err)
	}
	bad := write("bad", "html", `<script id=acorn-actions type="application/json">{oops</script>`)
	if notes := a.Pages.CheckBlocks(ctx, bad); len(notes) != 1 || !strings.Contains(notes[0], "not valid JSON") {
		t.Fatalf("notes %q", notes)
	}
}

func TestTaskButton(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, _, _ := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "p", Title: "Prices", Content: "```acorn\nbutton: Compare\ntask: Compare the prices of all shops\nbutton: Empty\ntask:\n```"})
	acts, _ := a.Pages.Actions(ctx, p)
	if len(acts) != 2 || !strings.Contains(acts[0].Does, "in the background:\n\nCompare the prices") || acts[1].Problem == "" {
		t.Fatalf("%+v", acts)
	}
	if _, err := a.Pages.RunAction(ctx, p, acts[0].Key, true); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		a.Pages.CheckActions(ctx)
		if acts, _ = a.Pages.Actions(ctx, p); acts[0].Run.State != domain.ActionRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	ts, _ := a.Store.Tasks(ctx, store.TaskFilter{OwnerID: b.ID})
	if acts[0].Run.State != domain.ActionDone || len(ts) != 1 || ts[0].StartedBy != "user" || !strings.Contains(ts[0].Prompt, "button on your page “Prices”") {
		t.Fatalf("%+v %+v", acts[0].Run, ts)
	}
}

func TestButtonFailureShows(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, _, _ := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "p", Title: "p", Content: "```acorn\nbutton: Go\nmessage: hi\n```"})
	acts, _ := a.Pages.Actions(ctx, p)
	run := domain.PageActionRun{ID: domain.NewID(), PageID: p.ID, Key: acts[0].Key, Kind: "message", State: domain.ActionRunning, StartedAt: domain.Now()} // no Ref yet: still starting, so the server's own check leaves it alone
	if err := a.Store.StartActionRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Pages.RunAction(ctx, p, acts[0].Key, true); !errors.Is(err, pages.ErrBusy) {
		t.Fatalf("second press: %v", err)
	}
	run.Ref = "no-such-item"
	if err := a.Store.UpdateActionRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	a.Pages.CheckActions(ctx)
	acts, _ = a.Pages.Actions(ctx, p)
	if acts[0].Run == nil || acts[0].Run.State != domain.ActionFailed || acts[0].Run.Detail == "" {
		t.Fatalf("run %+v", acts[0].Run)
	}
}

// probe is an action under the control of a test.
type probe struct{ onStart func() }

func (probe) Describe(context.Context, domain.Page, string) (string, string, error) {
	return "Tests", "", nil
}

func (p probe) Start(ctx context.Context, _ domain.Page, _ string) (string, error) {
	if p.onStart != nil {
		p.onStart()
	}
	return "ref", ctx.Err()
}

func (probe) Status(context.Context, string) (string, string, error) {
	return domain.ActionDone, "", nil
}

// probePage is a page with one probe button on a server that is not started,
// so nothing but the test follows the run.
func probePage(t *testing.T, r pages.ActionRunner, failed chan string) (*app.App, context.Context, domain.Page, string) {
	t.Helper()
	ctx := t.Context()
	a, err := app.New(ctx, app.Options{DataDir: storetest.Dir(t), Sealer: store.NewDevSealer(), Log: slog.New(errorSignal(failed))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	name := "Pager"
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}})
	if err != nil {
		t.Fatal(err)
	}
	a.Pages = pages.New(a.Store, a.Bus, a.Writer, map[string]pages.ActionRunner{"probe": r}, a.Opts.Log)
	p, _, err := a.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "p", Title: "p", Content: "```acorn\nbutton: Go\nprobe: x\n```"})
	if err != nil {
		t.Fatal(err)
	}
	acts, err := a.Pages.Actions(ctx, p)
	if err != nil || len(acts) != 1 {
		t.Fatalf("%+v %v", acts, err)
	}
	return a, ctx, p, acts[0].Key
}

func TestAPressOutlivesItsRequest(t *testing.T) {
	t.Parallel()
	request, hangUp := context.WithCancel(t.Context())
	a, ctx, p, key := probePage(t, probe{onStart: hangUp}, nil)
	if _, err := a.Pages.RunAction(request, p, key, true); err != nil {
		t.Fatal(err)
	}
	a.Pages.CheckActions(ctx)
	if acts, _ := a.Pages.Actions(ctx, p); acts[0].Run.State != domain.ActionDone {
		t.Fatalf("run %+v", acts[0].Run)
	}
}

// errorSignal sends the text of each error of the log, when there is room.
type errorSignal chan string

func (errorSignal) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelError }
func (s errorSignal) WithAttrs([]slog.Attr) slog.Handler         { return s }
func (s errorSignal) WithGroup(string) slog.Handler              { return s }
func (s errorSignal) Handle(_ context.Context, r slog.Record) error {
	select {
	case s <- r.Message:
	default:
	}
	return nil
}

func TestFollowerGoesOnAfterAFailedRead(t *testing.T) {
	t.Parallel()
	failed := make(chan string, 1)
	a, ctx, p, key := probePage(t, probe{}, failed)
	// From before a restart: no press wakes the follower.
	run := domain.PageActionRun{ID: domain.NewID(), PageID: p.ID, Key: key, Kind: "probe", Ref: "ref", State: domain.ActionRunning, StartedAt: domain.Now()}
	if err := a.Store.StartActionRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	rename := func(from, to string) {
		t.Helper()
		if _, err := a.Store.DB().Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
			t.Fatal(err)
		}
	}
	rename("page_action_runs", "away")
	go a.Pages.FollowActions(ctx)
	select {
	case <-failed:
	case <-time.After(10 * time.Second):
		t.Fatal("the failed read is not in the log")
	}
	rename("away", "page_action_runs")
	for range 1000 {
		if acts, _ := a.Pages.Actions(ctx, p); acts[0].Run.State == domain.ActionDone {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the button still runs")
}
