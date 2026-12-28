package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/threads"
)

func TestReplyAndReactionContext(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	other := e.bot("bob", domain.BotPermissions{})
	w := threads.New(e.store, e.bus)

	e.send(b, engine.MessageInput{Text: "What is the plan\nfor today?"})
	answer := e.last(b, domain.KindAssistantMessage)
	if answer.ID == "" {
		t.Fatal("no answer")
	}
	if _, err := w.React(e.ctx, answer.ID, threads.UserAuthor(), "👍", true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := w.React(e.ctx, answer.ID, threads.BotAuthor(b), "👀", true, true); err != nil {
		t.Fatal(err)
	}

	it, req := e.send(b, engine.MessageInput{Text: "Do the first point.", ReplyTo: answer.ID})
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	if d.ReplyTo == nil || d.ReplyTo.ItemID != answer.ID || d.ReplyTo.Seq != answer.Seq ||
		d.ReplyTo.Author.Type != domain.AuthorBot || strings.Contains(d.ReplyTo.Excerpt, "\n") ||
		!strings.HasPrefix(d.ReplyTo.Excerpt, "echo: [") {
		t.Fatalf("replyTo %+v", d.ReplyTo)
	}
	if domain.Deref(it.Text) != "Do the first point." {
		t.Fatalf("text changed: %q", domain.Deref(it.Text))
	}
	text := fakeruntime.PromptText(req)
	if !strings.Contains(text, "[The user reacted to your messages: 👍 to \"echo: [") || strings.Contains(text, "👀") {
		t.Fatalf("reaction line:\n%s", text)
	}
	replyLine := `[The user replies to your message (#` + fmt.Sprint(answer.Seq) + `): "echo: [`
	if !strings.Contains(text, replyLine) || !strings.HasSuffix(text, "\"]\n\nDo the first point.") {
		t.Fatalf("reply line:\n%s", text)
	}
	if strings.Index(text, "reacted") > strings.Index(text, "replies") {
		t.Fatalf("order:\n%s", text)
	}

	_, req = e.send(b, engine.MessageInput{Text: "Thanks."})
	if text := fakeruntime.PromptText(req); strings.Contains(text, "reacted") || strings.Contains(text, "replies to") {
		t.Fatalf("second turn:\n%s", text)
	}
	if _, err := w.React(e.ctx, it.ID, threads.UserAuthor(), "😂", true, false); err != nil {
		t.Fatal(err)
	}
	_, req = e.send(b, engine.MessageInput{Text: "Next."})
	if text := fakeruntime.PromptText(req); strings.Contains(text, "reacted") {
		t.Fatalf("reaction on a user message reported:\n%s", text)
	}

	_, req = e.send(b, engine.MessageInput{Text: "Again.", ReplyTo: it.ID})
	if text := fakeruntime.PromptText(req); !strings.Contains(text, `[The user replies to the user's own earlier message (#`+fmt.Sprint(it.Seq)+`): "Do the first point."]`) {
		t.Fatalf("own reply:\n%s", text)
	}

	part := "first line\n" + strings.Repeat("x", 300)
	it, req = e.send(b, engine.MessageInput{Text: "This.", ReplyTo: answer.ID, ReplyQuote: "  " + part + "\n"})
	d = domain.UserMessageData{}
	_ = json.Unmarshal(it.Data, &d)
	if d.ReplyTo == nil || d.ReplyTo.Quote != part || !strings.HasPrefix(d.ReplyTo.Excerpt, "first line xxx") {
		t.Fatalf("part %+v", d.ReplyTo)
	}
	if text := fakeruntime.PromptText(req); !strings.Contains(text, "[The user replies to this part of your message (#"+fmt.Sprint(answer.Seq)+"): "+strconv.Quote(part)+"]") {
		t.Fatalf("part line:\n%s", text)
	}

	n := len(e.items(b))
	e.send(other, engine.MessageInput{Text: "hi"})
	otherMsg := e.last(other, domain.KindUserMessage)
	for _, id := range []string{"nope", otherMsg.ID, e.last(b, domain.KindTurnSummary).ID} {
		if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "x", ReplyTo: id}); !errors.Is(err, engine.ErrBadReply) {
			t.Fatalf("reply to %s: %v", id, err)
		}
	}
	if len(e.items(b)) != n {
		t.Fatal("a refused reply was stored")
	}
}

