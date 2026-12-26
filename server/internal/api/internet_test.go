package api_test

import (
	"slices"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/sites"
)

func TestBotInternet(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	path := "/api/bots/" + b.ID
	perms := func(more map[string]any) map[string]any {
		p := map[string]any{"manageBots": false, "useComputer": false, "shell": true, "network": true, "messageBots": false}
		for k, v := range more {
			p[k] = v
		}
		return map[string]any{"permissions": p}
	}
	set := func(more map[string]any) domain.BotPermissions {
		t.Helper()
		h.do("PATCH", path, perms(more), 200, &b)
		return b.Permissions
	}

	for _, bad := range []map[string]any{
		{"internet": "some"},
		{"internet": "sites", "sites": []string{"127.0.0.1"}},
		{"internet": "sites", "sites": []string{"com"}},
		{"internet": "sites", "sites": []string{"localhost"}},
	} {
		h.do("PATCH", path, perms(bad), 400, nil)
	}
	p := set(map[string]any{"internet": "sites", "sites": []string{"https://Example.com/a", "example.com", "*.github.com"}})
	if p.Internet != domain.InternetSites || !p.Network || !slices.Equal(p.Sites, []string{"example.com", "github.com"}) {
		t.Fatalf("%+v", p)
	}
	// An app from before knows the switch only: what it does not send stays.
	if p = set(nil); p.Internet != domain.InternetSites || len(p.Sites) != 2 {
		t.Fatalf("%+v", p)
	}
	if p = set(map[string]any{"network": false}); p.Internet != domain.InternetOff || len(p.Sites) != 2 {
		t.Fatalf("%+v", p)
	}

	var st sites.State
	h.do("GET", path+"/internet", nil, 200, &st)
	if st.Brain == nil || st.Commands || st.Why == "" { // the test server has no sandbox
		t.Fatalf("%+v", st)
	}
	h.do("GET", "/api/bots/nobody/internet", nil, 404, nil)
}
