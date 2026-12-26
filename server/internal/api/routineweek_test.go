package api_test

import "testing"

func TestRoutineWeek(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Morning", "prompt": "x", "enabled": true,
		"triggers": []map[string]any{{"type": "schedule", "schedule": map[string]any{"type": "cron", "cron": "0 8 * * *", "timezone": "UTC"}}}}, 201, nil)
	var w struct {
		Timezone string
		Runs     []struct{ RoutineID, At string }
		Bands    []any
	}
	h.do("GET", "/api/routines/week", nil, 200, &w)
	if len(w.Runs) < 6 || len(w.Runs) > 7 || w.Runs[0].RoutineID == "" || w.Bands == nil {
		t.Fatalf("%+v", w)
	}
	h.do("GET", "/api/routines/week?start=tomorrow", nil, 400, nil)
	h.do("GET", "/api/routines/week?start=2001-01-01", nil, 400, nil)
	h.do("GET", "/api/routines/week?botId=none", nil, 404, nil)
}
