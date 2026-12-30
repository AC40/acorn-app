package botfile

import (
	"net/url"
	"regexp"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

type hermesProvider struct {
	acorn string
	host  string
}

var (
	hermesOpenRouter = hermesProvider{domain.ProviderOpenRouter, "openrouter.ai"}
	hermesAnthropic  = hermesProvider{domain.ProviderAnthropic, "api.anthropic.com"}
	hermesOpenAI     = hermesProvider{domain.ProviderOpenAI, "api.openai.com"}
	hermesGoogle     = hermesProvider{domain.ProviderGoogle, "generativelanguage.googleapis.com"}
)

var hermesProviders = map[string]hermesProvider{
	"openrouter":       hermesOpenRouter,
	"anthropic":        hermesAnthropic,
	"claude":           hermesAnthropic,
	"claude-code":      hermesAnthropic,
	"openai":           hermesOpenAI,
	"openai-api":       hermesOpenAI,
	"gemini":           hermesGoogle,
	"google":           hermesGoogle,
	"google-gemini":    hermesGoogle,
	"google-ai-studio": hermesGoogle,
}

var hermesModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,199}$`)

func hermesBrain(config string) *domain.Brain {
	section := yamlSection(config, "model")
	id := cmpName(section["default"], section["model"])
	provider, known := hermesProviders[strings.ToLower(section["provider"])]
	if !known || !provider.serves(section["base_url"]) || !hermesModelID.MatchString(id) || HoldsSecret(id) {
		return nil
	}
	maker, name, hasMaker := strings.Cut(id, "/")
	if provider == hermesOpenRouter {
		if !hasMaker {
			return nil
		}
		return &domain.Brain{Kind: runtime.BrainAPI, Provider: provider.acorn, Model: id}
	}
	if hasMaker {
		if hermesProviders[strings.ToLower(maker)] != provider || !hermesModelID.MatchString(name) || strings.Contains(name, "/") {
			return nil
		}
		id = name
	}
	if provider == hermesAnthropic {
		id = strings.ReplaceAll(id, ".", "-")
	}
	return &domain.Brain{Kind: runtime.BrainAPI, Provider: provider.acorn, Model: id}
}

func (p hermesProvider) serves(baseURL string) bool {
	if baseURL == "" {
		return true
	}
	u, err := url.Parse(baseURL)
	return err == nil && strings.EqualFold(u.Hostname(), p.host)
}

func yamlSection(text, name string) map[string]string {
	out := map[string]string{}
	inside, indent := false, ""
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		body := strings.TrimLeft(l, " ")
		if body == "" || body[0] == '#' {
			continue
		}
		before := l[:len(l)-len(body)]
		if before == "" {
			m := yamlScalar.FindStringSubmatch(l)
			inside, indent = m != nil && m[1] == name && yamlValue(m[2]) == "", ""
			continue
		}
		if !inside {
			continue
		}
		if indent == "" {
			indent = before
		}
		if m := yamlScalar.FindStringSubmatch(body); m != nil && before == indent {
			out[m[1]] = yamlValue(yamlValue(m[2]))
		}
	}
	return out
}
