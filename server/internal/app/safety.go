package app

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/vault"
)

// smallModels are the name parts of small models, the best for a quick
// judgement first.
var smallModels = []string{"haiku", "luna", "helium", "mini", "flash", "nano", "small", "lite"}

// smallEffort is how hard the small model of an agent thinks about a check:
// measured with TestReviewerLive, more is slower and not better.
var smallEffort = map[string]map[string]string{
	"codex-acp":       {"reasoning_effort": "medium"},
	"antigravity-acp": {"thought_level": "low"},
}

// smallBrain picks the small model of a bot's agent or provider: the check
// then uses the sign-in the bot has, and nothing has to be set up.
func (a *App) smallBrain(ctx context.Context, b domain.Brain) domain.Brain {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type model struct{ id, name string }
	var list []model
	switch {
	case b.Kind == "acp" && a.AgentSvc != nil:
		ms, err := a.AgentSvc.Models(ctx, b.AgentID, false)
		if err != nil {
			return b
		}
		for _, m := range ms {
			list = append(list, model{m.ID, m.Name})
		}
	case b.Kind == "api" && a.ProviderSvc != nil:
		ms, err := a.ProviderSvc.Models(ctx, b.Provider, false)
		if err != nil {
			return b
		}
		for _, m := range ms {
			// A provider of many makers has dozens of "mini": stay with
			// names that are known to follow instructions well.
			if b.Provider == domain.ProviderOpenRouter && !strings.HasPrefix(m.ID, "anthropic/") && !strings.HasPrefix(m.ID, "openai/") && !strings.HasPrefix(m.ID, "google/") {
				continue
			}
			list = append(list, model{m.ID, m.Name})
		}
	}
	for _, part := range smallModels {
		for _, m := range list {
			if hasWord(m.id, part) || hasWord(m.name, part) {
				return domain.Brain{Kind: b.Kind, AgentID: b.AgentID, Provider: b.Provider, Model: m.id, Options: maps.Clone(smallEffort[b.AgentID])}
			}
		}
	}
	return b
}

// hasWord looks for a whole word: "mini" is not in "gemini".
func hasWord(s, word string) bool {
	return slices.Contains(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), word)
}

// scrubAll removes the value of every secret from a text: the check and the
// list of decisions never hold one.
func scrubAll(st *store.Store) func(context.Context, string) string {
	return func(ctx context.Context, text string) string {
		ctx = context.WithoutCancel(ctx)
		all, err := st.Secrets(ctx)
		if err != nil || len(all) == 0 {
			return text
		}
		set := map[string]string{}
		for _, s := range all {
			if v, err := st.SecretValue(ctx, s.ID, time.Time{}); err == nil {
				set[s.Name] = v
			}
		}
		return vault.NewScrubber(set).String(text)
	}
}
