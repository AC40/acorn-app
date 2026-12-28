package native

import (
	"strings"

	"acorn/internal/domain"
)

// cacheHere is Anthropic's mark. The cache lives for five minutes and each
// read starts them again. An hour would cost twice the input price to write,
// which pays only for users who answer after five minutes again and again.
var cacheHere = &aType{"ephemeral"}

func (o *OpenAICompat) claudeOnOpenRouter(model string) bool {
	return o.Kind == domain.ProviderOpenRouter && strings.Contains(model, "anthropic/")
}

func markOpenRouter(out *oaRequest, oneShot bool) {
	if len(out.Messages) > 0 && out.Messages[0]["role"] == "system" {
		out.Messages[0]["content"] = []map[string]any{{"type": "text", "text": out.Messages[0]["content"], "cache_control": cacheHere}}
	}
	if !oneShot {
		out.Cache = cacheHere
	}
}

// withoutThinking drops the thinking of a history whose start was replaced: a
// model's thinking is valid only after exactly the messages it came from, and
// the API rejects it elsewhere.
func withoutThinking(msgs []Message) []Message {
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		out[i] = Message{Role: m.Role}
		for _, p := range m.Parts {
			if p.Type != "thinking" && p.Type != "redacted_thinking" {
				p.Item = nil // OpenAI refuses an item without the reasoning that led to it
				out[i].Parts = append(out[i].Parts, p)
			}
		}
	}
	return out
}
