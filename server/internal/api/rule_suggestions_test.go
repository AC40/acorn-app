package api_test

import (
	"testing"

	"acorn/internal/domain"
)

func TestRuleSuggestionsOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	var xs []domain.RuleSuggestion
	if h.do("GET", "/api/rule-suggestions", nil, 200, &xs); xs == nil || len(xs) != 0 {
		t.Fatalf("%+v", xs)
	}
	h.do("POST", "/api/rule-suggestions/nobody", map[string]any{"accept": true}, 404, nil)
	h.do("POST", "/api/rule-suggestions/nobody", map[string]any{"accept": false}, 404, nil)
}
