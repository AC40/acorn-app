package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/memory"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/threads"
)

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

func (e *env) queue(b domain.Bot, text string) domain.Item {
	e.t.Helper()
	it, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: text})
	if err != nil {
		e.t.Fatal(err)
	}
	return it
}

func userData(it domain.Item) domain.UserMessageData {
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	return d
}

func TestEditQueuedMessage(t *testing.T) {
	release := make(chan struct{}, 4)
	e := newEnv(t, fakeruntime.Gate(release))
	b := e.bot("eda", domain.BotPermissions{})
	e.queue(b, "first")
	e.waitFor("running", func() bool { return e.eng.CurrentTurn(b.ID) != "" })
	second := e.queue(b, "secnod")
	quoted := e.queue(b, "third")
	if err := e.eng.RemoveQueued(e.ctx, b.ID, quoted.ID); err != nil {
		t.Fatal(err)
	}
	sub, _, _, _ := e.bus.Subscribe(0, 64)

	it, err := e.eng.EditQueued(e.ctx, b.ID, second.ID, engine.MessageInput{Text: "second, fixed"})
	if err != nil {
		t.Fatal(err)
	}
	if domain.Deref(it.Text) != "second, fixed" || it.Status != domain.ItemQueued || userData(it).Edited == nil {
		t.Fatalf("edited item: %+v", it)
	}
	// Clients hear of it.
	select {
	case ev := <-sub.C:
		if ev.Type != events.TypeItemUpdated || !strings.Contains(string(ev.Data), "second, fixed") {
			t.Fatalf("event %s %s", ev.Type, ev.Data)
		}
	case <-time.After(time.Second):
		t.Fatal("no item.updated")
	}
	// Empty edits and replies to itself are refused.
	if _, err := e.eng.EditQueued(e.ctx, b.ID, second.ID, engine.MessageInput{Text: " "}); err == nil {
		t.Fatal("empty edit accepted")
	}
	if _, err := e.eng.EditQueued(e.ctx, b.ID, second.ID, engine.MessageInput{Text: "x", ReplyTo: second.ID}); !errors.Is(err, engine.ErrBadReply) {
		t.Fatalf("self reply: %v", err)
	}

	release <- struct{}{}
	e.waitFor("second turn", func() bool { return len(e.promptTexts()) == 2 })
	if got := e.promptTexts()[1]; !strings.Contains(got, "second, fixed") || strings.Contains(got, "secnod") {
		t.Fatalf("the brain got %q", got)
	}
	// Its turn started: too late now.
	if _, err := e.eng.EditQueued(e.ctx, b.ID, second.ID, engine.MessageInput{Text: "again"}); !errors.Is(err, engine.ErrNotQueued) {
		t.Fatalf("edit after start: %v", err)
	}
	release <- struct{}{}
	e.waitFor("idle", func() bool { return e.idle(b) })
}

// An edit that races with the start of the message's turn either reaches
// the brain or is refused; it never lands after the start.
func TestEditRacesWithTurnStart(t *testing.T) {
	for round := 0; round < 20; round++ {
		release := make(chan struct{}, 4)
		e := newEnv(t, fakeruntime.Gate(release))
		b := e.bot("race", domain.BotPermissions{})
		e.queue(b, "first")
		e.waitFor("running", func() bool { return e.eng.CurrentTurn(b.ID) != "" })
		second := e.queue(b, "original")
		edited := make(chan error, 1)
		go func() {
			_, err := e.eng.EditQueued(e.ctx, b.ID, second.ID, engine.MessageInput{Text: "edited"})
			edited <- err
		}()
		release <- struct{}{}
		err := <-edited
		e.waitFor("second turn", func() bool { return len(e.promptTexts()) == 2 })
		got := e.promptTexts()[1]
		switch {
		case err == nil && !strings.Contains(got, "edited"):
			t.Fatalf("round %d: edit accepted but the brain got %q", round, got)
		case errors.Is(err, engine.ErrNotQueued) && !strings.Contains(got, "original"):
			t.Fatalf("round %d: edit refused but the brain got %q", round, got)
		case err != nil && !errors.Is(err, engine.ErrNotQueued):
			t.Fatalf("round %d: %v", round, err)
		}
		it, _ := e.store.Item(e.ctx, second.ID)
		if it.Status != domain.ItemDone {
			t.Fatalf("round %d: status %s after the start", round, it.Status)
		}
		release <- struct{}{}
		e.waitFor("idle", func() bool { return e.idle(b) })
	}
}

