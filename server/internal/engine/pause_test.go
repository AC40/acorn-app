package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

const pause = 16 * time.Minute

type pauses struct {
	*srv
	bot   domain.Bot
	asked []string
}

func withPauses(t *testing.T, brain domain.Brain, sum func(ctx context.Context) (string, error), test func(p *pauses)) {
	t.Helper()
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newSrv(t, nil, nil)
		p := &pauses{srv: s}
		p.bot = s.useBrain(s.bot("ada", domain.BotPermissions{}), brain, nil)
		for _, f := range []*fakeruntime.Factory{s.fake, s.other} {
			f.OnSummary = func(ctx context.Context, instructions string) (string, error) {
				p.asked = append(p.asked, instructions)
				return sum(ctx)
			}
		}
		test(p)
	})
}

func summary(context.Context) (string, error) { return "THE SUMMARY", nil }

func (p *pauses) chat(turns int) {
	p.t.Helper()
	for i := range turns {
		p.talk(p.bot, fmt.Sprintf("message %d", i))
	}
}

func (p *pauses) wait() {
	time.Sleep(pause)
	synctest.Wait()
}

func (p *pauses) handoff() *runtime.Handoff {
	prompts := p.other.Last().Prompts()
	return prompts[len(prompts)-1].Handoff
}

func (p *pauses) summaries() []string {
	var out []string
	for _, it := range p.items(p.bot) {
		if it.Kind == domain.KindCompaction {
			out = append(out, string(it.Status)+": "+domain.Deref(it.Text))
		}
	}
	return out
}

func TestPauseSumsUpALongChat(t *testing.T) {
	withPauses(t, paid, summary, func(p *pauses) {
		p.chat(16)
		p.wait()
		if got := p.summaries(); !slices.Equal(got, []string{"done: THE SUMMARY"}) || !p.other.Last().Closed() {
			t.Fatalf("%q, closed %v", got, p.other.Last().Closed())
		}
		p.chat(3)
		if h := p.handoff(); h != nil {
			t.Fatal("the same session gets a handover again")
		}
		first := p.other.Last().Prompts()[0].Handoff
		if first == nil || first.Summary != "THE SUMMARY" || first.Missing || len(first.Recent) != 30 {
			t.Fatalf("%+v", first)
		}
		p.wait()
		if len(p.asked) != 1 || len(p.summaries()) != 1 || !p.other.Last().Closed() {
			t.Errorf("asked %d times, %q", len(p.asked), p.summaries())
		}
	})
}

func TestPauseLeavesAShortChatAlone(t *testing.T) {
	withPauses(t, paid, summary, func(p *pauses) {
		p.chat(15)
		p.wait()
		if len(p.asked) != 0 || len(p.summaries()) != 0 || !p.other.Last().Closed() {
			t.Fatalf("asked %d times, %q", len(p.asked), p.summaries())
		}
		p.chat(1)
		if h := p.handoff(); h == nil || h.Missing || len(h.Recent) != 30 {
			t.Errorf("%+v", h)
		}
	})
}

func TestPauseSumsUpAFewMessagesWithLargeToolResults(t *testing.T) {
	for name, c := range map[string]struct{ tokens, asked int }{"small": {16_000, 0}, "large": {16_001, 1}} {
		t.Run(name, func(t *testing.T) {
			withPauses(t, paid, summary, func(p *pauses) {
				p.other.Tokens = c.tokens
				p.chat(2)
				p.wait()
				if len(p.asked) != c.asked || len(p.summaries()) != c.asked || !p.other.Last().Closed() {
					t.Errorf("asked %d times, %q", len(p.asked), p.summaries())
				}
			})
		})
	}
}

func TestPauseSumsUpAMessageThatIsCutInTheHandover(t *testing.T) {
	withPauses(t, paid, summary, func(p *pauses) {
		p.talk(p.bot, "read this: "+strings.Repeat("long ", 1000))
		p.wait()
		if len(p.asked) != 1 {
			t.Fatalf("asked %d times", len(p.asked))
		}
		p.chat(1)
		if h := p.handoff(); h.Missing || h.Summary != "THE SUMMARY" {
			t.Errorf("%+v", h)
		}
		p.wait()
		if len(p.asked) != 1 {
			t.Error("summed up again")
		}
	})
}

func TestPauseLeavesAgentsAlone(t *testing.T) {
	withPauses(t, domain.Brain{Kind: "acp", AgentID: "fake", Model: "m1"}, summary, func(p *pauses) {
		p.fake.Resume, p.fake.Tokens = false, 100_000
		p.chat(20)
		p.wait()
		if len(p.asked) != 0 || len(p.summaries()) != 0 || !p.fake.Last().Closed() {
			t.Fatalf("asked %d times, %q", len(p.asked), p.summaries())
		}
		p.chat(1)
		if h := p.lastPrompt().Handoff; h == nil || h.Missing || len(h.Recent) != 30 {
			t.Errorf("%+v", h)
		}
	})
}

func TestMessageDuringTheSummaryKeepsTheSession(t *testing.T) {
	stuck := func(ctx context.Context) (string, error) { <-ctx.Done(); return "", ctx.Err() }
	withPauses(t, paid, stuck, func(p *pauses) {
		p.chat(20)
		p.wait()
		if len(p.asked) != 1 || p.other.Last().Closed() {
			t.Fatalf("asked %d times, closed %v", len(p.asked), p.other.Last().Closed())
		}
		start := time.Now()
		p.talk(p.bot, "are you there?")
		if waited := time.Since(start); waited > time.Second {
			t.Errorf("the message waited %s", waited)
		}
		if got := p.lastAssistant(p.bot); !strings.Contains(got, "are you there?") {
			t.Errorf("answer %q", got)
		}
		if n := len(p.other.Runtimes()); n != 1 || p.handoff() != nil || len(p.summaries()) != 0 {
			t.Errorf("%d sessions, %q", n, p.summaries())
		}
	})
}

