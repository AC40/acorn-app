package channels_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/channels"
	"acorn/internal/domain"
)

// reached are the texts of the messages that reached the bot, oldest first.
func (h *harness) reached(bot domain.Bot) (out []string) {
	for _, it := range userMessages(h.items(bot.ThreadID)) {
		out = append(out, domain.Deref(it.Text))
	}
	return out
}

// pause turns a channel off, runs f and turns it on again.
func (h *harness) pause(c channels.Channel, f func()) {
	h.t.Helper()
	h.do("PATCH", "/api/channels/"+c.ID, map[string]any{"enabled": false}, 200, nil)
	f()
	h.do("PATCH", "/api/channels/"+c.ID, map[string]any{"enabled": true}, 200, nil)
}

// question asks the user something in the bot's name and returns the card.
func (h *harness) question(bot domain.Bot, text string) (<-chan approvals.Decision, slackSent) {
	h.t.Helper()
	done := make(chan approvals.Decision, 1)
	go func() {
		done <- h.app.Approvals.Ask(context.Background(), approvals.Request{BotID: bot.ID, Kind: approvals.KindQuestion, Title: text,
			Options: []domain.ApprovalOption{{ID: "reply", Kind: "text"}}})
	}()
	waitFor(h.t, "the card "+text, func() bool { return h.said(text) == 1 })
	return done, h.slackCard()
}

// The history cannot be read after a break. A message that comes in later
// does not hide the ones that were missed.
func TestSlackHistoryThatFailsIsReadLater(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Pal", nil)
	c := h.linkedSlack(bot, nil)
	h.pause(c, func() {
		h.slack.event("U1", "written in the gap", nil)
		h.slack.set(func() { h.slack.fails["conversations.history"] = 1 })
	})
	h.slack.message("U1", "written after it", nil)
	waitFor(t, "the later message", func() bool { return slices.Contains(h.reached(bot), "written after it") })
	waitFor(t, "the missed message", func() bool { return slices.Contains(h.reached(bot), "written in the gap") })
	h.slack.message("U1", "the last one", nil)
	waitFor(t, "the last message", func() bool { return slices.Contains(h.reached(bot), "the last one") })
	if got := h.reached(bot); len(got) != 3 {
		t.Fatalf("reached the bot: %q", got)
	}
}

// Slack hands the history over in pages, the newest first, and puts previews
// at the links in it. All of it is what the user wrote.
func TestSlackCatchesUpWithAllThatWasMissed(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Pal", nil)
	c := h.linkedSlack(bot, nil)
	before := h.slack.message("U1", "where the thread begins", nil)
	waitFor(t, "an answer", func() bool { return h.said("where the thread begins") == 1 })
	h.slack.set(func() { h.slack.page = 3 })
	want := []string{"where the thread begins"}
	h.pause(c, func() {
		for i := range 8 {
			text := fmt.Sprintf("number %d", i)
			h.slack.event("U1", text, nil)
			want = append(want, text)
		}
		h.slack.event("U1", "see <https://example.com/a>", nil)
		h.slack.event("U1", "said in a thread", map[string]any{"thread_ts": before})
		h.slack.event("U2", "from a stranger", map[string]any{"thread_ts": before, "channel": "D1"})
	})
	want = append(want, "see https://example.com/a", "said in a thread")
	waitFor(t, "all of it", func() bool { return len(h.reached(bot)) >= len(want) })
	got := h.reached(bot) // the engine decides on the order of what comes during a turn
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("reached the bot: %q", got)
	}
	for _, it := range userMessages(h.items(bot.ThreadID)) {
		if strings.Contains(string(it.Data), "forwarded") {
			t.Fatalf("counts as the words of others: %s", it.Data)
		}
	}
}

