package api_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
)

// A webhook call is answered 202 at once; its run gets the request after
// the prompt, shows in the history and can be stopped.
func TestRoutineWebhookHistoryAndStop(t *testing.T) {
	t.Parallel()
	release := make(chan struct{}, 4)
	h := newHarness(t, fakeruntime.Gate(release))
	b := h.createBot("Hooky", nil)

	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "On deploy", "prompt": "Check the deploy.",
		"triggers": []map[string]any{{"type": "webhook"}}, "enabled": true}, 201, &r)
	if len(r.Triggers) != 1 || r.Triggers[0].Type != domain.TriggerWebhook || r.HumanSchedule != "Webhook" {
		t.Fatalf("routine %+v", r)
	}
	tid := r.Triggers[0].ID
	// Without a public address the URL is a path on the server.
	if r.Triggers[0].Webhook.URL != "/hooks/routines/"+tid {
		t.Fatalf("url %q", r.Triggers[0].Webhook.URL)
	}
	var keys struct {
		Key           string  `json:"key"`
		SigningSecret *string `json:"signingSecret"`
	}
	h.do("GET", "/api/routines/"+r.ID+"/triggers/"+tid+"/key", nil, 200, &keys)
	if !strings.HasPrefix(keys.Key, "acw_") || keys.SigningSecret != nil {
		t.Fatalf("keys %+v", keys)
	}

	hook := func(key, body string, want int) map[string]string {
		req, _ := http.NewRequest("POST", h.srv.URL+"/hooks/routines/"+tid+"?env=prod", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		var out map[string]string
		if want == 202 {
			h.send(req, want, &out)
		} else {
			h.send(req, want, nil)
		}
		return out
	}
	hook("", `{}`, 401)
	hook("acw_nope", `{}`, 401)
	first := hook(keys.Key, `{"service":"web","version":"1.2"}`, 202)
	if first["runId"] == "" || first["status"] != "running" {
		t.Fatalf("202 body %v", first)
	}
	second := hook(keys.Key, `{"service":"api"}`, 202)

	// The first run is working (the gate holds it), with the request after the prompt.
	h.until("the prompt", func() bool { return h.fake.Last() != nil && len(h.fake.Last().Prompts()) == 1 })
	p := fakeruntime.PromptText(h.fake.Last().Prompts()[0])
	for _, want := range []string{"started by a webhook call", "Check the deploy.", "POST /hooks/routines/" + tid + "?env=prod", `"service": "web"`} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, keys.Key) {
		t.Error("the prompt shows the key")
	}

	var runs []domain.RoutineRun
	h.do("GET", "/api/routines/"+r.ID+"/runs", nil, 200, &runs)
	if len(runs) != 2 || runs[0].ID != second["runId"] || runs[1].ID != first["runId"] || runs[0].Trigger != "webhook" ||
		runs[0].Status != domain.RunRunning || domain.Deref(runs[1].Detail) != "JSON, 33 B" {
		t.Fatalf("runs %+v", runs)
	}
	var list []domain.Routine
	h.do("GET", "/api/routines", nil, 200, &list)
	if len(list) != 1 || !list[0].Running {
		t.Fatalf("not running: %+v", list)
	}

	// Stop the waiting run: it leaves the queue. Then the running one.
	var stopped domain.RoutineRun
	h.do("POST", "/api/routines/"+r.ID+"/runs/"+second["runId"]+"/stop", nil, 200, &stopped)
	if stopped.Status != domain.RunError || domain.Deref(stopped.Reason) != "Stopped before it started." {
		t.Fatalf("stopped queued %+v", stopped)
	}
	h.do("POST", "/api/routines/"+r.ID+"/runs/"+first["runId"]+"/stop", nil, 200, nil)
	h.until("the run to stop", func() bool {
		h.do("GET", "/api/routines/"+r.ID+"/runs", nil, 200, &runs)
		return runs[1].Status == domain.RunError
	})
	if domain.Deref(runs[1].Reason) != "Stopped." || runs[1].ItemID == nil {
		t.Fatalf("stopped running %+v", runs[1])
	}
	h.do("POST", "/api/routines/"+r.ID+"/runs/"+first["runId"]+"/stop", nil, 409, nil)

	// Off: 409; and 404 for an unknown hook.
	h.do("PATCH", "/api/routines/"+r.ID, map[string]any{"enabled": false}, 200, nil)
	hook(keys.Key, `{}`, 409)
	req, _ := http.NewRequest("POST", h.srv.URL+"/hooks/routines/nope", nil)
	req.Header.Set("X-Acorn-Key", keys.Key)
	h.send(req, 404, nil)

	// Rate limit: on again; 30 calls a minute, then 429 with Retry-After.
	h.do("PATCH", "/api/routines/"+r.ID, map[string]any{"enabled": true}, 200, nil)
	for i := 0; i < 27; i++ { // 3 calls above counted already
		hook(keys.Key, `{}`, 202)
	}
	req, _ = http.NewRequest("POST", h.srv.URL+"/hooks/routines/"+tid, nil)
	req.Header.Set("X-Acorn-Key", keys.Key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestRoutineRunsNow(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Fil", nil)
	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": b.Handle, "name": "Daily", "prompt": "Say hi",
		"triggers": []map[string]any{{"type": "schedule", "schedule": map[string]any{"type": "cron", "cron": "0 9 * * *", "timezone": "Europe/Berlin"}}}, "enabled": true}, 201, &r)
	if r.HumanSchedule != "Every day at 09:00 (Europe/Berlin)" || r.NextRunAt == nil || r.BotID != b.ID {
		t.Fatalf("routine %+v", r)
	}
	h.do("POST", "/api/routines/"+r.ID+"/run", nil, 202, nil)
	items := h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))
	if items[0].Kind != domain.KindRoutineRun || !strings.Contains(domain.Deref(items[1].Text), "routine \"Daily\"") {
		t.Fatalf("routine items %s / %q", items[0].Kind, domain.Deref(items[1].Text))
	}
	var runs []domain.RoutineRun
	h.until("the run to end", func() bool {
		h.do("GET", "/api/routines/"+r.ID+"/runs", nil, 200, &runs)
		return len(runs) == 1 && runs[0].Status == domain.RunOK
	})
	if runs[0].ItemID == nil {
		t.Fatalf("runs %+v", runs)
	}
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Bad", "prompt": "x",
		"triggers": []map[string]any{{"type": "schedule", "schedule": map[string]any{"type": "cron", "cron": "nope"}}}}, 400, nil)
}

// A client may be older than the server: what it still sends and the server
// has no use for is left out, never a reason to refuse the request. And it
// may know a routine only by its schedule.
func TestOlderClientsKeepWorking(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Fil", nil)
	h.do("PATCH", "/api/devices/me", map[string]any{"name": "Phone", "pushToken": "abc"}, 200, nil)
	var r map[string]any
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Daily", "prompt": "Say hi", "schedule": nil,
		"triggers": []map[string]any{{"type": "webhook"}, {"type": "schedule", "schedule": map[string]any{"type": "cron", "cron": "0 9 * * *"}}}}, 201, &r)
	if s, _ := r["schedule"].(map[string]any); s["cron"] != "0 9 * * *" {
		t.Fatalf("schedule %v", r["schedule"])
	}
}
