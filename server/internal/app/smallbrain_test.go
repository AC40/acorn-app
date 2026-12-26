package app

import (
	"testing"

	"acorn/internal/domain"
)

func models(ids ...string) (out []domain.ModelInfo) {
	for _, id := range ids {
		out = append(out, domain.ModelInfo{ID: id})
	}
	return out
}

func TestSmallModel(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		list []domain.ModelInfo
		cur  string
		want string
	}{
		{models("default", "sonnet", "haiku"), "sonnet", "haiku"},
		{models("claude-3-5-haiku-20241022", "claude-haiku-4-5-20251001", "claude-haiku-4-5", "claude-opus-4-8"), "claude-opus-4-8", "claude-haiku-4-5"},
		{models("gpt-4o-mini", "gpt-5.4-mini", "o4-mini", "gpt-5.4-nano"), "gpt-5.4", "gpt-5.4-mini"},
		{models("gpt-6", "gpt-6-mini", "gpt-6-luna"), "gpt-6", "gpt-6-luna"},
		{models("gemini-3-pro", "gemini-3-flash-lite", "gemini-3-flash", "gemini-2.5-flash"), "gemini-3-pro", "gemini-3-flash"},
		{models("openai/gpt-5-mini", "anthropic/claude-haiku-4.5"), "anthropic/claude-opus-4.8", "anthropic/claude-haiku-4.5"},
		{models("openai/gpt-5-mini", "anthropic/claude-haiku-4.5"), "openai/gpt-5", "openai/gpt-5-mini"},
		{models("gpt-5-nano", "gpt-5-mini"), "", "gpt-5-mini"},
		{[]domain.ModelInfo{{ID: "a1", Name: "Opus 5"}, {ID: "a2", Name: "Haiku 5.5"}}, "a1", "a2"},
		{models("gemini-4-neon"), "gemini-4-neon", "gemini-4-neon"},
		{models("llama3:70b"), "llama3:70b", "llama3:70b"},
		{nil, "", ""},
	} {
		if got := smallModel(c.list, c.cur); got != c.want {
			t.Errorf("%v of %s: %q, want %q", c.list, c.cur, got, c.want)
		}
	}
}

func TestOnlyModelsThatWriteTextDoTheSmallWork(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]bool{"gpt-4o-mini": true, "gpt-4o-mini-transcribe": false, "gemini-3-flash-image": false, "x-ai/grok-mini": true} {
		if got := writesText("openai", domain.ModelInfo{ID: id}); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
	for id, want := range map[string]bool{"openai/gpt-5-mini": true, "x-ai/grok-mini": false} {
		if got := writesText(domain.ProviderOpenRouter, domain.ModelInfo{ID: id}); got != want {
			t.Errorf("OpenRouter, %s: %v", id, got)
		}
	}
}