func TestFailedSummaryDoesNotKeepTheSessionOpen(t *testing.T) {
	for name, sum := range map[string]func(context.Context) (string, error){
		"an error": func(context.Context) (string, error) { return "half a summ", errors.New("quota") },
		"nothing":  func(context.Context) (string, error) { return " ", nil },
		"no end":   func(ctx context.Context) (string, error) { <-ctx.Done(); return "", ctx.Err() },
	} {
		t.Run(name, func(t *testing.T) {
			withPauses(t, paid, sum, func(p *pauses) {
				p.chat(16)
				p.wait()
				p.wait()
				if len(p.asked) != 1 || len(p.summaries()) != 0 || !p.other.Last().Closed() {
					t.Fatalf("asked %d times, %q, closed %v", len(p.asked), p.summaries(), p.other.Last().Closed())
				}
				p.chat(1)
				if h := p.handoff(); h == nil || !h.Missing || h.Summary != "" {
					t.Errorf("%+v", h)
				}
			})
		})
	}
}

func TestPauseAsksNothingOverTheSpendingLimit(t *testing.T) {
	withPauses(t, paid, summary, func(p *pauses) {
		p.chat(16)
		p.purse.over.Store(true)
		p.wait()
		if len(p.asked) != 0 || !p.other.Last().Closed() {
			t.Errorf("asked %d times", len(p.asked))
		}
	})
}

func TestShutdownAsksForNoSummaryAndTheBotHearsWhatIsMissing(t *testing.T) {
	t.Parallel()
	dir, asked := t.TempDir(), 0
	count := func(s *srv) {
		s.other.OnSummary = func(context.Context, string) (string, error) { asked++; return "S", nil }
	}
	s := startSrv(t, dir, nil, nil, count)
	b := s.useBrain(s.bot("ada", domain.BotPermissions{}), paid, nil)
	for i := range 16 {
		s.talk(b, fmt.Sprintf("message %d", i))
	}
	s.stop()
	if asked != 0 {
		t.Fatalf("asked %d times", asked)
	}
	s = startSrv(t, dir, nil, nil, count)
	t.Cleanup(s.stop)
	if text := s.eng.TranscriptSummary(s.ctx, b); !strings.Contains(text, runtime.OlderMissing) {
		t.Errorf("the transcript does not say it: %q", text)
	}
	s.talk(b, "hello again")
	h := s.other.Last().Prompts()[0].Handoff
	if h == nil || !h.Missing || len(h.Recent) != 30 || h.Recent[0].Text != "message 1" {
		t.Errorf("%+v", h)
	}
}

func TestOnlyTheChatIsSummedUpAtAPause(t *testing.T) {
	withPauses(t, paid, summary, func(p *pauses) {
		long := strings.Repeat("long ", 1000)
		p.other.Script = func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
			switch at := fakeruntime.SessionOf(r.Config()); {
			case at.TaskID() != "":
				return answer(r, long)
			case at.Kind == domain.SessionFront:
				return answer(r, "from the front")
			case strings.Contains(fakeruntime.PromptText(req), "work"):
				time.Sleep(20 * time.Minute)
			}
			return answer(r, "ok")
		}
		if _, err := p.eng.StartTasks(p.ctx, engine.TaskStart{OwnerID: p.bot.ID, Specs: prompts("look")}); err != nil {
			t.Fatal(err)
		}
		p.wait()
		if len(p.asked) != 0 {
			t.Fatalf("asked %d times after a task", len(p.asked))
		}
		p.say(p.bot, "work on it")
		time.Sleep(time.Minute)
		p.say(p.bot, "read "+long)
		time.Sleep(10 * time.Minute)
		if len(p.asked) != 0 || !slices.Contains(p.answers(p.bot), "from the front") {
			t.Fatalf("asked %d times after a front, answers %q", len(p.asked), p.answers(p.bot))
		}
		p.waitForLong("the work", func() bool { return p.idle(p.bot) })
		p.wait()
		if len(p.asked) != 1 || !strings.Contains(p.asked[0], "from the front") {
			t.Errorf("asked %.300q", p.asked)
		}
	})
}

func (p *pauses) waitForLong(what string, cond func() bool) {
	p.t.Helper()
	for range 60 {
		if cond() {
			return
		}
		time.Sleep(time.Minute)
	}
	p.t.Fatalf("timed out waiting for %s", what)
}

func TestSummaryOfARoutineRunIsNotThatOfTheChat(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	if err := e.store.UpdateBot(e.ctx, b.ID, func(x *domain.Bot) error { x.Brain = paid; return nil }); err != nil {
		t.Fatal(err)
	}
	e.other.Script = func(_ context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		if fakeruntime.SessionOf(r.Config()).RoutineID() != "" {
			r.Host().Emit(runtime.Compaction{Status: "started"})
			r.Host().Emit(runtime.Compaction{Status: "completed", Summary: "OF THE RUN"})
		}
		return answer(r, "ok")
	}
	e.start(b, domain.RoutineOptions{Beside: true})
	e.waitFor("the run", func() bool {
		return count(e.items(b), domain.KindTurnSummary) == 1 && count(e.items(b), domain.KindCompaction) == 1
	})
	e.talk(b, "hello")
	if h := e.other.Last().Prompts()[0].Handoff; h != nil && h.Summary != "" {
		t.Errorf("the chat got %q", h.Summary)
	}
}
