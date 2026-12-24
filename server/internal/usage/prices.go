package usage

import "strings"

// Price is what a model costs in US dollars per million tokens.
// CacheRead and CacheWrite are 0 when the provider has no such price; then
// the input price is used.
type Price struct {
	Input, Output, CacheRead, CacheWrite float64
}

// PricesAsOf is when the table below was last checked. Update both together.
const PricesAsOf = "2026-12-18"

// prices are list prices of the providers' own APIs, keyed by model id
// prefix (the longest matching prefix wins). Keep this the only place with
// prices. A model that is not here has no cost estimate ("price unknown");
// OpenRouter reports the real cost of each call and needs no entry.
//
// Anthropic: cache writes (5 minutes) cost 1.25× input; cache reads as listed.
// OpenAI: cached input as listed; no write price. Google: cached input as listed.
var prices = map[string]Price{
	// Anthropic
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	"claude-mythos-5-2": {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	"claude-fable-5-1":  {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5},
	"claude-mythos-5-1": {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5},
	"claude-fable-5":    {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-opus-5":     {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-8":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-7":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-6":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-5":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-1":   {Input: 15, Output: 75, CacheRead: 1.50, CacheWrite: 18.75},
	"claude-opus-4":     {Input: 15, Output: 75, CacheRead: 1.50, CacheWrite: 18.75},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	"claude-sonnet-5":   {Input: 2, Output: 10, CacheRead: 0.20, CacheWrite: 2.5},
	"claude-sonnet-4":   {Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125},
	"claude-haiku-4-5":  {Input: 1, Output: 5, CacheRead: 0.10, CacheWrite: 1.25},
	"claude-3-5-haiku":  {Input: 0.80, Output: 4, CacheRead: 0.08, CacheWrite: 1},

	// OpenAI
	"gpt-5-nano":   {Input: 0.05, Output: 0.40, CacheRead: 0.005},
	"gpt-5-mini":   {Input: 0.25, Output: 2, CacheRead: 0.025},
	"gpt-5":        {Input: 1.25, Output: 10, CacheRead: 0.125},
	"gpt-4.1-nano": {Input: 0.10, Output: 0.40, CacheRead: 0.025},
	"gpt-4.1-mini": {Input: 0.40, Output: 1.60, CacheRead: 0.10},
	"gpt-4.1":      {Input: 2, Output: 8, CacheRead: 0.50},
	"gpt-4o-mini":  {Input: 0.15, Output: 0.60, CacheRead: 0.075},
	"gpt-4o":       {Input: 2.50, Output: 10, CacheRead: 1.25},
	"o4-mini":      {Input: 1.10, Output: 4.40, CacheRead: 0.275},
	"o3-mini":      {Input: 1.10, Output: 4.40, CacheRead: 0.55},
	"o3":           {Input: 2, Output: 8, CacheRead: 0.50},

	// Google
	"gemini-2.5-pro":        {Input: 1.25, Output: 10, CacheRead: 0.31},
	"gemini-2.5-flash-lite": {Input: 0.10, Output: 0.40, CacheRead: 0.025},
	"gemini-2.5-flash":      {Input: 0.30, Output: 2.50, CacheRead: 0.075},
	"gemini-2.0-flash":      {Input: 0.10, Output: 0.40, CacheRead: 0.025},
}

// PriceOf returns the price of a model, matched by the longest id prefix.
// Provider prefixes ("anthropic/", "models/") and date suffixes are ignored.
func PriceOf(model string) (Price, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	m = strings.ReplaceAll(m, ".", "-")
	best, bestLen := Price{}, 0
	for k, p := range prices {
		key := strings.ReplaceAll(k, ".", "-")
		if len(key) > bestLen && strings.HasPrefix(m, key) && boundary(m, len(key)) {
			best, bestLen = p, len(key)
		}
	}
	return best, bestLen > 0
}

// boundary reports whether m ends at i or goes on with a separator, so that
// "gpt-5" does not match "gpt-50".
func boundary(m string, i int) bool {
	return i == len(m) || m[i] == '-' || m[i] == '@' || m[i] == ':' || m[i] == '_'
}

// Estimate returns the cost of tokens at the model's list price. input
// excludes cache reads and writes.
func Estimate(model string, input, output, cacheRead, cacheWrite int64) (float64, bool) {
	p, ok := PriceOf(model)
	if !ok {
		return 0, false
	}
	cr, cw := p.CacheRead, p.CacheWrite
	if cr == 0 {
		cr = p.Input
	}
	if cw == 0 {
		cw = p.Input
	}
	c := (float64(input)*p.Input + float64(output)*p.Output + float64(cacheRead)*cr + float64(cacheWrite)*cw) / 1e6
	return c, true
}
