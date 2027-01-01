package approvals

import (
	"testing"

	"acorn/internal/domain"
)

func TestHarmlessAsksWhenTheRulesCannotBeRead(t *testing.T) {
	svc, st, b := newService(t)
	req := Request{BotID: b.ID, Kind: KindAcorn, Server: "acorn", Tool: "routine_delete", Class: domain.ToolClass{Effect: domain.Deletes}}
	if d := svc.CheckHarmless(t.Context(), req); !d.Allowed {
		t.Fatalf("%+v", d)
	}
	st.Close()
	if d := svc.CheckHarmless(t.Context(), req); d.Allowed {
		t.Errorf("allowed without the rules: %+v", d)
	}
}
