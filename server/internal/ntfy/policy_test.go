package ntfy

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

func chats(t *testing.T) *store.Store {
	t.Helper()
	st, now := openStore(t), domain.Now()
	for _, err := range []error{
		st.CreateBot(t.Context(), domain.Bot{ID: "clover", Handle: "clover", Name: "Clover", ThreadID: "home", CreatedAt: now, UpdatedAt: now}),
		st.CreateGroup(t.Context(), domain.Group{ID: "family", Name: "Family", ThreadID: "group", MemberIDs: []string{"clover"}, CreatedAt: now, UpdatedAt: now}),
		st.CreateTasks(t.Context(), []domain.Task{{ID: "task", OwnerID: "clover", WorkerID: "clover", ThreadID: "work", Kind: domain.TaskAgent, State: domain.TaskRunning, CreatedAt: now}}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func say(t *testing.T, st *store.Store, thread, turn string, items ...domain.Item) {
	t.Helper()
	for _, it := range items {
		it.ThreadID, it.TurnID, it.CreatedAt = thread, &turn, domain.Now()
		it.Author = domain.Author{Type: domain.AuthorBot, ID: domain.Ptr("clover")}
		if err := st.CreateItem(t.Context(), &it); err != nil {
			t.Fatal(err)
		}
	}
}

func spoken(id, text string, data any) domain.Item {
	it := domain.Item{ID: id, Kind: domain.KindAssistantMessage, Status: domain.ItemDone, Text: &text}
	if data != nil {
		it.Data = domain.MustJSON(data)
	}
	return it
}

func TestAnswersThatAreNews(t *testing.T) {
	for _, c := range []struct {
		name   string
		turn   turnEvent
		items  []domain.Item
		source domain.ChannelKind
		link   string
	}{
		{"an answer", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser}, []domain.Item{spoken("i1", "Let me look", nil), spoken("i2", "Done", nil)}, "", "acorn://bot/clover?item=i2"},
		{"in a group", turnEvent{ThreadID: "group", Trigger: domain.TurnByGroup}, []domain.Item{spoken("i1", "Done", nil)}, "", "acorn://group/family?item=i1"},
		{"what tasks found", turnEvent{ThreadID: "home", Trigger: domain.TurnByTaskResults}, []domain.Item{spoken("i1", "Done", nil)}, "", "acorn://bot/clover?item=i1"},
		{"to a mail", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser}, []domain.Item{spoken("i1", "Done", nil)}, domain.SourceEmail, "acorn://bot/clover?item=i1"},
		{"to Telegram, which shows it", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser}, []domain.Item{spoken("i1", "Done", nil)}, domain.SourceTelegram, ""},
		{"of a routine", turnEvent{ThreadID: "home", Trigger: domain.TurnByRoutine}, []domain.Item{spoken("i1", "Done", nil)}, "", ""},
		{"to another bot", turnEvent{ThreadID: "home", Trigger: domain.TurnByBot}, []domain.Item{spoken("i1", "Done", nil)}, "", ""},
		{"in a task", turnEvent{ThreadID: "work", Trigger: domain.TurnByUser}, []domain.Item{spoken("i1", "Done", nil)}, "", ""},
		{"not for the user", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser, ForUser: domain.Ptr(false)}, []domain.Item{spoken("i1", "Done", nil)}, "", ""},
		{"stopped by the user", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser, Status: domain.TurnCancelled}, []domain.Item{spoken("i1", "Do", nil)}, "", ""},
		{"nothing said", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser}, []domain.Item{spoken("i1", " \n", nil)}, "", ""},
		{"said without a sound", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser}, []domain.Item{spoken("i1", "Done", map[string]bool{"quiet": true})}, "", ""},
		{"an error, which is news of its own", turnEvent{ThreadID: "home", Trigger: domain.TurnByUser}, []domain.Item{spoken("i1", "Done", nil), {ID: "i2", Kind: domain.KindError, Status: domain.ItemDone}}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := chats(t)
			c.turn.BotID, c.turn.TurnID = "clover", "turn"
			if c.source != "" {
				in := domain.Item{ID: "in", ThreadID: c.turn.ThreadID, Kind: domain.KindUserMessage, Status: domain.ItemDone, CreatedAt: domain.Now(),
					Data: domain.MustJSON(map[string]any{"source": domain.MessageSource{Kind: c.source}})}
				if err := st.CreateItem(t.Context(), &in); err != nil {
					t.Fatal(err)
				}
				c.turn.InputItemID = "in"
			}
			say(t, st, c.turn.ThreadID, "turn", c.items...)
			var p policy
			if _, ok := p.news(t.Context(), st, event(events.TypeTurnStarted, c.turn)); ok {
				t.Error("the start is no news")
			}
			n, ok := p.news(t.Context(), st, event(events.TypeTurnCompleted, c.turn))
			if ok != (c.link != "") || n.link != c.link || ok && n.kind != kindAnswer {
				t.Errorf("%v %+v", ok, n)
			}
			if len(p.turns) != 0 {
				t.Error("the turn is still remembered")
			}
		})
	}
}

func TestRunningTurnsAreRemembered(t *testing.T) {
	st := chats(t)
	say(t, st, "home", "mine", spoken("i1", "Done", nil))
	var p policy
	start := func(id string) turnEvent {
		e := turnEvent{ThreadID: "home", BotID: "clover", TurnID: id, Trigger: domain.TurnByUser}
		p.news(t.Context(), st, event(events.TypeTurnStarted, e))
		return e
	}
	for i := range maxTurns - 1 {
		start(fmt.Sprint("lost", i))
	}
	mine := start("mine")
	start("one more")
	if _, ok := p.news(t.Context(), st, event(events.TypeTurnCompleted, mine)); !ok {
		t.Error("the answer of a running turn is lost")
	}
	if len(p.turns) >= maxTurns {
		t.Errorf("%d turns are kept", len(p.turns))
	}
}

