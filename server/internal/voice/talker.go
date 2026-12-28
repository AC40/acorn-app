package voice

import (
	"context"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/native"
)

const TalkerOff = "off"

type Talker struct {
	ID        string   `json:"id"`
	BaseURL   string   `json:"baseUrl"`
	APIKey    string   `json:"apiKey"`
	Model     string   `json:"model"`
	Fallbacks []string `json:"fallbacks"`
	Hosts     []string `json:"hosts"`
}

type TalkerChoice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Available   bool   `json:"available"`

	provider  string
	model     string
	fallbacks []string
	hosts     []string
}

var Talkers = []TalkerChoice{
	{ID: "openrouter/gpt-6-luna", Name: "GPT-6 Luna", Description: "Fast and the most reliable. OpenRouter.",
		provider: domain.ProviderOpenRouter, model: "openai/gpt-6-luna", fallbacks: []string{"anthropic/claude-haiku-5.5"}},
	{ID: "openrouter/claude-haiku-5.5", Name: "Claude Haiku 5.5", Description: "Fast, warm. OpenRouter.",
		provider: domain.ProviderOpenRouter, model: "anthropic/claude-haiku-5.5", fallbacks: []string{"openai/gpt-6-luna"}},
	{ID: "openrouter/gemini-helium", Name: "Gemini Helium", Description: "A little slower, costs more. OpenRouter.",
		provider: domain.ProviderOpenRouter, model: "google/gemini-helium", fallbacks: []string{"openai/gpt-6-luna"}},
	{ID: "openrouter/qwen3.8-27b", Name: "Qwen 3.8 27B", Description: "Quickest, but makes things up more often. OpenRouter (Cerebras).",
		provider: domain.ProviderOpenRouter, model: "qwen/qwen3.8-27b", hosts: []string{"cerebras"}, fallbacks: []string{"openai/gpt-6-luna"}},
	{ID: "openai/gpt-6-luna", Name: "GPT-6 Luna (OpenAI key)", Description: "Fast and the most reliable. Your OpenAI key.",
		provider: domain.ProviderOpenAI, model: "gpt-6-luna"},
}

func talkerByID(id string) *TalkerChoice {
	for i := range Talkers {
		if Talkers[i].ID == id {
			return &Talkers[i]
		}
	}
	return nil
}

func (s *Service) TalkerChoices(ctx context.Context) []TalkerChoice {
	out := append([]TalkerChoice(nil), Talkers...)
	for i := range out {
		_, key := s.talkerKey(ctx, out[i].provider)
		out[i].Available = key != ""
	}
	return out
}

func (s *Service) talkerKey(ctx context.Context, provider string) (baseURL, key string) {
	p, err := s.d.Store.Provider(ctx, provider)
	if err != nil || !p.Enabled {
		return "", ""
	}
	key, err = s.d.Store.ProviderKey(ctx, provider)
	if err != nil {
		return "", ""
	}
	baseURL = strings.TrimRight(p.BaseURL, "/")
	if baseURL == "" {
		baseURL = native.DefaultOpenAIURL
		if provider == domain.ProviderOpenRouter {
			baseURL = native.DefaultOpenRouterURL
		}
	}
	return baseURL, key
}

func (s *Service) talker(ctx context.Context, setting string) *Talker {
	if setting == TalkerOff {
		return nil
	}
	list := Talkers
	if t := talkerByID(setting); t != nil {
		list = append([]TalkerChoice{*t}, Talkers...)
	}
	for _, t := range list {
		if base, key := s.talkerKey(ctx, t.provider); key != "" {
			return &Talker{ID: t.ID, BaseURL: base, APIKey: key, Model: t.model, Fallbacks: domain.NonNil(t.fallbacks), Hosts: domain.NonNil(t.hosts)}
		}
	}
	return nil
}

type Decider struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
	Model  string `json:"model"`
}

// deciderModel: measured with server/voicelab/called_bench.py on 2026-12-24,
// 105 of 105 lines right, median 0.16 s. GPT-6 Luna: 82 of 91, 0.53 s.
const deciderModel = "typesafe/jev-1.14"

func (s *Service) FollowsTalk(ctx context.Context) bool { return s.decider(ctx) != nil }

func (s *Service) decider(ctx context.Context) *Decider {
	base, key := s.talkerKey(ctx, domain.ProviderOpenRouter)
	if key == "" {
		return nil
	}
	return &Decider{URL: strings.TrimSuffix(base, "/v1") + "/alpha/decisions", APIKey: key, Model: deciderModel}
}