// Slack was told that a press has arrived, so it does not come again. It
// counts, also when the settings of the channel change just then.
func TestSlackPressBehindALongMessageCounts(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	c := h.linkedSlack(bot, map[string]any{"sendApprovals": true})
	done := make(chan approvals.Decision, 1)
	go func() {
		done <- h.app.Approvals.Ask(context.Background(), approvals.Request{BotID: bot.ID, Kind: "execute", Title: "Run", Preview: "make"})
	}()
	card := h.slackCard()
	h.cardKept(card)
	begun, release := make(chan struct{}, 1), make(chan struct{})
	h.slack.set(func() {
		h.slack.onPost = func(s slackSent) {
			if strings.Contains(s.Text, "No background tasks") {
				begun <- struct{}{}
				<-release
			}
		}
	})
	h.slack.message("U1", "tasks", nil)
	<-begun
	_, values := card.buttons()
	h.slack.press("U1", card.TS, values["Allow once"])
	patched := make(chan struct{})
	go func() {
		defer close(patched)
		h.do("PATCH", "/api/channels/"+c.ID, map[string]any{"name": "Work"}, 200, nil)
	}()
	waitFor(t, "the change", func() bool { h.slack.mu.Lock(); defer h.slack.mu.Unlock(); return h.slack.conn["A1"] == nil })
	close(release)
	waitFor(t, "the decision", func() bool { return len(done) == 1 })
	if d := <-done; !d.Allowed {
		t.Fatalf("%+v", d)
	}
	<-patched
}

// The first connection of a channel lasts for hours after the user linked
// their account on it. What was answered in that time does not come again.
func TestSlackTakesNothingTwiceAfterALongFirstConnection(t *testing.T) {
	h := newHarness(t)
	c := h.linkedSlack(h.createBot("Pal", nil), nil)
	const many = 210 // more than the messages that a channel remembers one by one
	for i := range many {
		m := h.slack.event("U1", "tasks", nil)
		h.slack.frame(map[string]any{"type": "events_api", "envelope_id": fmt.Sprint("many-", i), "payload": map[string]any{"event": m}})
	}
	waitFor(t, "all answers", func() bool { return h.said("No background tasks") == many })
	h.pause(c, func() {})
	h.slack.message("U1", "the last one", nil)
	waitFor(t, "the last answer", func() bool { return h.said("the last one") == 1 })
	if n := h.said("No background tasks"); n != many {
		t.Fatalf("%d answers to %d messages", n, many)
	}
}

// The user links their account once more. The card is still in the chat, and a
// reply to it is still most likely the secret.
func TestSlackSecretStaysOutAfterLinkingAgain(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	c := h.linkedSlack(bot, map[string]any{"sendApprovals": true})
	done := make(chan approvals.Decision, 1)
	go func() {
		done <- h.app.Approvals.Ask(context.Background(), approvals.Request{BotID: bot.ID, Kind: approvals.KindSecretRequest, Tool: "secret_request",
			Title: "Give GH_TOKEN", SecretRequest: &domain.SecretAsk{Name: "GH_TOKEN"}})
	}()
	card := h.slackCard()
	h.cardKept(card)
	_, values := card.buttons()
	h.slack.press("U1", card.TS, values["Not now"])
	<-done
	h.do("POST", "/api/channels/"+c.ID+"/link", nil, 200, &c)
	h.slack.message("U1", "link "+*c.Slack.LinkCode, nil)
	waitFor(t, "the link", func() bool { return h.said("Linked to Acorn") == 2 })
	h.slack.message("U1", "ghp_verysecret", map[string]any{"thread_ts": card.TS})
	h.slack.message("U1", "the message behind", nil)
	waitFor(t, "the answer", func() bool { return h.said("the message behind") == 1 })
	if h.said("I did not pass that on") != 1 || slices.Contains(h.reached(bot), "ghp_verysecret") {
		t.Fatalf("reached the bot: %q", h.reached(bot))
	}
}

