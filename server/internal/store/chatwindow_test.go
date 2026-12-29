package store

import (
	"context"
	"testing"
	"time"

	"acorn/internal/domain"
)

func sameSeqs(got []int64, want ...int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestChatWindowItems(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	b := newBot(t, s, "ada")
	other := newBot(t, s, "bob")
	old, now := time.Now().Add(-48*time.Hour), time.Now()
	addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "old question", nil, old)
	addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "old answer", nil, old)
	addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "new question", nil, now)
	addItem(t, s, b, domain.KindToolCall, domain.ItemDone, "", domain.ToolCallData{Title: "Run tests", Status: "failed"}, now)
	addItem(t, s, b, domain.KindToolCall, domain.ItemDone, "", domain.ToolCallData{Title: "Read file", Status: "completed"}, now)
	addItem(t, s, b, domain.KindApproval, domain.ItemDone, "", domain.ApprovalRequest{Title: "Send mail", State: domain.ApprovalDenied}, now)
	addItem(t, s, b, domain.KindApproval, domain.ItemDone, "", domain.ApprovalRequest{Title: "Send mail", State: domain.ApprovalAllowed}, now)
	addItem(t, s, b, domain.KindError, domain.ItemDone, "the brain did not answer", nil, now)
	addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "new answer", nil, now)
	addItem(t, s, other, domain.KindUserMessage, domain.ItemDone, "another chat", nil, now)

	talk := []domain.ItemKind{domain.KindUserMessage, domain.KindAssistantMessage}
	window := func(w ChatWindow) ([]int64, bool) {
		t.Helper()
		items, more, err := s.ChatWindowItems(ctx, b.ThreadID, w)
		if err != nil {
			t.Fatal(err)
		}
		return seqsOf(items), more
	}
	if got, more := window(ChatWindow{Kinds: talk, Limit: 2}); !sameSeqs(got, 3, 9) || !more {
		t.Errorf("the newest two, oldest first: %v more=%v", got, more)
	}
	if got, more := window(ChatWindow{Kinds: talk, Limit: 10}); !sameSeqs(got, 1, 2, 3, 9) || more {
		t.Errorf("the whole chat: %v more=%v", got, more)
	}
	if got, more := window(ChatWindow{Kinds: talk, AfterSeq: 1, Limit: 2}); !sameSeqs(got, 2, 3) || !more {
		t.Errorf("after a #seq: %v more=%v", got, more)
	}
	if got, _ := window(ChatWindow{Kinds: talk, Since: now.Add(-time.Hour), Limit: 10}); !sameSeqs(got, 3, 9) {
		t.Errorf("since a time: %v", got)
	}
	if got, _ := window(ChatWindow{OnlyProblems: true, Limit: 10}); !sameSeqs(got, 4, 6, 8) {
		t.Errorf("problems: %v", got)
	}

	acts, err := s.ChatActivitySince(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ChatActivity{}
	for _, a := range acts {
		by[a.BotID] = a
	}
	if a := by[b.ID]; a.UserMessages != 1 || a.Problems != 3 || a.NewestSeq != 9 || a.LastUserAt.IsZero() {
		t.Errorf("activity of ada: %+v", a)
	}
	if a := by[other.ID]; a.UserMessages != 1 || a.Problems != 0 || a.NewestSeq != 1 {
		t.Errorf("activity of bob: %+v", a)
	}
	acts, _ = s.ChatActivitySince(ctx, now.Add(time.Hour))
	for _, a := range acts {
		if a.UserMessages != 0 || a.Problems != 0 || !a.LastUserAt.IsZero() || a.NewestSeq == 0 {
			t.Errorf("a quiet chat still names its newest #seq: %+v", a)
		}
	}
}

func TestSearchTheChatsOfOtherBots(t *testing.T) {
	s := openTest(t)
	ada, bob, cyd := newBot(t, s, "ada"), newBot(t, s, "bob"), newBot(t, s, "cyd")
	old, now := time.Now().Add(-48*time.Hour), time.Now()
	addItem(t, s, ada, domain.KindUserMessage, domain.ItemDone, "my own invoice", nil, now)
	addItem(t, s, bob, domain.KindUserMessage, domain.ItemDone, "the invoice of bob", nil, old)
	addItem(t, s, cyd, domain.KindUserMessage, domain.ItemDone, "the invoice of cyd", nil, now)

	bots := func(f SearchFilter) map[string]bool {
		out := map[string]bool{}
		for _, h := range search(t, s, "invoice", f) {
			out[h.BotID] = true
		}
		return out
	}
	if got := bots(SearchFilter{ChatsOfBotsBut: ada.ID}); len(got) != 2 || got[ada.ID] {
		t.Errorf("all chats but the own one: %v", got)
	}
	if got := bots(SearchFilter{ChatsOfBotsBut: ada.ID, Since: now.Add(-time.Hour)}); len(got) != 1 || !got[cyd.ID] {
		t.Errorf("since a time: %v", got)
	}
}
