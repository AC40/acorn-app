package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/runtime"
	"acorn/internal/skills"
)

const apiSkill = "---\nname: haiku\ndescription: Answer in a haiku.\n---\n\nWrite 5-7-5.\n"

func TestSkillsAPI(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/acme/limerick/SKILL.md" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("---\nname: limerick\ndescription: Answer in a limerick.\n---\nAABBA.\n"))
	}))
	defer srv.Close()
	h := newHarnessWith(t, nil, app.Options{SkillsClient: srv.Client()})
	sub, _, _, _ := h.app.Bus.Subscribe(0, 4096)
	defer sub.Close()

	var list []skills.Skill
	h.do("GET", "/api/skills", nil, 200, &list)
	if len(list) != 0 {
		t.Fatalf("list %+v", list)
	}
	var sk skills.Skill
	h.do("POST", "/api/skills", map[string]any{"content": apiSkill}, 201, &sk)
	if sk.Name != "haiku" || sk.Description != "Answer in a haiku." || sk.Source != "user" || !strings.HasSuffix(sk.Path, "/skills/haiku") {
		t.Fatalf("created %+v", sk)
	}
	b := h.do("POST", "/api/skills", map[string]any{"content": apiSkill}, 409, nil)
	if !strings.Contains(string(b), `"skill_exists"`) {
		t.Fatalf("duplicate %s", b)
	}
	h.do("POST", "/api/skills", map[string]any{"content": "---\nname: Bad Name\ndescription: x\n---\n"}, 400, nil)
	h.do("POST", "/api/skills", map[string]any{"content": "---\nname: ok\n---\n"}, 400, nil)
	h.do("POST", "/api/skills", map[string]any{}, 400, nil)

	var full skills.WithContent
	h.do("GET", "/api/skills/haiku", nil, 200, &full)
	if full.Content != apiSkill || full.Name != "haiku" {
		t.Fatalf("get %+v", full)
	}
	h.do("PUT", "/api/skills/haiku", map[string]any{"content": strings.Replace(apiSkill, "5-7-5", "five seven five", 1)}, 200, &sk)
	h.do("GET", "/api/skills/haiku", nil, 200, &full)
	if !strings.Contains(full.Content, "five seven five") {
		t.Fatalf("after put %q", full.Content)
	}
	h.do("PUT", "/api/skills/haiku", map[string]any{"content": strings.Replace(apiSkill, "name: haiku", "name: other", 1)}, 400, nil)
	h.do("PUT", "/api/skills/missing", map[string]any{"content": strings.Replace(apiSkill, "name: haiku", "name: missing", 1)}, 404, nil)

	// By URL, over https only.
	h.do("POST", "/api/skills", map[string]any{"url": srv.URL + "/acme/limerick/SKILL.md"}, 201, &sk)
	if sk.Name != "limerick" {
		t.Fatalf("by url %+v", sk)
	}
	h.do("POST", "/api/skills", map[string]any{"url": srv.URL + "/nothing"}, 400, nil)
	h.do("POST", "/api/skills", map[string]any{"url": strings.Replace(srv.URL, "https", "http", 1) + "/acme/limerick/SKILL.md"}, 400, nil)

	h.do("GET", "/api/skills", nil, 200, &list)
	if len(list) != 2 || list[0].Name != "haiku" || list[1].Name != "limerick" {
		t.Fatalf("list %+v", list)
	}
	h.do("DELETE", "/api/skills/haiku", nil, 204, nil)
	h.do("GET", "/api/skills/haiku", nil, 404, nil)
	h.do("DELETE", "/api/skills/haiku", nil, 404, nil)

	var actions []string
	timeout := time.After(time.Second)
	for len(actions) < 4 {
		select {
		case ev := <-sub.C:
			if ev.Type == events.TypeSkillsChanged {
				var d map[string]string
				_ = json.Unmarshal(ev.Data, &d)
				actions = append(actions, d["name"]+":"+d["action"])
			}
		case <-timeout:
			t.Fatalf("events %v", actions)
		}
	}
	if strings.Join(actions, ",") != "haiku:created,haiku:updated,limerick:created,haiku:deleted" {
		t.Fatalf("events %v", actions)
	}
}

func TestCommandsAndMentionsAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.fake.Commands = []runtime.Command{{Name: "compact", Description: "Compact the context"},
		{Name: "review", Description: "Review changes", Hint: domain.Ptr("what to review")}}
	bot := h.createBot("Cody", nil)

	// Before the agent ever ran there is nothing to show.
	b := h.do("GET", "/api/bots/"+bot.ID+"/commands", nil, 200, nil)
	if strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("before: %s", b)
	}
	h.do("GET", "/api/bots/nobody/commands", nil, 404, nil)

	var it domain.Item
	h.do("POST", "/api/threads/"+bot.ThreadID+"/messages", map[string]any{"text": "hi @Cody",
		"mentions": []map[string]any{{"kind": "bot", "id": bot.ID, "label": "Cody"}}}, 201, &it)
	var d domain.UserMessageData
	if err := json.Unmarshal(it.Data, &d); err != nil || len(d.Mentions) != 1 || d.Mentions[0].Label != "Cody" {
		t.Fatalf("mentions %s", it.Data)
	}
	h.waitItems(bot.ThreadID, hasKind(domain.KindTurnSummary, 1))

	b = h.do("GET", "/api/bots/"+bot.ID+"/commands", nil, 200, nil)
	want := `[{"name":"compact","description":"Compact the context","hint":null},{"name":"review","description":"Review changes","hint":"what to review"}]`
	if strings.TrimSpace(string(b)) != want {
		t.Fatalf("commands %s", b)
	}

	h.do("POST", "/api/threads/"+bot.ThreadID+"/messages", map[string]any{"text": "x",
		"mentions": []map[string]any{{"kind": "planet", "id": "x", "label": "x"}}}, 400, nil)

}