func TestSendNowStopsTurnAndGoesFirst(t *testing.T) {
	release := make(chan struct{}, 4)
	e := newEnv(t, fakeruntime.Gate(release))
	b := e.bot("now", domain.BotPermissions{})
	e.queue(b, "long task")
	e.waitFor("running", func() bool { return e.eng.CurrentTurn(b.ID) != "" })
	e.queue(b, "B")
	c := e.queue(b, "C")
	stopped, err := e.eng.SendQueuedNow(e.ctx, b.ID, c.ID)
	if err != nil || !stopped {
		t.Fatalf("send now: %v %v", stopped, err)
	}
	e.waitFor("C runs", func() bool { return len(e.promptTexts()) == 2 })
	if got := e.promptTexts()[1]; !strings.HasSuffix(got, "C") {
		t.Fatalf("second prompt %q", got)
	}
	release <- struct{}{}
	e.waitFor("B runs", func() bool { return len(e.promptTexts()) == 3 })
	if got := e.promptTexts()[2]; !strings.HasSuffix(got, "B") {
		t.Fatalf("third prompt %q", got)
	}
	release <- struct{}{}
	e.waitFor("idle", func() bool { return e.idle(b) })
	// The first turn was stopped, as with Stop.
	if count(e.items(b), domain.KindSystem) == 0 {
		t.Fatal("no Stopped note")
	}
	if _, err := e.eng.SendQueuedNow(e.ctx, b.ID, c.ID); !errors.Is(err, engine.ErrNotQueued) {
		t.Fatalf("send now of a done message: %v", err)
	}
}

func TestReorderQueue(t *testing.T) {
	release := make(chan struct{}, 8)
	e := newEnv(t, fakeruntime.Gate(release))
	b := e.bot("ord", domain.BotPermissions{})
	e.queue(b, "first")
	e.waitFor("running", func() bool { return e.eng.CurrentTurn(b.ID) != "" })
	x, y, z := e.queue(b, "X"), e.queue(b, "Y"), e.queue(b, "Z")
	if q := e.eng.StatusOf(b).Queue; !slices.Equal(q, []string{x.ID, y.ID, z.ID}) {
		t.Fatalf("queue %v", q)
	}
	sub, _, _, _ := e.bus.Subscribe(0, 64)
	q, err := e.eng.ReorderQueue(e.ctx, b.ID, []string{z.ID, "nope", x.ID})
	if err != nil || !slices.Equal(q, []string{z.ID, x.ID, y.ID}) {
		t.Fatalf("reorder: %v %v", q, err)
	}
	// bot.status carries the new order.
	deadline := time.After(time.Second)
	for found := false; !found; {
		select {
		case ev := <-sub.C:
			if ev.Type == events.TypeBotStatus {
				var st struct {
					Status domain.BotStatus `json:"status"`
				}
				_ = json.Unmarshal(ev.Data, &st)
				found = slices.Equal(st.Status.Queue, q)
			}
		case <-deadline:
			t.Fatal("no bot.status with the new queue")
		}
	}
	for i := 0; i < 4; i++ {
		release <- struct{}{}
	}
	e.waitFor("all ran", func() bool { return len(e.promptTexts()) == 4 && e.idle(b) })
	got := e.promptTexts()
	var tails []string
	for _, p := range got[1:] {
		tails = append(tails, p[len(p)-1:])
	}
	if strings.Join(tails, "") != "ZXY" {
		t.Fatalf("ran in order %v", tails)
	}
}

func TestWaitingMessageMovesToItsTurn(t *testing.T) {
	release := make(chan struct{}, 4)
	e := newEnv(t, fakeruntime.Gate(release))
	b := e.bot("mov", domain.BotPermissions{})
	e.queue(b, "first")
	e.waitFor("running", func() bool { return e.eng.CurrentTurn(b.ID) != "" })
	second := e.queue(b, "second")
	release <- struct{}{}
	e.waitFor("second turn", func() bool { return len(e.promptTexts()) == 2 })
	it, _ := e.store.Item(e.ctx, second.ID)
	if it.Seq <= second.Seq {
		t.Fatalf("seq %d, was %d", it.Seq, second.Seq)
	}
	// Everything of the first turn comes before it.
	for _, other := range e.items(b) {
		if other.TurnID != nil && *other.TurnID != domain.Deref(it.TurnID) && other.Seq > it.Seq {
			t.Fatalf("%s of the first turn after the message", other.Kind)
		}
	}
	release <- struct{}{}
	e.waitFor("idle", func() bool { return e.idle(b) })
}

