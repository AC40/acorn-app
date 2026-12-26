package usage

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"acorn/internal/httpx"
)

func TestCallsAreCountedOnce(t *testing.T) {
	ctx := context.Background()
	x := newSpending(t)
	x.set(`{"botId":"ada","limitUsd":1}`)
	call := Call{ID: "vs_1", BotID: "ada", BotName: "ADA", Started: x.now}
	uses := func(part float64) []CallUse {
		n := func(v float64) int64 { return int64(v * part) }
		return []CallUse{
			{Kind: "stt", Model: "scribe_v3_live", Seconds: 3600 * part},
			{Kind: "tts", Model: "eleven_flash_v2_5", Characters: n(10_000)},
			// Of many calls: the higher price for one long prompt is not meant.
			{Kind: "llm", Model: "anthropic/claude-haiku-5.5", InputTokens: n(1_000_000), CacheReadTokens: n(200_000), OutputTokens: n(100_000)},
			{Kind: "llm", Model: "somebody/unknown", InputTokens: n(100)},
			{Kind: "stt", Model: "silent"},
		}
	}
	for _, part := range []float64{0.5, 1, 1} { // each report replaces the one before
		if err := x.RecordCall(ctx, call, uses(part)); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := x.Report(ctx, Query{Range: RangeMonth})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.ByProvider) != 1 || rep.ByProvider[0].ID != CallsID || rep.ByProvider[0].Name != "Voice calls" || rep.VoicePricesAsOf == "" {
		t.Fatalf("%+v", rep.ByProvider)
	}
	g := rep.ByProvider[0]
	want := 0.27 + 0.40 + 0.08 + 0.002 + 0.05
	if math.Abs(g.CostUSD-want) > 1e-9 || !g.CostEstimated || g.AudioSeconds != 3600 || g.Characters != 10_000 || g.Turns != 0 || g.UnpricedTurns != 1 || g.TotalTokens != 1_100_100 {
		t.Errorf("want $%v, got %+v", want, g.Totals)
	}
	if rep.ByModel[0].Name != "Flash v2.5 (speaking)" || len(rep.ByModel) != 4 {
		t.Errorf("%+v", rep.ByModel)
	}
	// Known spending: the note at 80 % comes, and a new call may not start.
	if len(x.notes) != 1 || x.stops("ada", 0) != "goes on" {
		t.Errorf("%q", x.notes)
	}
	if err := x.RecordCall(ctx, Call{ID: "vs_2", BotID: "ada", Started: x.now.Add(time.Hour)}, uses(1)); err != nil {
		t.Fatal(err)
	}
	if x.stops("ada", 0) != "own" {
		t.Error("the second call does not count")
	}
	if rep, _ = x.Report(ctx, Query{Range: RangeMonth}); rep.ByProvider[0].AudioSeconds != 7200 {
		t.Errorf("%+v", rep.ByProvider[0])
	}
}

// Every voice and talker the settings offer has a price.
func TestCallPrices(t *testing.T) {
	l := builtIn(t)
	for _, u := range []CallUse{
		{Kind: "tts", Model: "eleven_turbo_v2_5"}, {Kind: "tts", Model: "eleven_multilingual_v2"},
		{Kind: "stt", Model: "gpt-live-transcribe"}, {Kind: "tts", Model: "gpt-realtime-2.1-mini"}, {Kind: "tts", Model: "kokoro", Own: true},
		{Kind: "llm", Model: "openai/gpt-6-luna"}, {Kind: "llm", Model: "google/gemini-helium"}, {Kind: "llm", Model: "qwen/qwen3.8-27b"}, {Kind: "llm", Model: "gpt-6-luna"},
	} {
		if _, ok := l.ofCall(u, 0); !ok {
			t.Errorf("no price for %s", u.Model)
		}
	}
}

// A use that nobody can count must show up in the log of the voice worker, not
// be missing from the costs.
func TestAReportThatCannotBeCountedIsRefused(t *testing.T) {
	x := newSpending(t)
	call := Call{ID: "vs_1", BotID: "ada", BotName: "ADA", Started: x.now}
	good := CallUse{Kind: Hears, Model: "scribe_v3_live", Seconds: 60}
	for _, bad := range []CallUse{
		{Kind: "video", Model: "x", Characters: 5},
		{Model: "x", Characters: 5},
		{Kind: Speaks, Model: "eleven_flash_v2_5", Characters: -5},
		{Kind: Hears, Model: "scribe_v3_live", Seconds: -1},
		{Kind: Hears, Model: "scribe_v3_live", Seconds: math.NaN()},
		{Kind: Talks, Model: "gpt-6-luna", InputTokens: 5, OutputTokens: -1},
	} {
		var e *httpx.Error
		if err := x.RecordCall(t.Context(), call, []CallUse{good, bad}); !errors.As(err, &e) || e.Code != "invalid_input" {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if rep, err := x.Report(t.Context(), Query{Range: RangeMonth}); err != nil || rep.Totals.AudioSeconds != 0 {
		t.Errorf("half of a bad report was taken: %+v %v", rep.Totals, err)
	}
}
