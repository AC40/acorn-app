package channels

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

func TestOutgoingMailCard(t *testing.T) {
	card := func(text string) (string, []tgButton) {
		p := "To: a@example.org\nSubject: Hi\n\n" + text
		out, kb, _ := approvalText("Pip", domain.ApprovalRequest{ID: "r", Kind: approvals.KindApple, Tool: "mail_send", Title: "Send a mail", Preview: &p}, time.UTC)
		var all []tgButton
		for _, row := range kb.InlineKeyboard {
			all = append(all, row...)
		}
		return out, all
	}
	text, kb := card(strings.Repeat("Hello <b> ", 200))
	if !strings.Contains(text, "To: a@example.org") || strings.Count(text, "Hello &lt;b&gt;") != 200 || len(kb) != 2 || kb[0].Text != "Allow once" {
		t.Fatalf("%v %s", kb, text)
	}
	// 😀 counts twice for Telegram.
	text, kb = card(strings.Repeat("😀", 1800))
	if len(kb) != 1 || kb[0].Text != "Deny" || !strings.Contains(text, "Open Acorn") {
		t.Fatalf("a text that is cut can be allowed: %v", kb)
	}
}
