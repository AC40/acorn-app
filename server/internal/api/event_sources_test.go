package api_test

import (
	"testing"

	"acorn/internal/appevents"
	"acorn/internal/domain"
)

func TestEventSourcesAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Eva", nil)
	var src struct {
		Sources  []appevents.SourceDef `json:"sources"`
		Accounts []domain.EventAccount `json:"accounts"`
	}
	h.do("GET", "/api/event-sources", nil, 200, &src)
	if len(src.Sources) != 2 || src.Accounts == nil {
		t.Fatalf("%+v", src)
	}
	h.do("POST", "/api/event-sources/sample", map[string]any{"botId": b.ID, "event": map[string]any{"source": "email", "events": []string{"message.received"}}}, 400, nil)
	h.do("GET", "/api/event-accounts/none/options", nil, 404, nil)

	acc := domain.MailAccount{ID: "m1", Address: "me@home.test", Auth: domain.MailAuthPassword, IMAP: domain.MailServer{Host: "127.0.0.1", Port: 1}, CreatedAt: domain.Now()}
	if err := h.app.Store.SaveMailAccount(t.Context(), acc, []byte("x")); err != nil {
		t.Fatal(err)
	}
	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Mail", "prompt": "Look.", "enabled": false, "triggers": []map[string]any{{"type": "event",
		"event": map[string]any{"source": "email", "accountId": "m1", "events": []string{"message.received"}}}}}, 201, &r)
	tr := r.Triggers[0]
	if tr.Event == nil || tr.HumanText != "me@home.test: New mail" {
		t.Fatalf("%+v", tr)
	}
	h.do("POST", "/hooks/routines/"+tr.ID, map[string]any{"a": 1}, 404, nil)
	h.do("PUT", "/api/routines/"+r.ID+"/triggers/"+tr.ID+"/signing-secret", map[string]any{"generate": true}, 404, nil)
}
