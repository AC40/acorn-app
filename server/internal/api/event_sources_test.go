package api_test

import (
	"strings"
	"testing"

	"acorn/internal/appevents"
	"acorn/internal/domain"
)

func TestEventSourcesAPI(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Eva", nil)
	var src struct {
		Sources  []appevents.SourceDef `json:"sources"`
		Accounts []domain.EventAccount `json:"accounts"`
	}
	h.do("GET", "/api/event-sources", nil, 200, &src)
	if len(src.Sources) != 4 || src.Accounts == nil {
		t.Fatalf("%+v", src)
	}
	var p struct {
		Provider struct{ Name, PasswordURL, Unsupported string }
		Known    bool
	}
	h.do("GET", "/api/event-sources/mail-provider?address=anna@gmail.com", nil, 200, &p)
	if !p.Known || p.Provider.Name != "Gmail" || p.Provider.PasswordURL == "" {
		t.Fatalf("%+v", p)
	}
	for _, in := range []map[string]any{{"source": "email", "address": "anna", "secret": "x"}, {"source": "email", "address": "a@outlook.com", "secret": "x"},
		{"source": "github"}, {"source": "calendar", "secret": "x"}, {"source": "linear", "secretId": "gone"}} {
		h.do("POST", "/api/event-accounts", in, 400, nil)
	}
	acc := domain.EventAccount{ID: "acc1", Source: "github", Name: "octo", CreatedAt: domain.Now()}
	if err := h.app.Store.SaveEventAccount(t.Context(), acc, "tok"); err != nil {
		t.Fatal(err)
	}
	h.do("POST", "/api/event-sources/sample", map[string]any{"botId": b.ID, "event": map[string]any{"source": "github", "events": []string{"issue.opened"}}}, 400, nil)
	h.do("GET", "/api/event-accounts/none/options", nil, 404, nil)

	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Issues", "prompt": "Look.", "enabled": false, "triggers": []map[string]any{{"type": "event",
		"event": map[string]any{"source": "github", "accountId": "acc1", "repos": []string{"a/b"}, "events": []string{"issue.opened"}}}}}, 201, &r)
	tr := r.Triggers[0]
	if tr.Event == nil || !strings.HasPrefix(tr.HumanText, "a/b") || !strings.HasSuffix(tr.Event.URL, "/hooks/events/"+tr.ID) {
		t.Fatalf("%+v", tr)
	}
	h.do("POST", "/hooks/events/"+tr.ID, map[string]any{"a": 1}, 401, nil)
	h.do("POST", "/hooks/events/none", map[string]any{"a": 1}, 404, nil)
	h.do("POST", "/hooks/routines/"+tr.ID, map[string]any{"a": 1}, 404, nil)
	h.do("PUT", "/api/routines/"+r.ID+"/triggers/"+tr.ID+"/signing-secret", map[string]any{"generate": true}, 200, nil)
	h.do("DELETE", "/api/event-accounts/acc1", nil, 204, nil)
	h.do("DELETE", "/api/event-accounts/acc1", nil, 404, nil)
}
