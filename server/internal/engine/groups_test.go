package engine_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/runtime"
)

// groupBrain answers group turns from a table: what each bot (by handle)
// says. It records every prompt with the bot and group of the session.
type groupBrain struct {
	mu      sync.Mutex
	answers map[string]func(prompt string) string
	turns   []groupTurn
}

type groupTurn struct {
	handle, group, prompt string
}

func (g *groupBrain) script(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	cfg := r.Config()
	p := fakeruntime.PromptText(req)
	g.mu.Lock()
	g.turns = append(g.turns, groupTurn{handle: cfg.BotHandle, group: cfg.MCPServers[0].Headers[engine.GroupHeader], prompt: p})
	fn := g.answers[cfg.BotHandle]
	g.mu.Unlock()
	answer := "ok from " + cfg.BotHandle
	if fn != nil {
		answer = fn(p)
	}
	r.Say(answer)
	return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
}

func (g *groupBrain) who() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for _, t := range g.turns {
		out = append(out, t.handle)
	}
	return out
}

func (g *groupBrain) turn(i int) groupTurn {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.turns[i]
}

func newGroupEnv(t *testing.T, answers map[string]func(string) string) (*env, *groupBrain) {
	gb := &groupBrain{answers: answers}
	e := newEnv(t, gb.script)
	return e, gb
}

func (e *env) group(members ...domain.Bot) domain.Group {
	e.t.Helper()
	var ids []string
	for _, b := range members {
		ids = append(ids, b.ID)
	}
	g, err := e.eng.CreateGroup(e.ctx, domain.GroupInput{MemberIDs: ids})
	if err != nil {
		e.t.Fatal(err)
	}
	return g
}

func (e *env) groupItems(g domain.Group) []domain.Item {
	items, _, err := e.store.ListItems(e.ctx, g.ThreadID, 0, 0, 500)
	if err != nil {
		e.t.Fatal(err)
	}
	return items
}

// answersBy lists the authors of the answers in a group thread, in order.
func answersBy(items []domain.Item) []string {
	var out []string
	for _, it := range items {
		if it.Kind == domain.KindAssistantMessage {
			out = append(out, strings.ToLower(domain.Deref(it.Author.Name)))
		}
	}
	return out
}

func (e *env) groupIdle(g domain.Group) bool {
	st := e.eng.GroupStatusOf(g.ID)
	return st.State == domain.StateIdle && st.QueueLength == 0
}

func (e *env) sendGroup(g domain.Group, m engine.MessageInput) domain.Item {
	e.t.Helper()
	it, err := e.eng.SendGroupMessage(e.ctx, g.ID, m)
	if err != nil {
		e.t.Fatal(err)
	}
	return it
}

func (e *env) waitAnswers(g domain.Group, n int) []domain.Item {
	e.t.Helper()
	e.waitFor("answers", func() bool {
		return len(answersBy(e.groupItems(g))) >= n && e.groupIdle(g)
	})
	time.Sleep(50 * time.Millisecond) // nothing more may follow
	return e.groupItems(g)
}

