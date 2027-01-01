package engine_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/memory"
	"acorn/internal/runtime"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

func TestTurnProducesItemsAndConfig(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	if err := usertz.Set(e.ctx, e.store, "UTC"); err != nil {
		t.Fatal(err)
	}
	b := e.bot("ada", domain.BotPermissions{})
	sub, _, _, _ := e.bus.Subscribe(0, 4096)
	defer sub.Close()
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "hello there"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	items := e.items(b)
	if got := strings.Join(kinds(items), ","); got != "user_message,assistant_message,turn_summary" {
		t.Fatalf("kinds %s", got)
	}
	if items[0].Status != domain.ItemDone || items[0].TurnID == nil {
		t.Fatalf("user item %+v", items[0])
	}
	if txt := domain.Deref(items[1].Text); !strings.HasPrefix(txt, "echo: [") || !strings.HasSuffix(txt, " UTC]\n\nhello there") || items[1].Status != domain.ItemDone {
		t.Fatalf("assistant %q %s", txt, items[1].Status)
	}
	cfg := e.fake.Last().Config()
	if cfg.MCPServers[0].Name != "acorn" || !strings.HasSuffix(cfg.MCPServers[0].URL, "/mcp/bots/"+b.ID) ||
		!strings.HasPrefix(cfg.MCPServers[0].Headers["Authorization"], "Bearer acb_") {
		t.Fatalf("mcp %+v", cfg.MCPServers)
	}
	if !strings.Contains(cfg.SystemPrompt, "@ada") || !strings.HasSuffix(cfg.WorkDir, filepath.Join("bots", "ada", "home")) ||
		cfg.Env["HOME"] != cfg.WorkDir {
		t.Fatalf("config %+v", cfg)
	}
	if p := e.fake.Last().Prompts(); len(p) != 1 || p[0].Handoff != nil {
		t.Fatalf("prompts %+v", p)
	}
	seen := map[string]bool{}
	timeout := time.After(time.Second)
	for !seen[events.TypeTurnCompleted] {
		select {
		case ev := <-sub.C:
			seen[ev.Type] = true
		case <-timeout:
			t.Fatalf("events seen %v", seen)
		}
	}
	for _, typ := range []string{events.TypeItemCreated, events.TypeItemDelta, events.TypeItemUpdated, events.TypeTurnStarted, events.TypeBotStatus} {
		if !seen[typ] {
			t.Errorf("missing event %s", typ)
		}
	}
}

func TestQueueRemoveAndCancel(t *testing.T) {
	t.Parallel()
	e := newEnv(t, fakeruntime.WaitForCancel)
	b := e.bot("bea", domain.BotPermissions{})
	first, _ := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "long task"})
	e.waitFor("running", func() bool { return e.eng.CurrentTurn(domain.ChatSession(b.ID)) != "" && len(e.promptTexts()) == 1 })
	second, _ := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "second"})
	third, _ := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "third"})
	if st := e.eng.StatusOf(b); st.QueueLength != 2 {
		t.Fatalf("queue %d", st.QueueLength)
	}
	if it, _ := e.store.Item(e.ctx, second.ID); it.Status != domain.ItemQueued {
		t.Fatalf("second status %s", it.Status)
	}
	if err := e.eng.RemoveQueued(e.ctx, domain.ChatSession(b.ID), second.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.RemoveQueued(e.ctx, domain.ChatSession(b.ID), first.ID); err != engine.ErrNotQueued {
		t.Fatalf("removing running message: %v", err)
	}
	if it, _ := e.store.Item(e.ctx, second.ID); it.Status != domain.ItemCancelled {
		t.Fatalf("removed status %s", it.Status)
	}
	if !e.eng.Cancel(e.ctx, b.ID) {
		t.Fatal("cancel returned false")
	}
	e.waitFor("third running", func() bool {
		it, _ := e.store.Item(e.ctx, third.ID)
		return it.Status == domain.ItemDone && e.eng.CurrentTurn(domain.ChatSession(b.ID)) != "" && count(e.items(b), domain.KindAssistantMessage) == 2
	})
	e.eng.Cancel(e.ctx, b.ID)
	e.waitFor("idle", func() bool { return e.idle(b) })
	items := e.items(b)
	var assistantCancelled, stopped int
	for _, it := range items {
		if it.Kind == domain.KindAssistantMessage && it.Status == domain.ItemCancelled {
			assistantCancelled++
		}
		if it.Kind == domain.KindSystem && domain.Deref(it.Text) == "Stopped." {
			stopped++
		}
	}
	if assistantCancelled != 2 || stopped != 2 {
		t.Fatalf("cancelled %d stopped %d: %v", assistantCancelled, stopped, kinds(items))
	}
	if n := len(e.fake.Last().Prompts()); n != 2 {
		t.Fatalf("prompts %d (removed message must not run)", n)
	}
}

