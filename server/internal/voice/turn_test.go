package voice

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
)

func ev(typ string, v any) events.Event {
	raw, _ := json.Marshal(v)
	return events.Event{Type: typ, Data: raw}
}

func item(id, kind, turn, text, status string, data any) domain.Item {
	it := domain.Item{ID: id, ThreadID: "th", Kind: kind, Status: status, Text: &text, CreatedAt: time.Now()}
	if turn != "" {
		it.TurnID = &turn
	}
	if data != nil {
		it.Data, _ = json.Marshal(data)
	}
	return it
}

func collect(t *tracker, evs ...events.Event) (out []TurnEvent) {
	for _, e := range evs {
		out = append(out, t.handle(e)...)
	}
	return out
}

func TestTrackerStreamsTheReplyOfItsTurn(t *testing.T) {
	tr := newTracker("th", "c1")
	got := collect(tr,
		ev(events.TypeItemCreated, item("u1", domain.KindUserMessage, "", "hi", domain.ItemQueued, map[string]any{"clientId": "c1"})),
		// another turn's reply is ignored
		ev(events.TypeItemCreated, item("a0", domain.KindAssistantMessage, "t0", "old", domain.ItemStreaming, nil)),
		ev(events.TypeItemUpdated, item("u1", domain.KindUserMessage, "t1", "hi", domain.ItemDone, map[string]any{"clientId": "c1"})),
		ev(events.TypeItemCreated, item("tool", domain.KindToolCall, "t1", "", domain.ItemStreaming, map[string]any{"title": "Read notes.md"})),
		ev(events.TypeItemUpdated, item("tool", domain.KindToolCall, "t1", "", domain.ItemDone, map[string]any{"title": "Read notes.md"})),
		ev(events.TypeItemCreated, item("a1", domain.KindAssistantMessage, "t1", "", domain.ItemStreaming, nil)),
		ev(events.TypeItemDelta, map[string]any{"threadId": "th", "itemId": "a1", "textDelta": "Hello "}),
		ev(events.TypeItemDelta, map[string]any{"threadId": "th", "itemId": "a0", "textDelta": "nope"}),
		ev(events.TypeItemDelta, map[string]any{"threadId": "th", "itemId": "a1", "textDelta": "there."}),
		// the final text repeats what was streamed: nothing new
		ev(events.TypeItemUpdated, item("a1", domain.KindAssistantMessage, "t1", "Hello there.", domain.ItemDone, nil)),
		ev(events.TypeItemCreated, item("a2", domain.KindAssistantMessage, "t1", "More.", domain.ItemDone, nil)),
		ev(events.TypeTurnCompleted, map[string]any{"threadId": "th", "turnId": "t0", "status": "done"}),
		ev(events.TypeTurnCompleted, map[string]any{"threadId": "th", "turnId": "t1", "status": "done"}),
	)
	want := []TurnEvent{{Type: "activity", Text: "Read notes.md"}, {Type: "delta", Text: "Hello "}, {Type: "delta", Text: "there."}, {Type: "delta", Text: "\n\n"}, {Type: "delta", Text: "More."}, {Type: "done", Text: ""}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d: got %v, want %v (all: %v)", i, got[i], want[i], got)
		}
	}
	if !tr.done {
		t.Fatal("not done after turn.completed")
	}
}

func TestTrackerReportsAFailedTurn(t *testing.T) {
	tr := newTracker("th", "c1")
	tr.userItemID = "u1"
	got := collect(tr,
		ev(events.TypeItemUpdated, item("u1", domain.KindUserMessage, "t1", "hi", domain.ItemDone, nil)),
		ev(events.TypeItemCreated, item("e1", domain.KindError, "t1", "The agent is signed out.", domain.ItemDone, nil)),
		ev(events.TypeTurnCompleted, map[string]any{"threadId": "th", "turnId": "t1", "status": "error"}),
	)
	if len(got) != 1 || got[0].Type != "error" || got[0].Text != "The agent is signed out." {
		t.Fatalf("got %v", got)
	}
}

func TestTrackerStopsWhenTheMessageIsCancelled(t *testing.T) {
	tr := newTracker("th", "c1")
	got := collect(tr, ev(events.TypeItemUpdated, item("u1", domain.KindUserMessage, "", "hi", domain.ItemCancelled, map[string]any{"clientId": "c1"})))
	if len(got) != 1 || got[0].Type != "cancelled" || !tr.done {
		t.Fatalf("got %v", got)
	}
}

func TestTokenHasDispatch(t *testing.T) {
	tok, err := Token("key", "secret", Grant{Identity: "user-1", Room: "r", AgentName: AgentName, AgentMetadata: `{"sessionId":"x"}`})
	if err != nil {
		t.Fatal(err)
	}
	var c claims
	parts := splitJWT(t, tok)
	if err := json.Unmarshal(parts, &c); err != nil {
		t.Fatal(err)
	}
	if c.Iss != "key" || c.Sub != "user-1" || !c.Video.RoomJoin || c.Video.Room != "r" || c.RoomConfig == nil || c.RoomConfig.Agents[0].AgentName != AgentName {
		t.Fatalf("claims %+v", c)
	}
}

func splitJWT(t *testing.T, tok string) []byte {
	t.Helper()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts", len(parts))
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestNewsTellsWhatBackgroundTasksBrought(t *testing.T) {
	n := &news{threadID: "th", turns: map[string]*newsTurn{}, forUser: func(id string) bool { return id != "routine" }}
	results := func(id, turn, task string) events.Event {
		return ev(events.TypeItemUpdated, item(id, domain.KindTaskResults, turn, "", domain.ItemDone, domain.TaskResultsData{TaskIDs: []string{task}}))
	}
	say := func(id, turn, text string) events.Event {
		return ev(events.TypeItemUpdated, item(id, domain.KindAssistantMessage, turn, text, domain.ItemDone, nil))
	}
	end := func(turn, status string) events.Event {
		return ev(events.TypeTurnCompleted, map[string]string{"threadId": "th", "turnId": turn, "status": status})
	}
	var got []TurnEvent
	for _, e := range []events.Event{
		results("r0", "", "a"), // still waits
		results("r1", "t1", "a"), results("r1", "t1", "a"),
		say("m1", "t1", "Let me check."),
		ev(events.TypeItemCreated, item("c1", domain.KindToolCall, "t1", "", domain.ItemStreaming, map[string]string{"title": "Read a file"})),
		say("m2", "t1", "The flight is 212 euros."),
		end("t1", "completed"),
		say("m3", "t2", "An ordinary answer."), end("t2", "completed"),
		results("r3", "t3", "routine"), say("m4", "t3", "For the routine."), end("t3", "completed"),
		results("r4", "t4", "b"), end("t4", "cancelled"),
		results("r5", "t5", "b"), ev(events.TypeItemCreated, item("e1", domain.KindError, "t5", "No credit.", domain.ItemDone, nil)), end("t5", "failed"),
	} {
		if out := n.handle(e); out != nil {
			got = append(got, *out)
		}
	}
	if len(got) != 2 || got[0].Type != "result" || strings.TrimSpace(got[0].Text) != "The flight is 212 euros." || got[1].Type != "error" || got[1].Text != "No credit." {
		t.Fatalf("news %+v", got)
	}
	if len(n.turns) != 0 {
		t.Fatalf("turns left: %d", len(n.turns))
	}
}