// The turn ends before the agent answers that it has the message: what waits
// behind the message runs all the same.
func TestSteerAnsweredAfterTheTurn(t *testing.T) {
	e := newEnv(t, fakeruntime.WaitForSteer)
	e.fake.Steerable, e.fake.SteerAnswer = true, 300*time.Millisecond
	b := e.bot("ste", domain.BotPermissions{})
	e.queue(b, "task")
	e.waitFor("prompt started", func() bool { return e.eng.StatusOf(b).CanSteer && len(e.promptTexts()) == 1 })
	msg := e.queue(b, "use blue")
	e.queue(b, "and then this")
	if _, outcome, err := e.eng.SteerQueued(e.ctx, b.ID, msg.ID); err != nil || outcome != engine.SteerSteered {
		t.Fatalf("steer: %v %v", outcome, err)
	}
	e.waitFor("next turn", func() bool { return len(e.promptTexts()) == 2 })
	if p := e.promptTexts()[1]; !strings.Contains(p, "and then this") || strings.Contains(p, "use blue") {
		t.Fatalf("prompt %q", p)
	}
	e.eng.Cancel(e.ctx, b.ID)
}

func TestSteerIntoRunningTurn(t *testing.T) {
	e := newEnv(t, fakeruntime.WaitForSteer)
	e.fake.Steerable = true
	b := e.bot("ste", domain.BotPermissions{})
	e.queue(b, "task")
	e.waitFor("running with a brain", func() bool { return e.eng.StatusOf(b).CanSteer })
	// The brain has the prompt: before that, a steer comes too early and
	// the message runs next instead.
	e.waitFor("prompt started", func() bool { return len(e.promptTexts()) == 1 })
	e.waitFor("first words", func() bool { return count(e.items(b), domain.KindAssistantMessage) == 1 })
	turn := e.eng.CurrentTurn(b.ID)
	msg := e.queue(b, "use blue")
	it, outcome, err := e.eng.SteerQueued(e.ctx, b.ID, msg.ID)
	if err != nil || outcome != engine.SteerSteered {
		t.Fatalf("steer: %v %v", outcome, err)
	}
	if it.Status != domain.ItemDone || domain.Deref(it.TurnID) != turn || !userData(it).Steered {
		t.Fatalf("steered item %+v", it)
	}
	e.waitFor("idle", func() bool { return e.idle(b) })
	// One turn only; the brain got the message with the steering note.
	if n := len(e.promptTexts()); n != 1 {
		t.Fatalf("%d prompts", n)
	}
	steered := e.fake.Last().Steered()
	if len(steered) != 1 {
		t.Fatalf("steered %d", len(steered))
	}
	text := fakeruntime.PromptText(runtime.PromptRequest{Content: steered[0]})
	if !strings.Contains(text, "while you were working") || !strings.HasSuffix(text, "use blue") {
		t.Fatalf("steer text %q", text)
	}
	// It shows after what the bot had written, and the answer after it.
	items := e.items(b)
	var working, answer, user int64
	for _, x := range items {
		switch {
		case x.ID == msg.ID:
			user = x.Seq
		case x.Kind == domain.KindAssistantMessage && strings.HasPrefix(domain.Deref(x.Text), "working"):
			working = x.Seq
		case x.Kind == domain.KindAssistantMessage && strings.Contains(domain.Deref(x.Text), "steered"):
			answer = x.Seq
		}
	}
	if !(working < user && user < answer) {
		t.Fatalf("order working=%d user=%d answer=%d", working, user, answer)
	}
	if _, _, err := e.eng.SteerQueued(e.ctx, b.ID, msg.ID); !errors.Is(err, engine.ErrNotQueued) {
		t.Fatalf("steer twice: %v", err)
	}
}

