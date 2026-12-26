package threads

import (
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestIsNews(t *testing.T) {
	cases := []struct {
		kind domain.ItemKind
		data string
		want bool
	}{
		{domain.KindUserMessage, "", true},
		{domain.KindAssistantMessage, "", true},
		{domain.KindAssistantMessage, `{"quiet":true}`, false},
		{domain.KindAssistantMessage, `{ "quiet": true }`, false},
		{domain.KindRoutineNotice, `{"quiet":true}`, false},
		{domain.KindAssistantMessage, `{"routine":{"quiet":true}}`, true}, // not about the item
		{domain.KindAssistantMessage, `{}`, true},
		{domain.KindBotMessage, "", true},
		{domain.KindApproval, "", true},
		{domain.KindError, "", true},
		{domain.KindToolCall, "", false},
		{domain.KindRoutineRun, "", false},
		{domain.KindTurnSummary, "", false},
		{domain.KindThinking, "", false},
		{domain.KindFiles, `{"files":[]}`, true},
		{domain.KindPage, `{}`, false},
	}
	for _, c := range cases {
		it := &domain.Item{Kind: c.kind, Data: json.RawMessage(c.data)}
		if got := IsNews(it); got != c.want {
			t.Errorf("IsNews(%s %s) = %v, want %v", c.kind, c.data, got, c.want)
		}
	}
}

func TestValidEmoji(t *testing.T) {
	for _, s := range []string{"👍", "❤️", "😂", "😮", "🙏", "👎", "👀", "✅", "👨‍👩‍👧", "🇩🇪", "1️⃣", "👍🏽"} {
		if !ValidEmoji(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "a", "ok", "1", "👍 ", " ", "x👍", "<b>", "é", strings.Repeat("👍", 20)} {
		if ValidEmoji(s) {
			t.Errorf("%q accepted", s)
		}
	}
}
