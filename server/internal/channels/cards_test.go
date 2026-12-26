package channels_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

func TestTelegramCardsOfNewKinds(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	h.linkedTelegram(bot, map[string]any{"sendApprovals": true})
	n := 0
	ask := func(r approvals.Request) (<-chan approvals.Decision, tgSent) {
		t.Helper()
		r.BotID = bot.ID
		ch := make(chan approvals.Decision, 1)
		go func() { ch <- h.app.Approvals.Ask(context.Background(), r) }()
		n++
		var card tgSent
		waitFor(t, "card", func() bool {
			k := 0
			for _, s := range h.tg.sentTo(chat) {
				if len(s.Keyboard) > 0 {
					k++
					card = s
				}
			}
			return k == n
		})
		// The server keeps the card when Telegram has it: nobody replies faster.
		waitFor(t, "card kept", func() bool {
			all, _ := h.app.Store.SettingsWithPrefix(context.Background(), "chanappr:")
			for _, v := range all {
				if strings.Contains(v, fmt.Sprintf(`"message":"%d"`, card.MessageID)) {
					return true
				}
			}
			return false
		})
		return ch, card
	}
	labels := func(s tgSent) string {
		var out []string
		for _, row := range s.Keyboard {
			for _, b := range row {
				out = append(out, b["text"].(string))
			}
		}
		return strings.Join(out, ",")
	}
	reply := func(card tgSent, text string) {
		h.tg.message(chat, text, map[string]any{"reply_to_message": map[string]any{"message_id": card.MessageID, "text": card.Text, "chat": map[string]any{"id": chat}}})
	}
	edited := func(card tgSent, want string) {
		t.Helper()
		waitFor(t, "card shows "+want, func() bool {
			for _, e := range h.tg.editsOf() {
				if e.MessageID == card.MessageID && strings.Contains(e.Text, want) {
					return true
				}
			}
			return false
		})
	}
	opts := func(ns ...string) (out []domain.ApprovalOption) {
		for i, name := range ns {
			out = append(out, domain.ApprovalOption{ID: "option_" + string(rune('1'+i)), Name: name, Kind: "answer"})
		}
		return out
	}

	// Several questions: one line each, numbers or words.
	ch, card := ask(approvals.Request{Kind: approvals.KindQuestion, Title: "2 questions", Options: []domain.ApprovalOption{{ID: "reply", Kind: "text"}},
		Questions: []domain.Question{{ID: "q1", Text: "Which days?", Multiple: true, Options: opts("Mon", "Tue", "Wed")}, {ID: "q2", Text: "Where <there>?", Options: []domain.ApprovalOption{}}}})
	if labels(card) != "Dismiss" || !strings.Contains(card.Text, "2) Tue") || !strings.Contains(card.Text, "&lt;there&gt;") {
		t.Fatalf("%s\n%s", labels(card), card.Text)
	}
	reply(card, "1, 3\nAt home")
	if d := <-ch; d.Answer != "Which days? — Mon, Wed\nWhere <there>? — At home" {
		t.Fatalf("%q", d.Answer)
	}
	edited(card, "Mon, Wed")

	// A secret: never by reply, and the text must not reach the bot.
	ch, card = ask(approvals.Request{Kind: approvals.KindSecretRequest, Tool: "secret_request", Title: "Give GH_TOKEN", Reason: "To read the repo",
		SecretRequest: &domain.SecretAsk{Name: "GH_TOKEN", Label: "GitHub token"}})
	if labels(card) != "Not now" || !strings.Contains(card.Text, "Open Acorn") || !strings.Contains(card.Text, "To read the repo") {
		t.Fatalf("%s\n%s", labels(card), card.Text)
	}
	refused := func(k int) {
		t.Helper()
		waitFor(t, "refusal", func() bool {
			c := 0
			for _, s := range h.tg.sentTo(chat) {
				if strings.Contains(s.Text, "did not pass that on") {
					c++
				}
			}
			return c == k
		})
	}
	reply(card, "ghp_hunter2")
	refused(1)
	h.tg.callback(chat, card.MessageID, card.Keyboard[0][0]["callback_data"].(string))
	if d := <-ch; d.Allowed {
		t.Fatalf("%+v", d)
	}
	edited(card, "Not now")
	reply(card, "ghp_hunter2") // the card has ended: still not for the bot
	refused(2)
	for _, it := range h.items(bot.ThreadID) {
		if strings.Contains(domain.Deref(it.Text)+string(it.Data), "hunter2") {
			t.Fatal("the secret reached the thread")
		}
	}

	// A command: what "always" covers, or no such button.
	ch, card = ask(approvals.Request{Kind: "execute", Title: "Run", Preview: "git push origin main", Reason: "Publish"})
	if labels(card) != "Allow once,Always allow,Deny" || !strings.Contains(card.Text, "covers: Only this command") || !strings.Contains(card.Text, "Open until") {
		t.Fatalf("%s\n%s", labels(card), card.Text)
	}
	h.do("POST", "/api/approvals/"+h.pendingID(), map[string]any{"decision": "deny", "note": "Not on a Friday"}, 200, nil)
	<-ch
	edited(card, "Denied: Not on a Friday")
	ch, card = ask(approvals.Request{Kind: "execute", Title: "Run", Preview: "echo $(id)"})
	if labels(card) != "Allow once,Deny" {
		t.Fatalf("%s", labels(card))
	}
	h.do("POST", "/api/approvals/"+h.pendingID(), map[string]any{"decision": "allow_once"}, 200, nil)
	<-ch
}

