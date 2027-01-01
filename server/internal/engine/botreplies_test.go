package engine_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

var askedItemID = regexp.MustCompile(`Message from bot [^\]]*?, item ([0-9A-Za-z]+)\.`)

func askedItem(prompt string) string {
	if m := askedItemID.FindStringSubmatch(prompt); m != nil {
		return m[1]
	}
	return ""
}

func (e *env) rest() {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.ctx, 30*time.Second)
	defer cancel()
	if !e.eng.Quiet(ctx) {
		e.t.Fatal("the bots do not come to rest")
	}
}

func TestNormalTextInABotTurnStaysWithTheUser(t *testing.T) {
	t.Parallel()
	for _, expect := range []bool{true, false} {
		e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
			r.Say("for the user")
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "for the user"}, nil
		})
		a := e.bot("alice", domain.BotPermissions{MessageBots: true})
		b := e.bot("bob", domain.BotPermissions{MessageBots: true})
		if _, err := e.eng.SendBotMessage(e.ctx, a.ID, "bob", "what is the answer?", expect); err != nil {
			t.Fatal(err)
		}
		e.waitFor("bob answered", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
		e.rest()
		if n := count(e.items(a), domain.KindBotMessage); n != 1 || count(e.items(a), domain.KindTurnSummary) != 0 {
			t.Fatalf("expectReply %v: alice got %v", expect, kinds(e.items(a)))
		}
		if txt := e.lastAssistant(b); txt != "for the user" {
			t.Fatalf("expectReply %v: bob's chat shows %q", expect, txt)
		}
		var in domain.Item
		for _, it := range e.items(b) {
			if it.Kind == domain.KindBotMessage {
				in = it
			}
		}
		p := fakeruntime.PromptText(e.fake.Runtimes()[0].Prompts()[0])
		want := "No answer is expected"
		if expect {
			want = "They would like an answer"
		}
		if !strings.Contains(p, want) || !strings.Contains(p, "item "+in.ID+".") || !strings.Contains(p, `bot_message with answers: "`+in.ID+`" answers them`) || !strings.Contains(p, "your normal text goes to the user, not to @alice") {
			t.Fatalf("expectReply %v: header %q", expect, p)
		}
	}
}

func TestBotWithoutTheRightIsNotToldOfBotMessage(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	a := e.bot("alice", domain.BotPermissions{MessageBots: true})
	b := e.bot("bob", domain.BotPermissions{})
	if _, err := e.eng.SendBotMessage(e.ctx, a.ID, "bob", "hi", true); err != nil {
		t.Fatal(err)
	}
	e.waitFor("bob answered", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	p := fakeruntime.PromptText(e.fake.Runtimes()[0].Prompts()[0])
	if strings.Contains(p, "bot_message") || !strings.Contains(p, "You cannot write to other bots") {
		t.Fatalf("header %q", p)
	}
}

func TestTaskOnABotMessageSendsNothingByItself(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
	a, b := te.bot("ada", taskPerms), te.bot("bob", taskPerms)
	if _, err := te.eng.SendBotMessage(te.ctx, a.ID, b.ID, "split", true); err != nil {
		t.Fatal(err)
	}
	te.waitFor("running", func() bool { return te.crew.busy() == 1 && te.idle(b) })
	te.crew.open()
	te.waitFor("results", func() bool { return len(te.woken()) == 1 })
	te.settle()
	if n := count(te.items(a), domain.KindBotMessage); n != 1 || count(te.items(a), domain.KindTurnSummary) != 0 {
		t.Fatalf("ada got %v", kinds(te.items(a)))
	}
	var asked string
	for _, it := range te.items(b) {
		if it.Kind == domain.KindBotMessage {
			asked = it.ID
		}
	}
	if w := te.woken()[0]; !strings.Contains(w, "what the bot @ada asked you in item "+asked+".") || !strings.Contains(w, `bot_message with answers: "`+asked+`" answers @ada, your normal text goes to the user`) {
		t.Fatalf("results header %q", w)
	}
	if txt := te.lastAssistant(b); txt != "collected" {
		t.Fatalf("bob's chat shows %q", txt)
	}
}

func TestTelegramAnswerWaitsForTheTasks(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	src := &domain.MessageSource{Kind: domain.SourceTelegram, ChannelID: "c1", Ref: "42"}
	if _, err := te.eng.SendUserMessage(te.ctx, b.ID, engine.MessageInput{Text: "split", Source: src}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("running", func() bool { return te.crew.busy() == 1 && te.idle(b) })
	te.settle()
	if len(te.woken()) != 0 {
		t.Fatal("woken before the tasks ended")
	}
	te.crew.open()
	te.waitFor("results", func() bool { return len(te.woken()) == 1 })
	if w := te.woken()[0]; !strings.Contains(w, "asked on Telegram: your final answer in this turn is sent to that chat") {
		t.Fatalf("results header %q", w)
	}
	for _, it := range te.items(b) {
		if it.Kind == domain.KindTaskResults {
			var d domain.TaskResultsData
			_ = json.Unmarshal(it.Data, &d)
			if d.Source == nil || d.Source.Ref != "42" {
				t.Fatalf("results source %+v", d.Source)
			}
			return
		}
	}
	t.Fatal("no results item")
}

func TestHopLimitStopsAReplyLoop(t *testing.T) {
	t.Parallel()
	var eng *engine.Engine
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		full := fakeruntime.PromptText(req)
		var err error
		if id := askedItem(full); id != "" {
			_, err = eng.BotReply(ctx, r.Config().BotID, id, "pong")
		} else {
			_, err = eng.SendBotMessage(ctx, r.Config().BotID, "p2", "ping", true)
		}
		if err != nil {
			r.Say("stopped: " + err.Error())
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	eng = e.eng
	p1 := e.bot("p1", domain.BotPermissions{MessageBots: true})
	p2 := e.bot("p2", domain.BotPermissions{MessageBots: true})
	e.say(p1, "start")
	e.waitFor("loop ends", func() bool {
		return count(e.items(p1), domain.KindTurnSummary)+count(e.items(p2), domain.KindTurnSummary) >= 7 && e.idle(p1) && e.idle(p2)
	})
	e.rest()
	if total := count(e.items(p1), domain.KindTurnSummary) + count(e.items(p2), domain.KindTurnSummary); total != 7 {
		t.Fatalf("turns %d", total)
	}
	stopped := e.lastAssistant(p1) + e.lastAssistant(p2)
	if !strings.Contains(stopped, engine.ErrHopLimit.Error()) {
		t.Fatalf("last answers %q", stopped)
	}
}