func TestGroupCreateValidates(t *testing.T) {
	e, _ := newGroupEnv(t, nil)
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	if _, err := e.eng.CreateGroup(e.ctx, domain.GroupInput{MemberIDs: []string{a.ID}}); err == nil {
		t.Fatal("a group of one was made")
	}
	if _, err := e.eng.CreateGroup(e.ctx, domain.GroupInput{MemberIDs: []string{a.ID, "nobody"}}); err == nil {
		t.Fatal("an unknown member was taken")
	}
	g, err := e.eng.CreateGroup(e.ctx, domain.GroupInput{MemberIDs: []string{"@ben", a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Ben and Ana" || len(g.MemberIDs) != 2 || g.MemberIDs[0] != b.ID || g.MaxAnswers != 3 {
		t.Fatalf("group %+v", g)
	}
	if bad := 0; true {
		if _, err := e.eng.UpdateGroup(e.ctx, g.ID, domain.GroupInput{MaxAnswers: &bad}); err == nil {
			t.Fatal("maxAnswers 0 was taken")
		}
	}
}

func TestGroupMentionsRouteToNamedBots(t *testing.T) {
	e, gb := newGroupEnv(t, nil)
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	c := e.bot("cy", domain.BotPermissions{})
	g := e.group(a, b, c)

	// One chip.
	e.sendGroup(g, engine.MessageInput{Text: "@Ben what is up?", Mentions: []domain.Mention{{Kind: "bot", ID: b.ID, Label: "Ben"}}})
	items := e.waitAnswers(g, 1)
	if got := strings.Join(answersBy(items), ","); got != "ben" {
		t.Fatalf("answers %s", got)
	}
	// Several, typed without chips, in the order written.
	e.sendGroup(g, engine.MessageInput{Text: "@cy and @ana: thoughts?"})
	items = e.waitAnswers(g, 3)
	if got := strings.Join(answersBy(items), ","); got != "ben,cy,ana" {
		t.Fatalf("answers %s", got)
	}
	// @everyone: all members, the lead first; mail addresses do not count.
	e.sendGroup(g, engine.MessageInput{Text: "@everyone mail ben@example.com please"})
	items = e.waitAnswers(g, 6)
	if got := strings.Join(answersBy(items), ","); got != "ben,cy,ana,ana,ben,cy" {
		t.Fatalf("answers %s", got)
	}
	// Every member ran in its own group session, not in its own thread.
	for _, tr := range gb.turns {
		if tr.group != g.ID {
			t.Fatalf("turn outside the group session: %+v", tr)
		}
	}
	for _, bot := range []domain.Bot{a, b, c} {
		if n := len(e.items(bot)); n != 0 {
			t.Fatalf("%s's own thread has %d items", bot.Handle, n)
		}
	}
}

func TestGroupPlainMessageLeadRoutesUpToCap(t *testing.T) {
	e, gb := newGroupEnv(t, map[string]func(string) string{
		// The lead answers and asks everybody; the cap (2) lets one more in.
		"ana": func(string) string { return "My take. @cy @ben @dan, add yours." },
	})
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	c := e.bot("cy", domain.BotPermissions{})
	d := e.bot("dan", domain.BotPermissions{})
	g := e.group(a, b, c, d)
	two := 2
	if _, err := e.eng.UpdateGroup(e.ctx, g.ID, domain.GroupInput{MaxAnswers: &two}); err != nil {
		t.Fatal(err)
	}
	e.sendGroup(g, engine.MessageInput{Text: "What should we cook tonight?"})
	items := e.waitAnswers(g, 2)
	if got := strings.Join(answersBy(items), ","); got != "ana,cy" {
		t.Fatalf("answers %s", got)
	}
	// The lead was told it leads and how many it may name; cy saw ana's answer.
	if p := gb.turn(0).prompt; !strings.Contains(p, "You lead this group") || !strings.Contains(p, "at most 1") ||
		!strings.Contains(p, "User: What should we cook tonight?") {
		t.Fatalf("lead prompt %q", p)
	}
	if p := gb.turn(1).prompt; !strings.Contains(p, "Ana (@ana): My take.") || !strings.Contains(p, "@ana, who leads the group, asked you") {
		t.Fatalf("handoff prompt %q", p)
	}
	// A reply to a member's message goes to that member.
	var cyAnswer domain.Item
	for _, it := range items {
		if it.Kind == domain.KindAssistantMessage && domain.Deref(it.Author.ID) == c.ID {
			cyAnswer = it
		}
	}
	e.sendGroup(g, engine.MessageInput{Text: "why that?", ReplyTo: cyAnswer.ID})
	items = e.waitAnswers(g, 3)
	if got := strings.Join(answersBy(items), ","); got != "ana,cy,cy" {
		t.Fatalf("answers %s", got)
	}
	if p := gb.turn(2).prompt; !strings.Contains(p, "replied to your message") || !strings.Contains(p, "(replying to #") {
		t.Fatalf("reply prompt %q", p)
	}
}

func TestGroupSessionsAreSeparateAndKnowTheGroup(t *testing.T) {
	e, gb := newGroupEnv(t, nil)
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	g := e.group(a, b)
	if _, err := e.eng.SendUserMessage(e.ctx, a.ID, engine.MessageInput{Text: "private hello"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("own turn", func() bool { return count(e.items(a), domain.KindTurnSummary) == 1 })
	e.sendGroup(g, engine.MessageInput{Text: "hi @ana"})
	e.waitAnswers(g, 1)
	e.sendGroup(g, engine.MessageInput{Text: "and again @ana"})
	e.waitAnswers(g, 2)

	// Two runtimes for ana: her own and the group's; the group one was
	// opened once and reused, with the group in its prompt and MCP header.
	var own, grp []*fakeruntime.Runtime
	for _, r := range e.fake.Runtimes() {
		if r.Config().BotID != a.ID {
			continue
		}
		if r.Config().MCPServers[0].Headers[engine.GroupHeader] == g.ID {
			grp = append(grp, r)
		} else {
			own = append(own, r)
		}
	}
	if len(own) != 1 || len(grp) != 1 {
		t.Fatalf("own %d, group %d runtimes", len(own), len(grp))
	}
	cfg := grp[0].Config()
	if !strings.Contains(cfg.SystemPrompt, "group chat \""+g.Name+"\"") || !strings.Contains(cfg.SystemPrompt, "- @ana: Ana (lead, you)") ||
		!strings.Contains(cfg.SystemPrompt, "- @ben: Ben") || cfg.Env["ACORN_GROUP_ID"] != g.ID {
		t.Fatalf("group session config %q %v", cfg.SystemPrompt, cfg.Env)
	}
	if strings.Contains(fakeruntime.PromptText(grp[0].Prompts()[0]), "private hello") {
		t.Fatal("the group session saw the private thread")
	}
	// The second group turn carries only what is new since ana's answer.
	second := fakeruntime.PromptText(grp[0].Prompts()[1])
	if strings.Contains(second, "hi @ana") || !strings.Contains(second, "and again @ana") {
		t.Fatalf("second group prompt %q", second)
	}
	if len(gb.turns) != 3 {
		t.Fatalf("turns %v", gb.who())
	}
	// The private thread holds only its own exchange.
	if got := strings.Join(kinds(e.items(a)), ","); got != "user_message,assistant_message,turn_summary" {
		t.Fatalf("own thread %s", got)
	}
}

func TestGroupBotToBotMentionsAreLimited(t *testing.T) {
	e, _ := newGroupEnv(t, map[string]func(string) string{
		"ana": func(string) string { return "over to you @ben" },
		"ben": func(string) string { return "no, you @ana" },
	})
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	g := e.group(a, b)
	e.sendGroup(g, engine.MessageInput{Text: "@ana start"})
	// ana, then 6 bot-to-bot replies (the hop limit), then a note.
	e.waitFor("loop guard note", func() bool {
		for _, it := range e.groupItems(g) {
			if it.Kind == domain.KindSystem && strings.Contains(domain.Deref(it.Text), "too many messages between bots") {
				return true
			}
		}
		return false
	})
	e.waitFor("idle", func() bool { return e.groupIdle(g) })
	if n := len(answersBy(e.groupItems(g))); n != 7 {
		t.Fatalf("%d answers", n)
	}
}

func TestGroupDeleteAndBotRemoval(t *testing.T) {
	e, _ := newGroupEnv(t, nil)
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	c := e.bot("cy", domain.BotPermissions{})
	g := e.group(a, b, c)
	sub, _, _, _ := e.bus.Subscribe(0, 4096)
	defer sub.Close()
	e.sendGroup(g, engine.MessageInput{Text: "@ana hi"})
	e.waitAnswers(g, 1)
	if _, err := e.store.RuntimeSession(e.ctx, a.ID, domain.HarnessKey(a.Brain)+"@"+g.ID); err != nil {
		t.Fatalf("group session not stored: %v", err)
	}

	// A deleted bot leaves the group.
	e.eng.BotRemoved(e.ctx, c.ID)
	_ = e.store.DeleteBot(e.ctx, c.ID, domain.Now(), domain.BotTrash{})
	got, err := e.eng.Group(e.ctx, g.ID)
	if err != nil || len(got.MemberIDs) != 2 {
		t.Fatalf("after bot removal %+v %v", got, err)
	}

	if err := e.eng.DeleteGroup(e.ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.eng.Group(e.ctx, g.ID); err == nil {
		t.Fatal("group still there")
	}
	if _, err := e.store.RuntimeSession(e.ctx, a.ID, domain.HarnessKey(a.Brain)+"@"+g.ID); err == nil {
		t.Fatal("group session kept")
	}
	if _, err := e.store.Bot(e.ctx, a.ID); err != nil {
		t.Fatal("the bots must stay")
	}
	if _, err := e.eng.SendGroupMessage(e.ctx, g.ID, engine.MessageInput{Text: "hello?"}); err == nil {
		t.Fatal("message to a deleted group")
	}

	seen := map[string]bool{}
	timeout := time.After(time.Second)
	for !seen[events.TypeGroupDeleted] {
		select {
		case ev := <-sub.C:
			seen[ev.Type] = true
		case <-timeout:
			t.Fatalf("events %v", seen)
		}
	}
	for _, typ := range []string{events.TypeGroupStatus, events.TypeGroupUpdated, events.TypeItemCreated, events.TypeTurnStarted} {
		if !seen[typ] {
			t.Errorf("missing %s", typ)
		}
	}
}

func TestGroupUnreadAndActivity(t *testing.T) {
	e, _ := newGroupEnv(t, nil)
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	g := e.group(a, b)
	e.sendGroup(g, engine.MessageInput{Text: "@everyone hi"})
	e.waitAnswers(g, 2)
	got, _ := e.eng.Group(e.ctx, g.ID)
	if got.UnreadCount != 2 || domain.Deref(got.LastItemPreview) != "Ben: ok from ben" || !got.LastActivityAt.After(g.LastActivityAt) {
		t.Fatalf("group %+v", got)
	}
	items := e.groupItems(g)
	if err := e.store.MarkRead(e.ctx, g.ThreadID, items[len(items)-1].Seq); err != nil {
		t.Fatal(err)
	}
	if got, _ = e.eng.Group(e.ctx, g.ID); got.UnreadCount != 0 {
		t.Fatalf("unread %d", got.UnreadCount)
	}
}

func TestGroupCancelStopsTheRound(t *testing.T) {
	gb := &groupBrain{}
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if r.Config().BotHandle == "ana" {
			return fakeruntime.WaitForCancel(ctx, r, req)
		}
		return gb.script(ctx, r, req)
	})
	a := e.bot("ana", domain.BotPermissions{})
	b := e.bot("ben", domain.BotPermissions{})
	g := e.group(a, b)
	e.sendGroup(g, engine.MessageInput{Text: "@everyone go"})
	e.waitFor("ana working", func() bool {
		return domain.Deref(e.eng.GroupStatusOf(g.ID).BotID) == a.ID && e.eng.GroupStatusOf(g.ID).CurrentTurnID != nil
	})
	if !e.eng.CancelGroup(e.ctx, g.ID) {
		t.Fatal("nothing to cancel")
	}
	e.waitFor("idle", func() bool { return e.groupIdle(g) })
	time.Sleep(50 * time.Millisecond)
	if n := len(gb.who()); n != 0 {
		t.Fatalf("ben still answered: %v", gb.who())
	}
}

func TestGroupApprovalGoesToTheGroupThread(t *testing.T) {
	tc := runtime.ToolCall{ID: "t1", Title: "Delete build", Kind: "delete", Input: []byte(`{"command":"rm -rf build"}`)}
	e := newEnv(t, fakeruntime.ToolWithPermission(tc))
	a := e.bot("ana", domain.BotPermissions{Shell: true})
	b := e.bot("ben", domain.BotPermissions{})
	g := e.group(a, b)
	e.sendGroup(g, engine.MessageInput{Text: "@ana clean up"})
	var pending []domain.ApprovalRequest
	e.waitFor("approval", func() bool {
		pending, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
		return len(pending) == 1
	})
	if pending[0].ThreadID != g.ThreadID || pending[0].BotID != a.ID {
		t.Fatalf("request %+v", pending[0])
	}
	e.waitFor("waiting", func() bool { return e.eng.GroupStatusOf(g.ID).State == domain.StateWaitingApproval })
	if _, err := e.appr.Decide(e.ctx, pending[0].ID, domain.DecisionAllowOnce, "", "dev"); err != nil {
		t.Fatal(err)
	}
	items := e.waitAnswers(g, 1)
	if got := strings.Join(kinds(items), ","); got != "user_message,tool_call,approval,assistant_message,turn_summary" {
		t.Fatalf("group thread %s", got)
	}
	if n := len(e.items(a)); n != 0 {
		t.Fatalf("own thread has %d items", n)
	}
}