func TestNotesThatAreNews(t *testing.T) {
	now := time.Now()
	hour := now.Add(-time.Hour)
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	for _, c := range []struct {
		name string
		typ  string
		n    domain.Notification
		want bool
	}{
		{"a new one", events.TypeNotification, domain.Notification{CreatedAt: now}, true},
		{"one that was missed", events.TypeNotification, domain.Notification{CreatedAt: hour}, false},
		{"a change of one", events.TypeNotificationUpdated, domain.Notification{CreatedAt: now}, false},
		{"one that was put off", events.TypeNotificationUpdated, domain.Notification{CreatedAt: now, SnoozedUntil: at(time.Hour)}, false},
		{"one that is back", events.TypeNotificationUpdated, domain.Notification{CreatedAt: hour, ReturnedAt: at(0)}, true},
		{"one that is back and read", events.TypeNotificationUpdated, domain.Notification{CreatedAt: hour, ReturnedAt: at(0), Read: true}, false},
	} {
		c.n.ID, c.n.BotID = "n", "clover"
		st := chats(t)
		var p policy
		if _, ok := p.news(t.Context(), st, event(c.typ, c.n)); ok != c.want {
			t.Errorf("%s: %v", c.name, ok)
		}
		if _, ok := p.news(t.Context(), st, event(c.typ, c.n)); ok {
			t.Errorf("%s: told twice", c.name)
		}
	}

	var p policy
	for i := range 2 {
		n := domain.Notification{ID: "n", CreatedAt: hour, ReturnedAt: at(time.Duration(i) * time.Second)}
		if _, ok := p.news(t.Context(), chats(t), event(events.TypeNotificationUpdated, n)); !ok {
			t.Errorf("return %d is no news", i+1)
		}
	}
}

func TestRequestsAndErrorsThatAreNews(t *testing.T) {
	st := chats(t)
	now := domain.Now()
	ask := func(kind string) domain.ApprovalRequest {
		return domain.ApprovalRequest{ID: domain.NewID(), BotID: "clover", ThreadID: "group", Kind: kind, Title: "Which one?", State: domain.ApprovalPending, CreatedAt: now}
	}
	answered := ask(approvals.KindExecute)
	answered.State = domain.ApprovalDenied
	failed := func(thread string) domain.Item {
		return domain.Item{ID: "e", ThreadID: thread, Kind: domain.KindError, Author: domain.Author{Type: domain.AuthorBot, ID: domain.Ptr("clover")}, CreatedAt: now}
	}
	for _, c := range []struct {
		name string
		ev   events.Event
		want string
	}{
		{"an approval", event(events.TypeApprovalRequest, ask(approvals.KindExecute)), "Clover in Family needs your approval"},
		{"a question", event(events.TypeApprovalRequest, ask(approvals.KindQuestion)), "Clover in Family asks you something"},
		{"a secret", event(events.TypeApprovalRequest, ask(approvals.KindSecretRequest)), "Clover in Family needs a secret"},
		{"one that has its answer", event(events.TypeApprovalRequest, answered), ""},
		{"an error", event(events.TypeItemCreated, failed("home")), "Clover stopped with an error"},
		{"an error in a group", event(events.TypeItemCreated, failed("group")), "Clover in Family stopped with an error"},
		{"an error of a task", event(events.TypeItemCreated, failed("work")), ""},
		{"an error of a side question", event(events.TypeItemCreated, failed("side")), ""},
		{"a message", event(events.TypeItemCreated, domain.Item{ID: "m", ThreadID: "home", Kind: domain.KindUserMessage, CreatedAt: now}), ""},
	} {
		var p policy
		n, ok := p.news(t.Context(), st, c.ev)
		if ok != (c.want != "") || ok && n.private() != c.want {
			t.Errorf("%s: %v %+v", c.name, ok, n)
		}
	}
}

func TestTurnsThatAreNewsAreTheSameInTheApps(t *testing.T) {
	raw, err := os.ReadFile("../../../apple/AcornKit/Tests/Contract/news-turns.json")
	if err != nil {
		t.Fatal(err)
	}
	var turns []struct {
		Name, Place, Text            string
		Trigger                      domain.TurnTrigger
		Status                       domain.TurnStatus
		ForUser, Quiet, Failed, News bool
	}
	if err := json.Unmarshal(raw, &turns); err != nil || len(turns) == 0 {
		t.Fatal(err, len(turns))
	}
	for _, c := range turns {
		st := chats(t)
		thread := map[string]string{"bot": "home", "group": "group", "task": "work"}[c.Place]
		items := []domain.Item{spoken("a", c.Text, map[string]bool{"quiet": c.Quiet})}
		if c.Failed {
			items = append(items, domain.Item{ID: "e", Kind: domain.KindError, Status: domain.ItemDone})
		}
		say(t, st, thread, "turn", items...)
		var p policy
		turn := turnEvent{ThreadID: thread, BotID: "clover", TurnID: "turn", Trigger: c.Trigger, Status: c.Status, ForUser: &c.ForUser}
		p.news(t.Context(), st, event(events.TypeTurnStarted, turn))
		if _, ok := p.news(t.Context(), st, event(events.TypeTurnCompleted, turn)); ok != c.News {
			t.Errorf("%s: %v", c.Name, ok)
		}
	}
}
