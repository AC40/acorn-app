package usage

import (
	"regexp"
	"strings"
)

// Price is what a model costs in US dollars per million tokens.
// CacheRead and CacheWrite are 0 when the provider has no such price; then
// the input price is used.
type Price struct {
	Input, Output, CacheRead, CacheWrite float64
	// Long is what a call costs when its prompt has more than LongAbove
	// tokens; nil = the same.
	Long      *Price
	LongAbove int64
}

// builtInAsOf is when the table below was last checked. Update both together.
const builtInAsOf = "2026-12-24"

// prices are list prices of the providers' own APIs, keyed by model id,
// with a dash for each dot. Keep this the only place with prices. A model
// that is not here has no cost estimate ("price unknown"), also when its name
// starts like a known one: gpt-5-pro costs ten times as much as gpt-5.
// OpenRouter reports the real cost of each call and needs no entry.
//
// Anthropic: cache writes (5 minutes) cost 1.25× input; cache reads as listed.
// OpenAI: cached input as listed; cache writes cost from GPT-5.6 on. Google:
// cached input as listed.
//
// The list of prices.json (pricelist.go) goes over it when it is newer.
var prices = map[string]Price{
	// Anthropic
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	"claude-mythos-5-2": {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	"claude-fable-5-1":  {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
	"claude-mythos-5-1": {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
	"claude-fable-5":    {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-opus-5":     {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-8":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-7":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-6":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-5":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-1":   {Input: 15, Output: 75, CacheRead: 1.50, CacheWrite: 18.75},
	"claude-opus-4-0":   {Input: 15, Output: 75, CacheRead: 1.50, CacheWrite: 18.75},
	"claude-opus-4":     {Input: 15, Output: 75, CacheRead: 1.50, CacheWrite: 18.75},
	"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	"claude-sonnet-5":   {Input: 2, Output: 10, CacheRead: 0.20, CacheWrite: 2.5},
	"claude-sonnet-4-6": {Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75},
	"claude-sonnet-4-5": {Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75},
	"claude-sonnet-4-0": {Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75},
	"claude-sonnet-4":   {Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75},
	"claude-haiku-5-5": {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125,
		LongAbove: 100_000, Long: &Price{Input: 0.50, Output: 2.50, CacheRead: 0.05, CacheWrite: 0.625}},
	"claude-haiku-4-5": {Input: 1, Output: 5, CacheRead: 0.10, CacheWrite: 1.25},
	"claude-3-5-haiku": {Input: 0.80, Output: 4, CacheRead: 0.08, CacheWrite: 1},

	// OpenAI
	"gpt-6-3-astra": gpt(8, 40, 0.40, 10),
	"gpt-6-2-astra": gpt(8, 40, 0.40, 10),
	"gpt-6-astra":   gpt(10, 50, 1, 12.5),
	"gpt-6-2-sol":   gpt(2, 10, 0.10, 2.5),
	"gpt-6-1-sol":   gpt(2, 10, 0.10, 2.5),
	"gpt-6-sol":     gpt(2, 10, 0.20, 2.5),
	"gpt-6-1-terra": gpt(1, 5, 0.05, 1.25),
	"gpt-6-luna":    gpt(0.10, 0.50, 0.01, 0.125),
	"gpt-5-6":       gpt(5, 30, 0.50, 6.25),
	"gpt-5-6-sol":   gpt(5, 30, 0.50, 6.25),
	"gpt-5-6-terra": gpt(2, 12, 0.20, 2.5),
	"gpt-5-6-luna":  gpt(0.20, 1.20, 0.02, 0.25),
	"gpt-5-5":       gpt(5, 30, 0.50, 0),
	"gpt-5-5-pro":   gpt(30, 180, 0, 0),
	"gpt-5-4":       gpt(2.50, 15, 0.25, 0),
	"gpt-5-4-pro":   gpt(30, 180, 0, 0),
	"gpt-5-4-mini":  {Input: 0.75, Output: 4.50, CacheRead: 0.075},
	"gpt-5-4-nano":  {Input: 0.20, Output: 1.25, CacheRead: 0.02},
	"gpt-5-3-codex": {Input: 1.75, Output: 14, CacheRead: 0.175},
	"gpt-5-2":       {Input: 1.75, Output: 14, CacheRead: 0.175},
	"gpt-5-2-pro":   {Input: 21, Output: 168},
	"gpt-5-nano":    {Input: 0.05, Output: 0.40, CacheRead: 0.005},
	"gpt-5-mini":    {Input: 0.25, Output: 2, CacheRead: 0.025},
	"gpt-5":         {Input: 1.25, Output: 10, CacheRead: 0.125},
	"gpt-4-1-nano":  {Input: 0.10, Output: 0.40, CacheRead: 0.025},
	"gpt-4-1-mini":  {Input: 0.40, Output: 1.60, CacheRead: 0.10},
	"gpt-4-1":       {Input: 2, Output: 8, CacheRead: 0.50},
	"gpt-4o-mini":   {Input: 0.15, Output: 0.60, CacheRead: 0.075},
	"gpt-4o":        {Input: 2.50, Output: 10, CacheRead: 1.25},
	"o4-mini":       {Input: 1.10, Output: 4.40, CacheRead: 0.275},
	"o3-mini":       {Input: 1.10, Output: 4.40, CacheRead: 0.55},
	"o3":            {Input: 2, Output: 8, CacheRead: 0.50},

	// Google
	"gemini-4-carbon":       {Input: 4, Output: 20, CacheRead: 0.20},
	"gemini-4-neon":         {Input: 3, Output: 15, CacheRead: 0.15},
	"gemini-4-hydrogen":     {Input: 1.50, Output: 7.50, CacheRead: 0.075},
	"gemini-helium":         {Input: 1.50, Output: 7.50, CacheRead: 0.075},
	"gemini-3-8-flash":      {Input: 1.50, Output: 7.50, CacheRead: 0.15},
	"gemini-3-7-flash":      {Input: 1.50, Output: 7.50, CacheRead: 0.15},
	"gemini-3-6-flash":      {Input: 1.50, Output: 7.50, CacheRead: 0.15},
	"gemini-3-5-flash":      {Input: 1.50, Output: 7.50, CacheRead: 0.15},
	"gemini-3-5-flash-lite": {Input: 0.30, Output: 2.50, CacheRead: 0.03},
	"gemini-3-1-flash-lite": {Input: 0.25, Output: 1.50, CacheRead: 0.025},
	"gemini-3-1-pro-preview": {Input: 2, Output: 12, CacheRead: 0.20,
		LongAbove: 200_000, Long: &Price{Input: 4, Output: 18, CacheRead: 0.40}},
	"gemini-3-flash-preview": {Input: 0.50, Output: 3, CacheRead: 0.05},
	"gemini-2-5-pro":         {Input: 1.50, Output: 7.50, CacheRead: 0.15},
	"gemini-2-5-flash-lite":  {Input: 0.10, Output: 0.40, CacheRead: 0.01},
	"gemini-2-5-flash":       {Input: 0.30, Output: 2.50, CacheRead: 0.03},
	"gemini-2-0-flash":       {Input: 0.10, Output: 0.40, CacheRead: 0.025},
}

// gpt is a price of OpenAI that doubles for long prompts (output: half more).
func gpt(input, output, cacheRead, cacheWrite float64) Price {
	return Price{Input: input, Output: output, CacheRead: cacheRead, CacheWrite: cacheWrite,
		LongAbove: 272_000, Long: &Price{Input: 2 * input, Output: 1.5 * output, CacheRead: 2 * cacheRead, CacheWrite: 2 * cacheWrite}}
}

// snapshot is the end of a model id that names a dated or numbered build of
// a model, which costs the same as the model: -20251101, -2025-08-07, -001,
// -latest, and @20251101 on Vertex.
var snapshot = regexp.MustCompile(`([-@]\d{8}|-\d{4}-\d{2}-\d{2}|-\d{3}|[-@]latest)$`)

// modelKey is the id of a model as the tables have it: without the provider in
// front ("anthropic/", "models/"), and with a dash for each dot.
func modelKey(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.ReplaceAll(m[strings.LastIndex(m, "/")+1:], ".", "-")
}

// find looks up a model. When a table does not have a build of its own, the
// end of the id does not matter.
func find[T any](table map[string]T, model string) (T, bool) {
	m := modelKey(model)
	v, ok := table[m]
	if !ok {
		v, ok = table[snapshot.ReplaceAllString(m, "")]
	}
	return v, ok
}

// of returns the price of a model.
func (l *Prices) of(model string) (Price, bool) { return find(l.table.Load().prices, model) }

// estimate returns the cost of tokens at the model's list price. input
// excludes cache reads and writes. The tokens may be of several calls, so a
// higher price for long prompts is not counted: use EstimateCall for one call.
func (l *Prices) estimate(model string, input, output, cacheRead, cacheWrite int64) (float64, bool) {
	p, ok := l.of(model)
	if !ok {
		return 0, false
	}
	return p.cost(input, output, cacheRead, cacheWrite), true
}

// EstimateCall is estimate for the tokens of one model call.
func (l *Prices) EstimateCall(model string, input, output, cacheRead, cacheWrite int64) (float64, bool) {
	p, ok := l.of(model)
	if !ok {
		return 0, false
	}
	if p.Long != nil && input+cacheRead+cacheWrite > p.LongAbove {
		p = *p.Long
	}
	return p.cost(input, output, cacheRead, cacheWrite), true
}

func (p Price) cost(input, output, cacheRead, cacheWrite int64) float64 {
	cr, cw := p.CacheRead, p.CacheWrite
	if cr == 0 {
		cr = p.Input
	}
	if cw == 0 {
		cw = p.Input
	}
	return (float64(input)*p.Input + float64(output)*p.Output + float64(cacheRead)*cr + float64(cacheWrite)*cw) / 1e6
}
