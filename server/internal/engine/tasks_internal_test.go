package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

// A watch runs its command without a session: inside the sandbox of the bot all
// the same, and without the token that acts as the bot.
func TestShellOfABotIsInItsSandboxAndHasNoToken(t *testing.T) {
	t.Parallel()
	e := newSafetyEnv(t)
	e.cfg.BaseURL = "http://acorn.test"
	e.cfg.Sandbox = func(botDir string) runtime.WrapFunc {
		return func(path string, args []string) (string, []string) {
			return "/usr/bin/env", append([]string{"BOX=" + botDir, path}, args...)
		}
	}
	sh, err := e.Shell(e.Bot)
	if err != nil {
		t.Fatal(err)
	}
	out, err := sh.Command(t.Context(), "/bin/sh", `echo "$BOX|$HOME|$ACORN_BOT_ID|$ACORN_BOT_TOKEN$ACORN_URL"`).Output()
	if want := e.Files.BotDir("ada") + "|" + e.Home + "|" + e.Bot.ID + "|\n"; err != nil || string(out) != want {
		t.Errorf("%v: got %q, want %q", err, out, want)
	}
}

// The session of a task can be busy with something else when the user stops
// the task before its turn begins. The turn then ends without the brain.
func TestTaskStoppedBeforeItsTurnBeginsNeverReachesTheBrain(t *testing.T) {
	t.Parallel()
	e := newSafetyEnv(t)
	e.cfg.TasksRunning = 1
	first := make(chan struct{})
	fake := &fakeruntime.Factory{Script: func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "one") {
			<-first
		}
		return fakeruntime.Echo(ctx, r, req)
	}}
	e.cfg.Factories = []runtime.Factory{fake}
	if err := e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Stop)
	ts, err := e.StartTasks(t.Context(), TaskStart{OwnerID: e.Bot.ID, ByUser: true, Specs: []domain.TaskSpec{{Prompt: "one"}, {Prompt: "two"}}})
	if err != nil {
		t.Fatal(err)
	}
	second := ts[1].ID
	becomes := func(state domain.TaskState) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if x, err := e.Task(t.Context(), second); err == nil && x.State == state {
				return
			}
		}
		t.Fatalf("the second task is not %s", state)
	}
	busy := make(chan struct{})
	a := e.actorFor(domain.TaskSession(e.Bot.ID, second))
	a.mu.Lock()
	a.controls = append(a.controls, func() { <-busy })
	a.mu.Unlock()
	a.poke()
	close(first)
	becomes(domain.TaskRunning)
	if _, err := e.StopTask(t.Context(), second, "user"); err != nil {
		t.Fatal(err)
	}
	close(busy)
	becomes(domain.TaskStopped)
	for _, r := range fake.Runtimes() {
		for _, p := range r.Prompts() {
			if strings.Contains(fakeruntime.PromptText(p), "two") {
				t.Fatal("the brain got the work of a task that was stopped before")
			}
		}
	}
}

// While the check thinks about a command, a session of the bot can write
// another script. The command runs only with a text that was checked.
func TestCommandTaskRunsOnlyTheScriptThatWasChecked(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ changes, checks int }{
		"it stays the same":          {0, 1},
		"it changes once":            {1, 2},
		"it changes with each check": {100, 3},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSafetyEnv(t)
			p, last, checks := filepath.Join(e.Home, "x.sh"), "", 0
			checkedTurn(t, e, func(prompt string) {
				last = prompt
				if checks++; checks <= c.changes {
					e.Write(p, fmt.Sprintf("echo text %d\n", checks))
				}
			})
			e.Write(p, "echo text 0\n")
			if err := e.Store.UpdateBot(t.Context(), e.Bot.ID, func(x *domain.Bot) error { *x = e.Bot; return nil }); err != nil {
				t.Fatal(err)
			}
			task := domain.Task{ID: "T1", OwnerID: e.Bot.ID, WorkerID: e.Bot.ID, ThreadID: domain.NewID(), Kind: domain.TaskCommand, Prompt: "bash x.sh"}
			if err := e.Store.CreateTasks(t.Context(), []domain.Task{task}); err != nil {
				t.Fatal(err)
			}
			begun := false
			out, _, err := e.runCommandTask(t.Context(), task, func() { begun = true })
			if checks != c.checks {
				t.Fatalf("%d checks, want %d (%q, %v)", checks, c.checks, out, err)
			}
			if c.changes >= c.checks {
				if begun || err == nil {
					t.Fatalf("it ran a text that nobody checked: %q %v", out, err)
				}
				return
			}
			want := fmt.Sprintf("echo text %d", c.changes)
			if err != nil || !strings.Contains(last, want) || strings.TrimSpace(out) != strings.TrimPrefix(want, "echo ") {
				t.Fatalf("it printed %q (%v), and the last check saw %q", out, err, last)
			}
		})
	}
}