func TestReplyToToolCallNeedsQuote(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	call := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindToolCall, Author: threads.BotAuthor(b), Status: domain.ItemDone,
		Text: domain.Ptr("Notify user"), Data: domain.MustJSON(domain.ToolCallData{Title: "Notify user"})}
	if err := threads.New(e.store, e.bus).Create(e.ctx, &call); err != nil {
		t.Fatal(err)
	}
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "x", ReplyTo: call.ID}); !errors.Is(err, engine.ErrBadReply) {
		t.Fatalf("a bare tool call was quoted: %v", err)
	}
	_, req := e.send(b, engine.MessageInput{Text: "Order more", ReplyTo: call.ID, ReplyQuote: "The disk is full"})
	if text := fakeruntime.PromptText(req); !strings.Contains(text, "The disk is full") {
		t.Fatalf("prompt:\n%s", text)
	}
	card := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindTasks, Author: threads.BotAuthor(b), Status: domain.ItemDone}
	if err := threads.New(e.store, e.bus).Create(e.ctx, &card); err != nil {
		t.Fatal(err)
	}
	_, req = e.send(b, engine.MessageInput{Text: "Order more", ReplyTo: card.ID, ReplyQuote: "The scan is ready"})
	if text := fakeruntime.PromptText(req); !strings.Contains(text, "The scan is ready") {
		t.Fatalf("prompt:\n%s", text)
	}
}

func TestReactionsAreToldAgainWhenTheBrainDidNotGetThem(t *testing.T) {
	t.Parallel()
	release := make(chan struct{}, 4)
	var fail atomic.Bool
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if fail.Load() {
			return runtime.TurnResult{}, errors.New("boom")
		}
		return fakeruntime.Gate(release)(ctx, r, req)
	})
	e.fake.Steerable, e.fake.SteerTooLate = true, true
	b := e.bot("ada", domain.BotPermissions{})
	react := func(emoji string) {
		t.Helper()
		answer := e.last(b, domain.KindAssistantMessage)
		if _, err := threads.New(e.store, e.bus).React(e.ctx, answer.ID, threads.UserAuthor(), emoji, true, false); err != nil {
			t.Fatal(err)
		}
	}
	release <- struct{}{}
	e.talk(b, "hello")

	e.say(b, "task")
	e.waitFor("the task", func() bool { return e.eng.StatusOf(b).CanSteer && len(e.promptTexts()) == 2 })
	react("👍")
	late := e.say(b, "and this")
	if _, out, err := e.eng.SteerQueued(e.ctx, domain.ChatSession(b.ID), late.ID); err != nil || out != engine.SteerNext {
		t.Fatalf("steer: %v %v", out, err)
	}
	release <- struct{}{}
	release <- struct{}{}
	e.waitFor("the next turn", func() bool { return len(e.promptTexts()) == 3 && e.idle(b) })
	if p := e.promptTexts()[2]; !strings.Contains(p, "The user reacted to your messages: 👍") {
		t.Errorf("after a steer that came too late:\n%s", p)
	}

	react("🎉")
	fail.Store(true)
	e.say(b, "go on")
	e.waitFor("the error", func() bool { return count(e.items(b), domain.KindError) == 1 })
	fail.Store(false)
	release <- struct{}{}
	e.talk(b, "once more")
	if p := fakeruntime.PromptText(e.lastPrompt()); !strings.Contains(p, "🎉") {
		t.Errorf("after a turn that failed:\n%s", p)
	}
}

func TestReactionsBeforeTheStoredBareTimeAreNotToldAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	e.send(b, engine.MessageInput{Text: "hi"})
	if _, err := threads.New(e.store, e.bus).React(e.ctx, e.last(b, domain.KindAssistantMessage).ID, threads.UserAuthor(), "👍", true, false); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetSetting(e.ctx, "reactions_seen:"+domain.ChatSession(b.ID).String(), "2999-01-02T03:04:05.123456789Z"); err != nil {
		t.Fatal(err)
	}
	if _, req := e.send(b, engine.MessageInput{Text: "next"}); strings.Contains(fakeruntime.PromptText(req), "reacted") {
		t.Fatalf("prompt:\n%s", fakeruntime.PromptText(req))
	}
}