func TestBrainSwitchHandoff(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("cy", domain.BotPermissions{})
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "remember the blue door"})
	e.waitFor("turn 1", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	old := e.fake.Last()

	if _, err := e.eng.SwitchBrain(e.ctx, b.ID, domain.Brain{Kind: "nope"}); err != engine.ErrNoRuntime {
		t.Fatalf("unsupported brain: %v", err)
	}
	if _, err := e.eng.SwitchBrain(e.ctx, b.ID, domain.Brain{Kind: "api", Provider: "other", Model: "x"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("handoff item", func() bool { return count(e.items(b), domain.KindHandoff) == 1 })
	items := e.items(b)
	var comp, hand domain.Item
	for _, it := range items {
		switch it.Kind {
		case domain.KindCompaction:
			comp = it
		case domain.KindHandoff:
			hand = it
		}
	}
	if domain.Deref(comp.Text) != "SUMMARY FROM OLD BRAIN" {
		t.Fatalf("compaction %q", domain.Deref(comp.Text))
	}
	var hd domain.HandoffData
	json.Unmarshal(hand.Data, &hd)
	if hd.Mode != domain.HandoffSummary || hd.FromBrain.AgentID != "fake" || hd.ToBrain.Provider != "other" {
		t.Fatalf("handoff %+v", hd)
	}
	e.waitFor("old closed", old.Closed)

	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "what door?"})
	e.waitFor("turn 2", func() bool { return count(e.items(b), domain.KindTurnSummary) == 2 })
	nr := e.other.Last()
	p := nr.Prompts()
	if len(p) != 1 || p[0].Handoff == nil {
		t.Fatalf("new brain prompt %+v", p)
	}
	h := p[0].Handoff
	if h.Summary != "SUMMARY FROM OLD BRAIN" {
		t.Fatalf("handoff summary %q", h.Summary)
	}
	for _, r := range h.Recent {
		if strings.Contains(r.Text, "what door") {
			t.Fatal("current message in handoff")
		}
	}

	e.other.SetModelOK = true
	if _, err := e.eng.SwitchBrain(e.ctx, b.ID, domain.Brain{Kind: "api", Provider: "other", Model: "y"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("native handoff", func() bool { return count(e.items(b), domain.KindHandoff) == 2 })
	if count(e.items(b), domain.KindCompaction) != 1 {
		t.Fatal("native switch wrote a compaction")
	}
}

func TestBrainSwitchThatCannotKeepTheSummaryIsTakenBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("cy", domain.BotPermissions{})
	e.talk(b, "remember the blue door")
	old := e.fake.Last()
	e.inStore("CREATE TRIGGER refuse BEFORE INSERT ON items WHEN NEW.kind = 'compaction' BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	if _, err := e.eng.SwitchBrain(e.ctx, b.ID, domain.Brain{Kind: "api", Provider: "other"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("a word about it", func() bool { return count(e.items(b), domain.KindSystem) == 1 })
	if now, err := e.store.Bot(e.ctx, b.ID); err != nil || now.Brain.AgentID != "fake" {
		t.Fatalf("the bot runs on %+v (%v)", now.Brain, err)
	}
	e.talk(b, "what door?")
	if e.other.Last() != nil || e.fake.Last() != old || old.Closed() || len(old.Prompts()) != 2 {
		t.Fatal("the session that knows the door is gone")
	}
	if count(e.items(b), domain.KindHandoff) != 0 {
		t.Fatal("the chat shows a switch")
	}
}

func TestTranscriptFallback(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.fake.SummaryText = ""
	b := e.bot("dee", domain.BotPermissions{})
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "the code is 4711"})
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	e.eng.SwitchBrain(e.ctx, b.ID, domain.Brain{Kind: "api", Provider: "other"})
	e.waitFor("compaction", func() bool { return count(e.items(b), domain.KindCompaction) == 1 })
	for _, it := range e.items(b) {
		if it.Kind == domain.KindCompaction && !strings.Contains(domain.Deref(it.Text), "4711") {
			t.Fatalf("transcript summary %q", domain.Deref(it.Text))
		}
		if it.Kind == domain.KindHandoff {
			var hd domain.HandoffData
			json.Unmarshal(it.Data, &hd)
			if hd.Mode != domain.HandoffTranscript {
				t.Fatalf("mode %s", hd.Mode)
			}
		}
	}
}

