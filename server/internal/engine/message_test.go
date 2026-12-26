package engine_test

import (
	"sync"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
)

// An app that hears nothing sends a message again. In a side chat, too, two
// that come at the same moment are one message.
func TestSideMessageSentTwiceCountsOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	side, _, err := e.eng.AskSide(e.ctx, b.ID, engine.MessageInput{Text: "first"})
	if err != nil {
		t.Fatal(err)
	}
	e.waitFor("the first answer", func() bool {
		items, _ := e.store.ItemsByKind(e.ctx, side.ThreadID, []domain.ItemKind{domain.KindTurnSummary}, 0, 1)
		return len(items) == 1
	})
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			it, err := e.eng.MessageSide(e.ctx, side.ID, engine.MessageInput{Text: "second", ClientID: "c1", Prepared: true, Others: "A mail"})
			if err != nil {
				t.Error(err)
			}
			ids[i] = it.ID
		})
	}
	wg.Wait()
	items, err := e.store.ItemsByKind(e.ctx, side.ThreadID, []domain.ItemKind{domain.KindUserMessage}, 0, 20)
	if err != nil || len(items) != 2 {
		t.Fatalf("%d messages, %v", len(items), err)
	}
	for _, id := range ids {
		if id != items[1].ID {
			t.Errorf("one call got the item %s, not %s", id, items[1].ID)
		}
	}
	if d := decodeData[domain.UserMessageData](t, items[1]); !d.Prepared || d.Others != "A mail" {
		t.Errorf("what the message says about its words is lost: %+v", d)
	}
}