func (h *harness) pendingID() string {
	h.t.Helper()
	var ps []domain.ApprovalRequest
	if h.do("GET", "/api/approvals?state=pending", nil, 200, &ps); len(ps) != 1 {
		h.t.Fatalf("%d pending", len(ps))
	}
	return ps[0].ID
}

// A card that cannot be sent is not silent: the user still learns that a bot
// waits.
func TestTelegramTellsOfACardItDoesNotTake(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	h.linkedTelegram(bot, map[string]any{"sendApprovals": true})
	h.tg.mu.Lock()
	h.tg.noCards = true
	h.tg.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.app.Approvals.Ask(ctx, approvals.Request{BotID: bot.ID, Kind: "execute", Title: "Run", Preview: "make"})
	waitFor(t, "the note", func() bool { return h.tg.got(chat, "Asker needs your approval. Open Acorn") == 1 })
}

// A finger can be faster than the note that Acorn makes of a sent card. The
// request stays open, with its buttons.
func TestTelegramPressBeforeTheCardIsKept(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	h.linkedTelegram(bot, map[string]any{"sendApprovals": true})
	other := int64(777002)
	h.linkAnother(other)
	var once sync.Once
	h.tg.mu.Lock()
	// The first chat has its card. While the second one waits for its own, a
	// button comes in from there that Acorn does not know yet.
	h.tg.onSend = func(s tgSent) {
		if s.ChatID == other && len(s.Keyboard) > 0 {
			once.Do(func() {
				h.tg.callback(other, s.MessageID, s.Keyboard[0][0]["callback_data"].(string))
				waitFor(t, "an answer to the press", func() bool { return len(h.tg.answersOf()) == 1 })
			})
		}
	}
	h.tg.mu.Unlock()
	done := make(chan approvals.Decision, 1)
	go func() {
		done <- h.app.Approvals.Ask(context.Background(), approvals.Request{BotID: bot.ID, Kind: "execute", Title: "Run", Preview: "make"})
	}()
	waitFor(t, "cards", func() bool { return len(h.tg.cards(chat)) == 1 && len(h.tg.cards(other)) == 1 })
	waitFor(t, "cards kept", func() bool {
		all, _ := h.app.Store.SettingsWithPrefix(context.Background(), "chanappr:")
		for _, v := range all {
			return strings.Count(v, `"message"`) == 2
		}
		return false
	})
	card := h.tg.cards(chat)[0]
	h.tg.callback(chat, card.MessageID, card.Keyboard[0][0]["callback_data"].(string))
	if d := <-done; !d.Allowed {
		t.Fatalf("%+v", d)
	}
	for _, e := range h.tg.editsOf() {
		if !strings.Contains(e.Text, "Allowed once") {
			t.Fatalf("an open card was closed: %+v", e)
		}
	}
}

// A long question still makes a card.
func TestTelegramLongQuestions(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	h.linkedTelegram(bot, map[string]any{"sendApprovals": true})
	for i, c := range []struct{ questions, options, size int }{{1, 4, 2000}, {4, 4, 400}, {40, 10, 300}} {
		var qs []domain.Question
		for q := 0; q < c.questions; q++ {
			var opts []domain.ApprovalOption
			for o := 0; o < c.options; o++ {
				opts = append(opts, domain.ApprovalOption{ID: fmt.Sprint("o", o), Name: strings.Repeat("option & ", c.size/9), Kind: "answer"})
			}
			qs = append(qs, domain.Question{ID: fmt.Sprint("q", q), Text: strings.Repeat("why <so> long ", c.size/14), Options: opts})
		}
		ctx, cancel := context.WithCancel(context.Background())
		go h.app.Approvals.Ask(ctx, approvals.Request{BotID: bot.ID, Kind: approvals.KindQuestion, Title: "Questions", Questions: qs, Options: []domain.ApprovalOption{{ID: "reply", Kind: "text"}}})
		waitFor(t, "card", func() bool { return len(h.tg.cards(chat)) == i+1 })
		card := h.tg.cards(chat)[i]
		if !strings.Contains(card.Text, "Open Acorn") {
			t.Errorf("%d: does not say that there is more: %s", i, card.Text)
		}
		cancel()
	}
}
