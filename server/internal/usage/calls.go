package usage

import (
	"context"
	"fmt"
	"time"

	"acorn/internal/httpx"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

// What voice calls use: speech in and out at ElevenLabs or OpenAI, and the fast model
// that talks. The voice worker counts it and reports the sums of the call so
// far, again and again; each report replaces the one before. Nobody reports a
// cost, so all of it is estimated.

// Calls are a provider of their own on the Usage page, whoever bills them.
const CallsID = "voice-calls"

// voicePricesAsOf is when the tables below were last checked, at
// https://elevenlabs.io/pricing/api and
// https://developers.openai.com/api/docs/pricing. Update both together. What a plan of
// ElevenLabs includes is not known here and not taken off.
const voicePricesAsOf = "2026-12-25"

// speechPrices are in US dollars per 1,000 characters spoken.
var speechPrices = map[string]float64{
	"eleven_flash_v2_5":      0.04,
	"eleven_turbo_v2_5":      0.04,
	"eleven_multilingual_v2": 0.08,
	// $20 for a million tokens of sound, 20 of them a second, and about 15
	// characters are said in a second.
	"gpt-realtime-2.1-mini": 0.027,
}

// hearingPrices are in US dollars per hour of audio, with the key terms
// ($0.05) that every call sends.
var hearingPrices = map[string]float64{
	"scribe_v3_live":      0.22 + 0.05,
	"gpt-live-transcribe": 0.017 * 60,
}

// talkerPrices are for talkers that prices (prices.go) do not have: this one
// runs only at Cerebras.
var talkerPrices = map[string]Price{
	"qwen/qwen3.8-27b": {Input: 0.99, Output: 1.49, CacheRead: 0.99},
}

// callNames are what the report calls the models that hear and speak.
var callNames = map[string]string{
	"scribe_v3_live":         "Scribe v3 Live (listening)",
	"eleven_flash_v2_5":      "Flash v2.5 (speaking)",
	"eleven_turbo_v2_5":      "Turbo v2.5 (speaking)",
	"eleven_multilingual_v2": "Multilingual v2 (speaking)",
	"gpt-live-transcribe":    "GPT Live Transcribe (listening)",
	"gpt-realtime-2.1-mini":  "GPT Realtime 2.1 mini (speaking)",
}

// Call is a voice call.
type Call struct {
	ID, BotID, BotName string
	Started            time.Time
}

// CallKind is what a model does in a call.
type CallKind string

const (
	Hears  CallKind = "stt"
	Speaks CallKind = "tts"
	Talks  CallKind = "llm" // it thinks of what to say
)

// CallUse is what one model did in a call since it began.
type CallUse struct {
	Kind  CallKind `json:"kind"`
	Model string   `json:"model"`
	// Own: a server of the user did it, so nobody charges for it.
	Own bool `json:"-"`
	// Seconds of audio heard (stt), Characters spoken (tts).
	Seconds    float64 `json:"seconds"`
	Characters int64   `json:"characters"`
	// InputTokens include the cached ones, as in runtime.Usage.
	InputTokens      int64 `json:"inputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
	OutputTokens     int64 `json:"outputTokens"`
}

// problem says what cannot be right in a report ("" = nothing). A use that was
// skipped in silence would be missing from the spending limits.
func (u CallUse) problem() string {
	switch u.Kind {
	case Hears, Speaks, Talks:
	default:
		return fmt.Sprintf("%q is no kind of use in a call.", u.Kind)
	}
	if !(u.Seconds >= 0) || min(u.Characters, u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.OutputTokens) < 0 {
		return "What a call used cannot be less than nothing."
	}
	return ""
}

// ofCall is what a use in a call costs. input leaves out the cached tokens.
func (l *Prices) ofCall(u CallUse, input int64) (float64, bool) {
	if u.Own {
		return 0, true
	}
	switch u.Kind {
	case Hears:
		p, ok := hearingPrices[u.Model]
		return p * u.Seconds / 3600, ok
	case Speaks:
		p, ok := speechPrices[u.Model]
		return p * float64(u.Characters) / 1000, ok
	}
	if p, ok := talkerPrices[u.Model]; ok {
		return p.cost(input, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens), true
	}
	return l.estimate(u.Model, input, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens)
}

// RecordCall stores what a call used so far. It counts towards the spending
// limits, and never ends the call.
func (s *Service) RecordCall(ctx context.Context, c Call, uses []CallUse) error {
	for _, u := range uses {
		if p := u.problem(); p != "" {
			return httpx.Invalid(p, "")
		}
	}
	for _, u := range uses {
		r := store.UsageRecord{ID: c.ID + "/" + string(u.Kind) + "/" + u.Model, At: c.Started.UTC(), BotID: c.BotID, BotName: c.BotName,
			Source: runtime.UseCall, BrainKind: runtime.BrainAPI, Provider: CallsID, Model: u.Model,
			InputTokens: max(0, u.InputTokens-u.CacheReadTokens-u.CacheWriteTokens), OutputTokens: u.OutputTokens,
			CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, AudioSeconds: u.Seconds, Characters: u.Characters}
		if r.InputTokens+r.OutputTokens+r.CacheReadTokens+r.CacheWriteTokens+r.Characters == 0 && r.AudioSeconds == 0 {
			continue
		}
		if usd, ok := s.prices.ofCall(u, r.InputTokens); ok {
			r.CostUSD, r.CostSource = &usd, runtime.CostEstimated
		}
		if err := s.st.PutUsage(ctx, r); err != nil {
			return err
		}
	}
	s.warnSpending(ctx, c.BotID, c.BotName)
	return nil
}
