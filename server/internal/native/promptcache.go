package native

import (
	"strings"

	"acorn/internal/domain"
)

// Prompt cache. A provider reads the start of a request from its cache as
// long as it is the same, byte for byte, as in an earlier request: tools,
// then the system prompt, then the messages. So within a session the tools
// and the system prompt never change, messages are only added at the end, and
// a side question (a summary) sends the same start.
//
// OpenAI, Google and most models on OpenRouter do this by themselves. Claude
// has to be told where a cached start may end. Acorn marks three places: after
// the tools (the same when a session opens again with new memories), after the
// system prompt, and after the newest message, which the next request reads.

// cacheHere is Anthropic's mark. The cache lives for five minutes and each
// read starts them again. An hour would cost twice the input price to write,
// which pays only for users who answer after five minutes again and again.
var cacheHere = &aType{"ephemeral"}

// claudeOnOpenRouter: OpenRouter passes the marks on to Claude models.
func (o *OpenAICompat) claudeOnOpenRouter(model string) bool {
	return o.Kind == domain.ProviderOpenRouter && strings.Contains(model, "anthropic/")
}

// markOpenRouter marks a chat completions body for Claude. The mark at the
// top level goes along with the newest message.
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