// The vault secret of a channel gets the token of another app. The direct
// message with the user is not there.
func TestSlackTokenOfAnotherAppInTheVault(t *testing.T) {
	h := newHarness(t)
	c := h.linkedSlack(h.createBot("Pal", nil), nil)
	h.pause(c, func() {
		for name, value := range map[string]string{c.Slack.BotTokenSecret: secondBotToken, c.Slack.AppTokenSecret: secondAppToken} {
			x, err := h.app.Store.Secret(context.Background(), name)
			if err == nil {
				err = h.app.Store.UpdateSecret(context.Background(), x, &value)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	})
	waitFor(t, "the link is gone", func() bool {
		c := h.channel(c.ID)
		return c.Status.State == channels.StateNeedsLink && c.Slack.User == nil
	})
}

// cardKept waits until Acorn knows the message of a card.
func (h *harness) cardKept(card slackSent) {
	h.t.Helper()
	waitFor(h.t, "card kept", func() bool {
		all, _ := h.app.Store.SettingsWithPrefix(context.Background(), "chanappr:")
		for _, v := range all {
			if strings.Contains(v, card.TS) {
				return true
			}
		}
		return false
	})
}

// Slack gives each message to one of the connections of an app, so two
// channels on one app would take each other's messages.
func TestSlackAppServesOneChannel(t *testing.T) {
	h := newHarness(t)
	bot, other := h.createBot("Pal", nil), h.createBot("Other", nil)
	h.linkedSlack(bot, nil)
	create := func(botToken, appToken string, status int) string {
		return string(h.do("POST", "/api/channels", map[string]any{"kind": "slack", "botId": other.ID,
			"slack": map[string]any{"botToken": botToken, "appToken": appToken}}, status, nil))
	}
	if b := create(h.slack.botToken, h.slack.appToken, 400); !strings.Contains(b, "already") {
		t.Fatal(b)
	}
	create(secondBotToken, secondAppToken, 201)
}

// Another program is connected to the same app, again and again.
func TestSlackSaysThatAnotherProgramUsesTheApp(t *testing.T) {
	h := newHarness(t)
	c := h.linkedSlack(h.createBot("Pal", nil), nil)
	h.slack.set(func() { h.slack.others = 1 })
	again := func() {
		n := h.slack.connections()
		h.slack.frame(map[string]any{"type": "disconnect", "reason": "refresh_requested"})
		waitFor(t, "a new connection", func() bool { return h.slack.connections() > n })
	}
	again()
	again()
	waitFor(t, "the note", func() bool { return strings.Contains(domain.Deref(h.channel(c.ID).Status.Message), "Another program") })
	h.slack.set(func() { h.slack.others = 0 })
	again()
	waitFor(t, "all is well", func() bool { return h.channel(c.ID).Status.State == channels.StateConnected })
}

// The tokens of two apps: each is good, but they do not belong together.
func TestSlackTokensOfTwoApps(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Pal", nil)
	var c channels.Channel
	h.do("POST", "/api/channels", map[string]any{"kind": "slack", "botId": bot.ID,
		"slack": map[string]any{"botToken": h.slack.botToken, "appToken": secondAppToken}}, 201, &c)
	h.slack.message("U1", "link "+*c.Slack.LinkCode, map[string]any{"channel": "D1-A2"})
	waitFor(t, "the reason", func() bool {
		return strings.Contains(domain.Deref(h.channel(c.ID).Status.Message), "belong to different Slack apps")
	})
}

// Slack takes long to answer one channel. The others go on.
func TestSlackSlowCardHoldsNobodyElse(t *testing.T) {
	h := newHarness(t)
	slow, quick := h.createBot("Slow", nil), h.createBot("Quick", nil)
	h.linkedSlack(quick, map[string]any{"sendApprovals": true})
	var c channels.Channel
	h.do("POST", "/api/channels", map[string]any{"kind": "slack", "botId": slow.ID,
		"slack": map[string]any{"botToken": secondBotToken, "appToken": secondAppToken, "sendApprovals": true}}, 201, &c)
	h.slack.message("U1", "link "+*c.Slack.LinkCode, map[string]any{"channel": "D1-A2"})
	waitFor(t, "link", func() bool { return h.channel(c.ID).Slack.User != nil })

	done, card := h.question(quick, "Tea or coffee?")
	h.cardKept(card)
	begun, release := make(chan struct{}, 1), make(chan struct{})
	h.slack.set(func() {
		h.slack.onPost = func(s slackSent) {
			if s.Channel == "D1-A2" {
				begun <- struct{}{}
				<-release
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.app.Approvals.Ask(ctx, approvals.Request{BotID: slow.ID, Kind: "execute", Title: "Run", Preview: "make"})
	<-begun
	defer close(release)
	h.slack.message("U1", "Tea", map[string]any{"thread_ts": card.TS})
	waitFor(t, "the answer", func() bool { return len(done) == 1 })
}

// "Stop" is a command, but in the thread of a question it is the answer.
func TestSlackStopCanBeAnAnswer(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	h.linkedSlack(bot, map[string]any{"sendApprovals": true})
	done, card := h.question(bot, "Go on or stop?")
	h.slack.message("U1", "Stop", map[string]any{"thread_ts": card.TS})
	h.slack.message("U1", "tasks", nil) // messages are taken in order: this one last
	waitFor(t, "the message behind", func() bool { return h.said("No background tasks") == 1 })
	if h.said("Nothing is running.") != 0 {
		t.Fatal("the answer was taken as a command")
	}
	if d := <-done; d.Answer != "Stop" {
		t.Fatalf("%+v", d)
	}
}

// Files count as an answer, with words or without.
func TestFilesAnswerAQuestion(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	h.linkedSlack(bot, map[string]any{"sendApprovals": true})
	h.slack.set(func() { h.slack.files["/files/plan.txt"] = []byte("the plan") })
	for question, text := range map[string]string{"Which plan?": "Here it is", "Which other one?": ""} {
		done, card := h.question(bot, question)
		h.slack.message("U1", text, map[string]any{"thread_ts": card.TS, "subtype": "file_share", "files": []any{
			map[string]any{"name": "plan.txt", "mimetype": "text/plain", "size": 8, "url_private_download": h.slack.srv.URL + "/files/plan.txt"},
			map[string]any{"name": "doc", "is_external": true}}})
		waitFor(t, "the answer to "+question, func() bool { return len(done) == 1 })
		if d := <-done; d.Answer != text || len(d.Attachments) != 1 || d.Attachments[0].Name != "plan.txt" {
			t.Fatalf("%+v", d)
		}
	}
	waitFor(t, "the notes", func() bool { return h.said("doc is only a link") == 2 })
}

func TestTelegramFilesAnswerAQuestion(t *testing.T) {
	h := newHarness(t)
	bot := h.createBot("Asker", nil)
	h.linkedTelegram(bot, map[string]any{"sendApprovals": true})
	h.tg.mu.Lock()
	h.tg.files["files/ph1.jpg"] = []byte("\xff\xd8\xff\xe0 fake jpeg")
	h.tg.mu.Unlock()
	done := make(chan approvals.Decision, 1)
	go func() {
		done <- h.app.Approvals.Ask(context.Background(), approvals.Request{BotID: bot.ID, Kind: approvals.KindQuestion, Title: "Which one?",
			Options: []domain.ApprovalOption{{ID: "reply", Kind: "text"}}})
	}()
	waitFor(t, "the card", func() bool { return len(h.tg.cards(chat)) == 1 })
	card := h.tg.cards(chat)[0]
	waitFor(t, "card kept", func() bool {
		all, _ := h.app.Store.SettingsWithPrefix(context.Background(), "chanappr:")
		return len(all) == 1
	})
	h.tg.message(chat, "", map[string]any{"caption": "This one", "photo": []map[string]any{{"file_id": "ph1"}},
		"reply_to_message": map[string]any{"message_id": card.MessageID, "text": card.Text, "chat": map[string]any{"id": chat}}})
	waitFor(t, "the answer", func() bool { return len(done) == 1 })
	if d := <-done; d.Answer != "This one" || len(d.Attachments) != 1 || d.Attachments[0].MimeType != "image/jpeg" {
		t.Fatalf("%+v", d)
	}
}
