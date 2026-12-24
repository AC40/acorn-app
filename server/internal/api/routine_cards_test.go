package api_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestRoutineSuggestionAnswers(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Sug", nil)
	card := func(name string) string {
		in := domain.RoutineInput{BotID: b.ID, Name: name, Prompt: "Do it.", Enabled: true, Notify: domain.NotifyAlways,
			Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 3600}}}}
		it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindRoutineSuggestion, Status: domain.ItemDone, Text: &name,
			Author: domain.Author{Type: domain.AuthorBot, ID: &b.ID},
			Data:   domain.MustJSON(domain.RoutineSuggestionData{Routine: in, WhenText: "Every hour", State: domain.SuggestionOpen})}
		if err := h.app.Writer.Create(t.Context(), &it); err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	var out struct {
		Item    domain.Item     `json:"item"`
		Routine *domain.Routine `json:"routine"`
	}
	id := card("One")
	h.do("POST", "/api/items/"+id+"/routine-suggestion", map[string]any{"action": "maybe"}, 400, nil)
	h.do("POST", "/api/items/"+id+"/routine-suggestion", map[string]any{"action": "add"}, 200, &out)
	if out.Routine == nil || out.Routine.Name != "One" || !out.Routine.Enabled || !strings.Contains(string(out.Item.Data), `"state":"added"`) {
		t.Fatalf("%+v", out)
	}
	h.do("POST", "/api/items/"+id+"/routine-suggestion", map[string]any{"action": "add"}, 409, nil)

	// Edited before adding.
	id = card("Two")
	h.do("POST", "/api/items/"+id+"/routine-suggestion", map[string]any{"action": "add", "routine": map[string]any{"name": "Two B", "prompt": "Other.",
		"enabled": true, "notify": "never", "maxRuns": 3, "triggers": []map[string]any{{"type": "webhook"}}}}, 200, &out)
	if out.Routine.Name != "Two B" || out.Routine.MaxRuns != 3 || out.Routine.BotID != b.ID {
		t.Fatalf("%+v", out.Routine)
	}
	id = card("Three")
	h.do("POST", "/api/items/"+id+"/routine-suggestion", map[string]any{"action": "dismiss"}, 200, &out)

	// The bot reads both answers in the transcript of its next session.
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "hi"}, 201, nil)
	waitFor(t, func() bool { return h.fake.Last() != nil && len(h.fake.Last().Prompts()) == 1 })
	req := h.fake.Last().Prompts()[0]
	if req.Handoff == nil {
		t.Fatal("no transcript for the new session")
	}
	var all string
	for _, m := range req.Handoff.Recent {
		all += m.Text + "\n"
	}
	if !strings.Contains(all, `suggested the routine "Two B"`) || !strings.Contains(all, "the user said no") {
		t.Fatalf("transcript %s", all)
	}

	// Reports: listed and forgotten.
	rid := out.Item.ID
	h.do("GET", "/api/routines/"+rid+"/reports", nil, 404, nil)
	h.do("POST", "/api/items/"+id+"/sign-in/dismiss", nil, 404, nil)
}

func TestRoutineReportsAPI(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Rep", nil)
	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Bills", "prompt": "Look.", "notify": "always", "enabled": true,
		"triggers": []map[string]any{{"type": "webhook"}}, "endsAt": "2099-01-01T00:00:00Z"}, 201, &r)
	h.do("POST", "/api/routines/"+r.ID+"/run", nil, 202, nil)
	var reps []domain.RoutineReport
	waitFor(t, func() bool { h.do("GET", "/api/routines/"+r.ID+"/reports", nil, 200, &reps); return len(reps) == 1 })
	h.do("DELETE", "/api/routines/"+r.ID+"/reports", nil, 204, nil)
	h.do("GET", "/api/routines/"+r.ID+"/reports", nil, 200, &reps)
	if len(reps) != 0 {
		t.Fatal("not forgotten")
	}
	id := r.ID
	r = domain.Routine{} // optional fields that are gone would keep their old value
	h.do("PATCH", "/api/routines/"+id, map[string]any{"endsAt": nil, "beside": true}, 200, &r)
	if r.EndsAt != nil || !r.Beside {
		t.Fatalf("%+v", r.RoutineOptions)
	}
	h.do("PATCH", "/api/routines/"+r.ID, map[string]any{"missed": "later"}, 400, nil)
}