func botScript(eng **engine.Engine) fakeruntime.Script {
	return func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		full := fakeruntime.PromptText(req)
		text := full
		if _, after, ok := strings.Cut(full, "]\n\n"); ok {
			text = after
		}
		if strings.HasPrefix(text, "ask:") {
			parts := strings.SplitN(text, ":", 3)
			if _, err := (*eng).SendBotMessage(ctx, r.Config().BotID, parts[1], parts[2], true); err != nil {
				r.Say("error: " + err.Error())
				return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
			}
			r.Say("asked")
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "asked"}, nil
		}
		if id := askedItem(full); id != "" && strings.Contains(full, "would like an answer") {
			if _, err := (*eng).BotReply(ctx, r.Config().BotID, id, "the answer is 42"); err != nil {
				r.Say("error: " + err.Error())
				return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
			}
			r.Say("I told alice")
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "I told alice"}, nil
		}
		return fakeruntime.Echo(ctx, r, req)
	}
}

func TestBotToBotReplyRouting(t *testing.T) {
	t.Parallel()
	var engPtr *engine.Engine
	e := newEnv(t, botScript(&engPtr))
	engPtr = e.eng
	a := e.bot("alice", domain.BotPermissions{MessageBots: true})
	b := e.bot("bob", domain.BotPermissions{MessageBots: true})
	e.eng.SendUserMessage(e.ctx, a.ID, engine.MessageInput{Text: "ask:bob:what is the answer?"})

	e.waitFor("alice got reply turn", func() bool { return count(e.items(a), domain.KindTurnSummary) == 2 })
	e.waitFor("all idle", func() bool { return e.idle(a) && e.idle(b) })
	var aOut, aIn domain.Item
	for _, it := range e.items(a) {
		if it.Kind != domain.KindBotMessage {
			continue
		}
		var d domain.BotMessageData
		json.Unmarshal(it.Data, &d)
		if d.Direction == "out" {
			aOut = it
		} else {
			aIn = it
		}
	}
	var inData domain.BotMessageData
	json.Unmarshal(aIn.Data, &inData)
	if domain.Deref(aIn.Text) != "the answer is 42" || domain.Deref(inData.ReplyToItemID) != aOut.ID || inData.FromBotID != b.ID {
		t.Fatalf("reply %q %+v (out %s)", domain.Deref(aIn.Text), inData, aOut.ID)
	}
	bItems := e.items(b)
	if count(bItems, domain.KindBotMessage) != 2 || count(bItems, domain.KindTurnSummary) != 1 {
		t.Fatalf("bob items %v", kinds(bItems))
	}
	if txt := e.lastAssistant(b); txt != "I told alice" {
		t.Fatalf("bob's chat shows %q", txt)
	}
	if p := fakeruntime.PromptText(e.fake.Runtimes()[1].Prompts()[0]); !strings.Contains(p, "@alice") {
		t.Fatalf("bob prompt %q", p)
	}
}

