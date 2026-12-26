package app

import (
	"context"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// smallNames are the name parts of small models, the best for a quick
// judgement first.
var smallNames = []string{"haiku", "luna", "helium", "mini", "flash", "lite", "small", "nano"}

// otherUses are models of a provider with these names that do not write text.
var otherUses = []string{"audio", "realtime", "transcribe", "tts", "image", "search", "embedding", "live", "codex"}

// smallEffort is how hard the small model of an agent thinks about a check:
// measured with TestReviewerLive, more is slower and not better.
var smallEffort = map[string]map[string]string{
	"codex-acp":       {"reasoning_effort": "medium"},
	"antigravity-acp": {"thought_level": "low"},
}

// smallBrain picks the small model of a bot's agent or provider, for the
// safety check and for suggestions: they then use the sign-in the bot has, and
// nothing has to be set up. Without one it keeps the model.
func (a *App) smallBrain(ctx context.Context, b domain.Brain) domain.Brain {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var list []domain.ModelInfo
	var err error
	if b.Kind == runtime.BrainACP {
		list, err = a.AgentSvc.Models(ctx, b.AgentID)
	} else {
		list, err = a.ProviderSvc.Models(ctx, b.Provider)
		list = slices.DeleteFunc(slices.Clone(list), func(m domain.ModelInfo) bool { return !writesText(b.Provider, m) })
	}
	if err != nil {
		a.Opts.Log.Debug("app: no list of models, so a bot's own model does the small work", "agent", b.AgentID, "provider", b.Provider, "err", err)
	}
	b.Model, b.Options = smallModel(list, b.Model), maps.Clone(smallEffort[b.AgentID])
	return b
}

// writesText reports whether a model of a provider can do the small work.
func writesText(provider string, m domain.ModelInfo) bool {
	// A provider of many makers has dozens of "mini": stay with names that are
	// known to follow instructions well.
	if maker, _, _ := strings.Cut(m.ID, "/"); provider == domain.ProviderOpenRouter && !slices.Contains([]string{"anthropic", "openai", "google"}, maker) {
		return false
	}
	return !slices.ContainsFunc(wordsOf(m), func(w string) bool { return slices.Contains(otherUses, w) })
}

// smallModel picks the newest small model of the family of current, else the
// best small one of all, or current when there is none.
func smallModel(list []domain.ModelInfo, current string) string {
	family := ""
	if w := nameWords(path.Base(current)); len(w) > 0 {
		family = w[0]
	}
	best, bestSize, bestSame := current, len(smallNames), false
	for _, m := range list {
		words := wordsOf(m)
		size := slices.IndexFunc(smallNames, func(n string) bool { return slices.Contains(words, n) })
		if size < 0 {
			continue
		}
		same := slices.Contains(words, family)
		if bestSize == len(smallNames) || same && !bestSame ||
			same == bestSame && (size < bestSize || size == bestSize && newer(m.ID, best)) {
			best, bestSize, bestSame = m.ID, size, same
		}
	}
	return best
}

var wordRE = regexp.MustCompile(`[a-z]+|[0-9]+`)

// nameWords are whole words: "mini" is not in "gemini".
func nameWords(s string) []string { return wordRE.FindAllString(strings.ToLower(s), -1) }

func wordsOf(m domain.ModelInfo) []string { return append(nameWords(m.ID), nameWords(m.Name)...) }

// newer compares the numbers in two model names: haiku-4-5 > haiku-3-5. A
// name without its date comes first.
func newer(a, b string) bool {
	x, y := versionOf(a), versionOf(b)
	if c := slices.Compare(x, y); c != 0 {
		return c > 0
	}
	return len(a) < len(b)
}

func versionOf(id string) []int {
	var out []int
	for _, w := range nameWords(id) {
		if n, err := strconv.Atoi(w); err == nil && n < 1000 {
			out = append(out, n)
		}
	}
	return out
}
