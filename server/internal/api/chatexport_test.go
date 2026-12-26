package api_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestExportThread(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	h.say(b, "hello there")
	base := "/api/threads/" + b.ThreadID + "/export"
	got := string(h.do("GET", base, nil, 200, nil))
	if !strings.HasPrefix(got, "# Chat with Ada\n") || !strings.Contains(got, "**You**") || !strings.Contains(got, "hello there") {
		t.Fatalf("%s", got)
	}
	if zip := h.do("GET", base+"?files=true", nil, 200, nil); !strings.HasPrefix(string(zip), "PK") {
		t.Fatal("no zip")
	}
	if zip := h.do("POST", base, "a pdf", 200, nil); !strings.HasPrefix(string(zip), "PK") {
		t.Fatal("no zip with the PDF")
	}
	h.do("GET", base+"?from="+url.QueryEscape(time.Now().Add(time.Hour).Format(time.RFC3339)), nil, 409, nil)
	h.do("GET", base+"?from=yesterday", nil, 400, nil)
	h.do("GET", "/api/threads/none/export", nil, 404, nil)

	c := h.createBot("Ben", nil)
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"name": "Team", "memberIds": []string{b.ID, c.ID}}, 201, &g)
	h.do("GET", "/api/threads/"+g.ThreadID+"/export", nil, 409, nil)
}