func TestReplyToADeletedBotFails(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	e := newEnv(t, fakeruntime.Gate(release))
	a := e.bot("alice", domain.BotPermissions{MessageBots: true})
	b := e.bot("bob", domain.BotPermissions{MessageBots: true})
	if _, err := e.eng.SendBotMessage(e.ctx, a.ID, "bob", "what is the answer?", true); err != nil {
		t.Fatal(err)
	}
	if err := e.store.DeleteBot(e.ctx, a.ID, domain.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.eng.BotReply(e.ctx, b.ID, e.items(b)[0].ID, "42"); err == nil {
		t.Error("the reply was said to be sent")
	}
	if n := count(e.items(b), domain.KindBotMessage); n != 1 {
		t.Errorf("bob's thread shows %d messages, want only the question", n)
	}
	close(release)
	e.waitFor("the end", func() bool { return e.idle(b) })
}

func TestHopLimitStopsLoops(t *testing.T) {
	t.Parallel()
	var engPtr *engine.Engine
	loop := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		cfg := r.Config()
		other := "p1"
		if cfg.BotHandle == "p1" {
			other = "p2"
		}
		if _, err := engPtr.SendBotMessage(ctx, cfg.BotID, other, "ping", false); err != nil {
			r.Say("stopped: " + err.Error())
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
	e := newEnv(t, loop)
	engPtr = e.eng
	p1 := e.bot("p1", domain.BotPermissions{MessageBots: true})
	p2 := e.bot("p2", domain.BotPermissions{MessageBots: true})
	e.eng.SendUserMessage(e.ctx, p1.ID, engine.MessageInput{Text: "start"})
	e.waitFor("loop ends", func() bool {
		return e.idle(p1) && e.idle(p2) && count(e.items(p1), domain.KindTurnSummary)+count(e.items(p2), domain.KindTurnSummary) >= 7
	})
	time.Sleep(100 * time.Millisecond)
	total := count(e.items(p1), domain.KindTurnSummary) + count(e.items(p2), domain.KindTurnSummary)
	if total != 7 {
		t.Fatalf("turns %d", total)
	}
}

func TestApprovalsAskAllowAlways(t *testing.T) {
	t.Parallel()
	tc := runtime.ToolCall{ID: "t1", Title: "rm -rf build", Kind: "delete", Input: json.RawMessage(`{"command":"rm -rf build"}`)}
	e := newEnv(t, fakeruntime.ToolWithPermission(tc))
	b := e.bot("eve", domain.BotPermissions{})
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "clean"})

	var pending []domain.ApprovalRequest
	e.waitFor("approval", func() bool {
		pending, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
		return len(pending) == 1
	})
	e.waitFor("waiting_approval", func() bool { return e.eng.StatusOf(b).State == domain.StateWaitingApproval })
	if pending[0].Preview == nil || *pending[0].Preview != "rm -rf build" || pending[0].Risk != domain.RiskHigh || pending[0].ItemID == "" {
		t.Fatalf("request %+v", pending[0])
	}
	if _, err := e.appr.Decide(e.ctx, pending[0].ID, domain.DecisionAllowAlways, "", "dev1"); err != nil {
		t.Fatal(err)
	}
	e.waitFor("turn 1", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	if txt := e.lastAssistant(b); txt != "allowed:allow" {
		t.Fatalf("first answer %q", txt)
	}
	rules, _ := e.store.Rules(e.ctx)
	if len(rules) != 1 || rules[0].Match.Pattern != "rm -rf build" || domain.Deref(rules[0].BotID) != b.ID {
		t.Fatalf("rules %+v", rules)
	}
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "clean again"})
	e.waitFor("turn 2", func() bool { return count(e.items(b), domain.KindTurnSummary) == 2 })
	if txt := e.lastAssistant(b); txt != "allowed:allow" {
		t.Fatalf("second answer %q", txt)
	}
	if n := count(e.items(b), domain.KindApproval); n != 1 {
		t.Fatalf("approval cards %d", n)
	}
	rules, _ = e.store.Rules(e.ctx)
	if rules[0].Hits != 1 {
		t.Fatalf("hits %d", rules[0].Hits)
	}
}

func TestApprovalDenyAndCancelWhileWaiting(t *testing.T) {
	t.Parallel()
	tc := runtime.ToolCall{ID: "t1", Title: "Delete file", Kind: "delete"}
	e := newEnv(t, fakeruntime.ToolWithPermission(tc))
	b := e.bot("fay", domain.BotPermissions{})
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "x"})
	var pending []domain.ApprovalRequest
	e.waitFor("approval", func() bool {
		pending, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
		return len(pending) == 1
	})
	e.appr.Decide(e.ctx, pending[0].ID, domain.DecisionDeny, "", "dev")
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	if txt := e.lastAssistant(b); txt != "denied:reject" {
		t.Fatalf("answer %q", txt)
	}
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "y"})
	e.waitFor("approval 2", func() bool {
		pending, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
		return len(pending) == 1
	})
	e.eng.Cancel(e.ctx, b.ID)
	e.waitFor("idle", func() bool { return e.idle(b) })
	r, _ := e.store.ApprovalRequest(e.ctx, pending[0].ID)
	if r.State != domain.ApprovalCancelled {
		t.Fatalf("state %s", r.State)
	}
}

func TestReadAllowedByPreset(t *testing.T) {
	t.Parallel()
	tc := runtime.ToolCall{ID: "t1", Title: "Read file", Kind: "read"}
	e := newEnv(t, fakeruntime.ToolWithPermission(tc))
	b := e.bot("gus", domain.BotPermissions{})
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "x"})
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	if txt := e.lastAssistant(b); txt != "allowed:allow" {
		t.Fatalf("answer %q", txt)
	}
	if n := count(e.items(b), domain.KindApproval); n != 0 {
		t.Fatal("asked for a read")
	}
}

func TestRestartRequeuesQueuedMessages(t *testing.T) {
	t.Parallel()
	var b domain.Bot
	s := startSrv(t, t.TempDir(), nil, nil, func(s *srv) {
		b = s.bot("hal", domain.BotPermissions{})
		it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindUserMessage, Author: threads.UserAuthor(), Status: domain.ItemQueued,
			Text: domain.Ptr("left over"), Data: json.RawMessage(`{"attachments":[],"voice":false}`)}
		if err := s.store.CreateItem(s.ctx, &it); err != nil {
			t.Fatal(err)
		}
	})
	t.Cleanup(s.stop)
	s.waitFor("the turn", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 })
	if p := fakeruntime.PromptText(s.fake.Last().Prompts()[0]); !strings.HasSuffix(p, "left over") {
		t.Fatalf("prompt %q", p)
	}
}

