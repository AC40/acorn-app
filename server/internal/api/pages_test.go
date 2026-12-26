package api_test

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/pages"
)

func TestPagesOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Writer", nil)
	o := h.createBot("Other", nil)
	ctx := context.Background()
	p, _, err := h.app.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Open deals", Content: "# Deals\n\nNone yet."})
	if err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= 3; i++ {
		if _, _, err := h.app.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "deals", Title: "Open deals", Content: "# Deals\n\n" + strings.Repeat("deal ", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := h.app.Pages.Write(ctx, pages.WriteInput{BotID: o.ID, Name: "menu", Title: "Lunch menu", Format: "html", Content: "<p>Soup</p>"}); err != nil {
		t.Fatal(err)
	}

	var list []domain.Page
	h.do("GET", "/api/pages", nil, 200, &list)
	if len(list) != 2 || list[0].Name != "menu" || list[0].Content != nil || list[0].Excerpt != "Soup" || list[1].Version != 3 {
		t.Fatalf("list %+v", list)
	}
	h.do("GET", "/api/pages?botId="+b.Handle, nil, 200, &list)
	if len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("by bot %+v", list)
	}
	h.do("GET", "/api/pages?q=lunch", nil, 200, &list)
	if len(list) != 1 || list[0].Name != "menu" {
		t.Fatalf("by title %+v", list)
	}
	h.do("GET", "/api/pages?botId=nobody", nil, 404, nil)

	var got domain.Page
	h.do("GET", "/api/pages/"+p.ID, nil, 200, &got)
	if got.Content == nil || !strings.Contains(*got.Content, "deal deal deal") || got.Excerpt == "" || got.Size != len(*got.Content) {
		t.Fatalf("get %+v", got)
	}
	var vs []domain.PageVersion
	h.do("GET", "/api/pages/"+p.ID+"/versions", nil, 200, &vs)
	if len(vs) != 3 || vs[0].Version != 3 || vs[0].Content != nil || vs[2].Source != "write" {
		t.Fatalf("versions %+v", vs)
	}
	var v domain.PageVersion
	h.do("GET", "/api/pages/"+p.ID+"/versions/1", nil, 200, &v)
	if v.Content == nil || *v.Content != "# Deals\n\nNone yet." {
		t.Fatalf("version 1 %+v", v)
	}
	h.do("GET", "/api/pages/"+p.ID+"/versions/9", nil, 404, nil)

	h.do("POST", "/api/pages/"+p.ID+"/restore", map[string]any{"version": 1}, 200, &got)
	if got.Version != 4 || got.UpdatedBy != "user" || got.Excerpt != "Deals\nNone yet." {
		t.Fatalf("restore %+v", got)
	}
	h.do("POST", "/api/pages/"+p.ID+"/restore", map[string]any{"version": 0}, 400, nil)
	h.do("POST", "/api/pages/"+p.ID+"/restore", map[string]any{"version": 99}, 404, nil)

	h.do("DELETE", "/api/pages/"+p.ID, nil, 204, nil)
	h.do("GET", "/api/pages/"+p.ID, nil, 404, nil)
	h.do("DELETE", "/api/pages/"+p.ID, nil, 404, nil)

	// A deleted bot's pages are gone from the API.
	h.do("DELETE", "/api/bots/"+o.ID, nil, 204, nil)
	h.do("GET", "/api/pages", nil, 200, &list)
	if len(list) != 0 {
		t.Fatalf("after bot delete %+v", list)
	}
}
