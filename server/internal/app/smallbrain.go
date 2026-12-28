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

var smallNames = []string{"haiku", "luna", "helium", "mini", "flash", "lite", "small", "nano"}

var otherUses = []string{"audio", "realtime", "transcribe", "tts", "image", "search", "embedding", "live", "codex"}

var smallEffort = map[string]map[string]string{
	"codex-acp":       {"reasoning_effort": "medium"},
	"antigravity-acp": {"thought_level": "low"},
}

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

func writesText(provider string, m domain.ModelInfo) bool {
	if maker, _, _ := strings.Cut(m.ID, "/"); provider == domain.ProviderOpenRouter && !slices.Contains([]string{"anthropic", "openai", "google"}, maker) {
		return false
	}
	return !slices.ContainsFunc(wordsOf(m), func(w string) bool { return slices.Contains(otherUses, w) })
}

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

func nameWords(s string) []string { return wordRE.FindAllString(strings.ToLower(s), -1) }

func wordsOf(m domain.ModelInfo) []string { return append(nameWords(m.ID), nameWords(m.Name)...) }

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