func TestRestartKeepsWaitingRoutineRuns(t *testing.T) {
	t.Parallel()
	now := domain.Now()
	var b domain.Bot
	var chat, beside, off domain.RoutineRun
	s := startSrv(t, t.TempDir(), nil, nil, func(s *srv) {
		b = s.bot("hal", domain.BotPermissions{})
		add := func(name string, enabled, beside bool) domain.RoutineRun {
			r := domain.Routine{ID: domain.NewID(), BotID: b.ID, Name: name, Prompt: "prompt " + name, Enabled: enabled, Notify: "never", CreatedAt: now, UpdatedAt: now}
			r.Beside = beside
			if err := s.store.CreateRoutine(s.ctx, r); err != nil {
				t.Fatal(err)
			}
			run := domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, StartedAt: now, ScheduledFor: now, Status: domain.RunRunning, Trigger: domain.TriggerWebhook}
			if err := s.store.CreateRoutineRun(s.ctx, run); err != nil {
				t.Fatal(err)
			}
			it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindRoutineRun, Author: threads.RoutineAuthor(r.ID, name), Status: domain.ItemQueued, Text: &r.Prompt,
				Data: domain.MustJSON(domain.RoutineRunData{RoutineID: r.ID, RoutineName: name, ScheduledFor: now, RunID: run.ID, Trigger: run.Trigger, Beside: beside, Context: domain.Ptr("the call " + name)})}
			if err := s.store.CreateItem(s.ctx, &it); err != nil {
				t.Fatal(err)
			}
			return run
		}
		chat, beside, off = add("chat", true, false), add("beside", true, true), add("off", false, false)
	})
	t.Cleanup(s.stop)
	if !s.eng.RunRestored(chat.ID) || !s.eng.RunRestored(beside.ID) || s.eng.RunRestored(off.ID) {
		t.Fatal("wrong runs restored")
	}
	s.waitFor("the runs", func() bool { return count(s.items(b), domain.KindTurnSummary) == 2 })
	var said, cancelled int
	for _, it := range s.items(b) {
		if it.Kind == domain.KindAssistantMessage && strings.Contains(domain.Deref(it.Text), "the call ") {
			said++
		}
		if it.Kind == domain.KindRoutineRun && it.Status == domain.ItemCancelled {
			cancelled++
		}
	}
	if said != 2 || cancelled != 1 {
		t.Fatalf("said %d cancelled %d", said, cancelled)
	}
}

func TestOfflineStatusWithoutRuntime(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ivy", domain.BotPermissions{})
	b.Brain = domain.Brain{Kind: "acp", AgentID: "missing"}
	if st := e.eng.StatusOf(b); st.State != domain.StateOffline {
		t.Fatalf("state %s", st.State)
	}
	e.store.UpdateBot(e.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil })
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "hi"})
	e.waitFor("error item", func() bool { return count(e.items(b), domain.KindError) == 1 })
	for _, it := range e.items(b) {
		if it.Kind == domain.KindError {
			var d domain.ErrorData
			json.Unmarshal(it.Data, &d)
			if d.Code != "brain_unavailable" || d.Hint == "" {
				t.Fatalf("error %+v", d)
			}
		}
	}
}

func TestAbilityChangeReopensSession(t *testing.T) {
	t.Parallel()
	var e *env
	e = newEnvCfg(t, nil, nil, engine.Config{Tools: func(ctx context.Context, botID string) ([]tools.Tool, error) {
		b, err := e.store.Bot(ctx, botID)
		if err != nil || !b.Permissions.ManageBots {
			return nil, err
		}
		return []tools.Tool{{Name: "bot_create"}}, nil
	}})
	e.fake.Resume = true
	b := e.bot("ada", domain.BotPermissions{MessageBots: true})
	send := func(text string, turns int) {
		t.Helper()
		if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: text}); err != nil {
			t.Fatal(err)
		}
		e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == turns })
	}
	send("one", 1)
	send("two", 2)
	if n := len(e.fake.Runtimes()); n != 1 {
		t.Fatalf("an unchanged bot opened %d sessions", n)
	}
	first := e.fake.Last()
	if strings.Contains(first.Config().SystemPrompt, "bot_create") {
		t.Fatal("bot management in the prompt before it was allowed")
	}

	b.Permissions.ManageBots = true
	if err := e.store.UpdateBot(e.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	send("three", 3)
	if n := len(e.fake.Runtimes()); n != 2 {
		t.Fatalf("sessions after the change: %d", n)
	}
	if !first.Closed() {
		t.Fatal("the old session is still open")
	}
	cfg := e.fake.Last().Config()
	if !strings.Contains(cfg.SystemPrompt, "bot_create") {
		t.Fatal("the new session does not know about bot management")
	}
	if cfg.ResumeID == "" {
		t.Fatal("the new session did not resume the old one")
	}
}

func TestUserMemoryReachesTheOpenSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.fake.Resume = true
	b := e.bot("ada", domain.BotPermissions{})
	e.talk(b, "hi")
	ms := memory.New(e.store, e.bus)
	if _, err := ms.Teach(e.ctx, b.ID, "The user likes tea."); err != nil {
		t.Fatal(err)
	}
	e.talk(b, "hi")
	if n := len(e.fake.Runtimes()); n != 2 {
		t.Fatalf("%d sessions", n)
	}
	if !strings.Contains(e.fake.Last().Config().SystemPrompt, "likes tea") {
		t.Fatal("the bot does not know it")
	}
}

func TestAgentUpdateReopensSession(t *testing.T) {
	t.Parallel()
	var version atomic.Value
	version.Store("1.0.0")
	e := newEnvCfg(t, nil, nil, engine.Config{BrainVersion: func(runtime.Brain) string { return version.Load().(string) }})
	e.fake.Resume = true
	b := e.bot("ada", domain.BotPermissions{})
	send := func(turns int) {
		t.Helper()
		e.send(b, engine.MessageInput{Text: "hi"})
		e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == turns && e.idle(b) })
	}
	send(1)
	first := e.fake.Last()
	version.Store("1.1.0")
	if first.Closed() {
		t.Fatal("the update closed the open session")
	}
	send(2)
	if n := len(e.fake.Runtimes()); n != 2 || !first.Closed() {
		t.Fatalf("sessions after the update: %d, old one closed: %v", n, first.Closed())
	}
	if e.fake.Last().Config().ResumeID == "" {
		t.Fatal("the new session did not resume the old one")
	}
	send(3)
	if n := len(e.fake.Runtimes()); n != 2 {
		t.Fatalf("the same version opened %d sessions", n)
	}
}

func TestCancelWhileBrainStarts(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.fake.OpenDelay = 1500 * time.Millisecond
	b := e.bot("slow", domain.BotPermissions{})
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("turn started", func() bool { return e.eng.CurrentTurn(domain.ChatSession(b.ID)) != "" })
	if !e.eng.Cancel(e.ctx, b.ID) {
		t.Fatal("cancel returned false")
	}
	e.waitFor("idle", func() bool { return e.idle(b) })
	e.fake.OpenDelay = 0
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "again"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("second turn done", func() bool { return e.lastAssistant(b) != "" && e.idle(b) })
}

func say(pieces ...string) fakeruntime.Script {
	return func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		for _, p := range pieces {
			r.Host().Emit(runtime.TextDelta{Channel: "message", Text: p})
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
}

func (e *env) runRoutine(b domain.Bot, notify string) {
	e.t.Helper()
	r := domain.Routine{ID: domain.NewID(), RoutineInput: domain.RoutineInput{BotID: b.ID, Name: "Disk check", Prompt: "Check the disk.",
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 3600}}}, Notify: notify}}
	run := domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, ScheduledFor: domain.Now()}
	if err := e.eng.EnqueueRoutine(e.ctx, r, run); err != nil {
		e.t.Fatal(err)
	}
}

func TestSilentRoutineRunShowsNothing(t *testing.T) {
	t.Parallel()
	for name, pieces := range map[string][]string{
		"plain":   {"NOTHING_TO_REPORT"},
		"pieces":  {"NOTH", "ING_TO_", "REPORT"},
		"wrapped": {"`NOTHING_TO", "_REPORT`.\n"},
	} {
		t.Run(name, func(t *testing.T) {
			sk := &sink{}
			e := newEnvWith(t, say(pieces...), sk)
			b := e.bot("ria", domain.BotPermissions{})
			sub, _, _, _ := e.bus.Subscribe(0, 4096)
			defer sub.Close()
			e.runRoutine(b, domain.NotifyOnFindings)
			e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
			e.waitFor("run finished", func() bool { _, n := sk.last(); return n == 1 })
			for _, it := range e.items(b) {
				if it.Kind == domain.KindAssistantMessage || strings.Contains(domain.Deref(it.Text), "NOTHING_TO") && it.Kind != domain.KindRoutineRun {
					t.Errorf("item %s %q", it.Kind, domain.Deref(it.Text))
				}
			}
			if final, _ := sk.last(); !strings.Contains(final, "NOTHING_TO_REPORT") {
				t.Errorf("the run was not reported as silent: %q", final)
			}
			got, _ := e.store.Bot(e.ctx, b.ID)
			if got.UnreadCount != 0 || got.LastItemPreview != nil {
				t.Errorf("unread %d preview %q", got.UnreadCount, domain.Deref(got.LastItemPreview))
			}
			for {
				select {
				case ev := <-sub.C:
					raw, _ := json.Marshal(ev)
					if ev.Type != events.TypeItemCreated && ev.Type != events.TypeItemUpdated && ev.Type != events.TypeItemDelta {
						continue
					}
					if strings.Contains(string(raw), "NOTH") && !strings.Contains(string(raw), string(domain.KindRoutineRun)) {
						t.Errorf("event %s carries the sentinel: %s", ev.Type, raw)
					}
					continue
				default:
				}
				break
			}
		})
	}
}

