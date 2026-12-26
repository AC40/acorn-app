package api_test

import (
	"testing"

	"acorn/internal/domain"
)

func TestRulePreviewOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	var p domain.RulePreview
	h.do("POST", "/api/approval-rules/preview", map[string]any{"match": map[string]any{"kind": "execute", "pattern": "ls *"}, "end": "never heard of"}, 200, &p)
	if p.Days != 30 || p.Matched != 0 || p.Requests == nil {
		t.Fatalf("%+v", p)
	}
	h.do("POST", "/api/approval-rules/preview", map[string]any{"botId": "nobody", "match": map[string]any{}}, 400, nil)
	var rs []domain.ApprovalRule
	if h.do("GET", "/api/approval-rules?ended=1", nil, 200, &rs); len(rs) != 0 {
		t.Fatal("the preview made a rule")
	}
}