func TestSteerRefusedWhenBrainCannot(t *testing.T) {
	e := newEnv(t, fakeruntime.WaitForCancel)
	b := e.bot("nos", domain.BotPermissions{})
	e.queue(b, "task")
	e.waitFor("running", func() bool { return e.eng.CurrentTurn(b.ID) != "" && len(e.promptTexts()) == 1 })
	if e.eng.StatusOf(b).CanSteer {
		t.Fatal("canSteer for a brain without steering")
	}
	msg := e.queue(b, "hello")
	if _, _, err := e.eng.SteerQueued(e.ctx, b.ID, msg.ID); !errors.Is(err, engine.ErrCannotSteer) {
		t.Fatalf("steer: %v", err)
	}
	// Still waiting, still editable.
	if _, err := e.eng.EditQueued(e.ctx, b.ID, msg.ID, engine.MessageInput{Text: "hello!"}); err != nil {
		t.Fatal(err)
	}
	e.eng.Cancel(e.ctx, b.ID)
}

// A steer that comes when the turn has just ended runs as the next turn.
func TestSteerAfterTurnEndedRunsNext(t *testing.T) {
	release := make(chan struct{}, 4)
	// Like Gate, but a stopped turn also waits for release: the test steers
	// while the turn is still stopping.
	slowStop := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		select {
		case <-release:
			return fakeruntime.Echo(ctx, r, req)
		case <-r.CancelCh():
			<-release
			return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
		}
	}
	e := newEnv(t, slowStop)
	e.fake.Steerable, e.fake.SteerTooLate = true, true
	b := e.bot("lat", domain.BotPermissions{})
	e.queue(b, "task")
	e.waitFor("running", func() bool { return e.eng.StatusOf(b).CanSteer })
	y, z := e.queue(b, "Y"), e.queue(b, "Z")
	it, outcome, err := e.eng.SteerQueued(e.ctx, b.ID, z.ID)
	if err != nil || outcome != engine.SteerNext || it.Status != domain.ItemQueued {
		t.Fatalf("steer: %v %v %s", outcome, err, it.Status)
	}
	if q := e.eng.StatusOf(b).Queue; !slices.Equal(q, []string{z.ID, y.ID}) {
		t.Fatalf("queue %v", q)
	}
	// While stopping, a steer also makes it the next turn.
	e.eng.Cancel(e.ctx, b.ID)
	if _, outcome, err := e.eng.SteerQueued(e.ctx, b.ID, y.ID); err != nil || outcome != engine.SteerNext {
		t.Fatalf("steer while stopping: %v %v", outcome, err)
	}
	for i := 0; i < 3; i++ {
		release <- struct{}{}
	}
	e.waitFor("all ran", func() bool { return len(e.promptTexts()) == 3 && e.idle(b) })
	got := e.promptTexts()
	if len(got) != 3 || !strings.HasSuffix(got[1], "Y") || !strings.HasSuffix(got[2], "Z") {
		t.Fatalf("prompts %q", got)
	}
}

func TestRestartKeepsQueueOrder(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, _ := store.Open(ctx, filepath.Join(dir, "a.db"), store.NewDevSealer())
	defer st.Close()
	now := domain.Now()
	b := domain.Bot{ID: domain.NewID(), Handle: "hal", Name: "Hal", ThreadID: domain.NewID(),
		Brain: domain.Brain{Kind: "acp", AgentID: "fake"}, CreatedAt: now, UpdatedAt: now}
	st.CreateBot(ctx, b)
	var ids []string
	for _, txt := range []string{"one", "two", "three"} {
		txt := txt
		it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindUserMessage, Author: threads.UserAuthor(), Status: domain.ItemQueued,
			Text: &txt, Data: json.RawMessage(`{"attachments":[],"voice":false}`)}
		st.CreateItem(ctx, &it)
		ids = append(ids, it.ID)
	}
	order, _ := json.Marshal([]string{ids[2], ids[0], ids[1]})
	st.SetSetting(ctx, "queue_order:"+b.ID, string(order))

	bus := events.NewBus(100)
	w := threads.New(st, bus)
	f := &fakeruntime.Factory{}
	eng := engine.New(engine.Deps{Store: st, Bus: bus, Writer: w, Approvals: approvals.New(st, bus, w, nil),
		Memory: memory.New(st), Files: files.New(dir)}, engine.Config{BaseURL: "http://x"})
	eng.Register(f)
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r := f.Last(); r != nil && len(r.Prompts()) == 3 {
			var tails []string
			for _, p := range r.Prompts() {
				text := fakeruntime.PromptText(p)
				tails = append(tails, text[strings.LastIndex(text, "\n")+1:])
			}
			if strings.Join(tails, ",") != "three,one,two" {
				t.Fatalf("order %v", tails)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("queued messages did not run")
}