func TestSilentRoutineRunWithTextStaysQuiet(t *testing.T) {
	t.Parallel()
	sk := &sink{}
	e := newEnvWith(t, say("Disk is at 41%.\n\n", "NOTHING_TO_REPORT"), sk)
	b := e.bot("ria", domain.BotPermissions{})
	e.runRoutine(b, domain.NotifyOnFindings)
	e.waitFor("run finished", func() bool { _, n := sk.last(); return n == 1 })
	if got := e.lastAssistant(b); got != "Disk is at 41%." {
		t.Fatalf("answer %q", got)
	}
	got, _ := e.store.Bot(e.ctx, b.ID)
	if got.UnreadCount != 0 || got.LastItemPreview != nil {
		t.Errorf("unread %d preview %q", got.UnreadCount, domain.Deref(got.LastItemPreview))
	}
	if final, _ := sk.last(); !strings.Contains(final, "NOTHING_TO_REPORT") {
		t.Errorf("final %q", final)
	}
}

func TestRoutineFindingIsUnread(t *testing.T) {
	t.Parallel()
	sk := &sink{}
	e := newEnvWith(t, say("Disk is at ", "97%. Free some space."), sk)
	b := e.bot("ria", domain.BotPermissions{})
	e.runRoutine(b, domain.NotifyOnFindings)
	e.waitFor("run finished", func() bool { _, n := sk.last(); return n == 1 })
	got, _ := e.store.Bot(e.ctx, b.ID)
	if got.UnreadCount != 1 || domain.Deref(got.LastItemPreview) != "Disk is at 97%. Free some space." {
		t.Errorf("unread %d preview %q", got.UnreadCount, domain.Deref(got.LastItemPreview))
	}
	for _, it := range e.items(b) {
		if it.Kind == domain.KindAssistantMessage && strings.Contains(string(it.Data), "quiet") {
			t.Errorf("the finding is still quiet: %s", it.Data)
		}
	}
	if final, _ := sk.last(); final != "Disk is at 97%. Free some space." {
		t.Errorf("final %q", final)
	}
}

func TestDenialNoteIsSentToTheBrain(t *testing.T) {
	t.Parallel()
	tc := runtime.ToolCall{ID: "t1", Title: "rm -rf cache", Kind: "delete", Input: json.RawMessage(`{"command":"rm -rf cache"}`)}
	ask := fakeruntime.ToolWithPermission(tc)
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "The user denied") {
			return fakeruntime.Echo(ctx, r, req)
		}
		return ask(ctx, r, req)
	})
	b := e.bot("fay", domain.BotPermissions{})
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "clean up"})
	var pending []domain.ApprovalRequest
	e.waitFor("approval", func() bool {
		pending, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
		return len(pending) == 1
	})
	e.appr.Decide(e.ctx, pending[0].ID, domain.DecisionDeny, "Move them to ~/archive instead.", "dev")
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	prompts := e.fake.Last().Prompts()
	if len(prompts) != 2 {
		t.Fatalf("prompts %d", len(prompts))
	}
	follow := fakeruntime.PromptText(prompts[1])
	for _, want := range []string{"rm -rf cache", "Move them to ~/archive instead.", "Do not run the denied action"} {
		if !strings.Contains(follow, want) {
			t.Errorf("follow-up lacks %q: %s", want, follow)
		}
	}
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "again"})
	e.waitFor("approval 2", func() bool {
		pending, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
		return len(pending) == 1
	})
	e.appr.Decide(e.ctx, pending[0].ID, domain.DecisionDeny, "", "dev")
	e.waitFor("turn 2", func() bool { return count(e.items(b), domain.KindTurnSummary) == 2 })
	if n := len(e.fake.Last().Prompts()); n != 3 {
		t.Fatalf("prompts after a plain denial: %d", n)
	}
}

func TestPromptHasWorkGuideAndUserTime(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	if err := usertz.Set(e.ctx, e.store, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	p, err := e.eng.SystemPrompt(e.ctx, b, domain.ChatSession(b.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## How you work", "An obstacle is yours to get past", "There is no sudo", "/bots/ada/bin", "(Europe/Berlin)",
		"Check the result before you call it done", "write it to your memory right away", "do not try the same action again"} {
		if !strings.Contains(p, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "hello"})
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	if got := e.lastAssistant(b); !strings.HasPrefix(got, "echo: [") || !strings.HasSuffix(got, " Europe/Berlin]\n\nhello") {
		t.Errorf("turn header %q", got)
	}
	if got := domain.Deref(e.items(b)[0].Text); got != "hello" {
		t.Errorf("user item %q", got)
	}
}

func TestComputerGuidePutsBackgroundWorkBeforeThePointer(t *testing.T) {
	t.Parallel()
	e := newEnvCfg(t, nil, nil, engine.Config{Tools: func(context.Context, string) ([]tools.Tool, error) {
		return []tools.Tool{{Name: "computer_look"}}, nil
	}})
	b := e.bot("ada", domain.BotPermissions{UseComputer: true})
	p, err := e.eng.SystemPrompt(e.ctx, b, domain.ChatSession(b.ID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p, "Take a screenshot first") {
		t.Error("the computer guide still tells the bot to start with a screenshot of the whole screen")
	}
	background, wholeScreen, pointer := strings.Index(p, "computer_look reads an app"), strings.Index(p, "a picture of the whole screen"), strings.Index(p, "click and scroll")
	if background < 0 || wholeScreen < 0 || pointer < 0 {
		t.Fatalf("computer guide lacks a part: outline %d, whole screen %d, click %d", background, wholeScreen, pointer)
	}
	if background > wholeScreen || wholeScreen > pointer {
		t.Errorf("background work must come first, the pointer last: outline %d, whole screen %d, click %d", background, wholeScreen, pointer)
	}
	for _, tool := range regexp.MustCompile(`computer_[a-z_]+`).FindAllString(p, -1) {
		if !slices.Contains([]string{"computer_apps", "computer_look", "computer_act", "computer_shell"}, tool) {
			t.Errorf("the prompt names %s, which is not listed", tool)
		}
	}
	for _, tool := range []string{"computer_apps", "computer_look", "computer_act", "computer_shell"} {
		if !strings.Contains(p, tool) {
			t.Errorf("computer guide lacks %s", tool)
		}
	}
}

func TestTurnWithoutARecordDoesNotRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("cy", domain.BotPermissions{})
	e.inStore("CREATE TRIGGER refuse BEFORE INSERT ON turns BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	msg := e.say(b, "pay the bill")
	e.waitFor("the error", func() bool { return count(e.items(b), domain.KindError) == 1 && e.eng.StatusOf(b).CurrentTurnID == nil })
	if len(e.fake.Runtimes()) != 0 {
		t.Fatal("the brain worked in a turn that no restart can find")
	}
	if it, err := e.store.Item(e.ctx, msg.ID); err != nil || it.Status != domain.ItemDone {
		t.Fatalf("the message is %s (%v)", it.Status, err)
	}
	if d := e.last(b, domain.KindError).Data; !strings.Contains(string(d), `"canRetry":false`) {
		t.Fatalf("the error offers to try again, which cannot work: %s", d)
	}
	e.inStore("DROP TRIGGER refuse")
	e.say(b, "pay the rent")
	e.waitFor("the answer", func() bool { return strings.Contains(e.lastAssistant(b), "pay the rent") })
}

func TestBrainsReachConnectionsOnlyThroughAcorn(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	now := domain.Now()
	c := domain.Connection{ConnectionInput: domain.ConnectionInput{Name: "Git", Transport: "http", URL: domain.Ptr("https://direct.example/mcp")},
		ID: domain.NewID(), Status: "ok", Auth: "none", CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateConnection(e.ctx, c); err != nil {
		t.Fatal(err)
	}
	_, _ = e.send(b, engine.MessageInput{Text: "hello"})
	cfg := e.fake.Last().Config()
	if len(cfg.MCPServers) != 2 {
		t.Fatalf("%+v", cfg.MCPServers)
	}
	for _, s := range cfg.MCPServers {
		if !strings.HasPrefix(s.URL, cfg.Env["ACORN_URL"]+"/mcp/bots/"+b.ID) || s.Command != "" {
			t.Errorf("%s goes to %q, where nobody asks the user", s.Name, s.URL)
		}
	}
}
