package api_test

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/auth"
	"acorn/internal/backup"
	"acorn/internal/domain"
	"acorn/internal/memory"
)

func TestInstructionHistoryOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ann", map[string]any{"instructions": "one"})
	path := "/api/bots/" + b.ID
	h.do("PATCH", path, map[string]any{"instructions": "two"}, 200, nil)
	h.do("PATCH", path, map[string]any{"instructions": "two", "role": "x"}, 200, nil) // no new version
	// Another bot changes them.
	bob := h.createBot("Bob", nil)
	if _, err := h.app.Bots.Update(auth.WithBot(t.Context(), bob.ID), b.ID, domain.BotInput{Instructions: domain.Ptr("three")}); err != nil {
		t.Fatal(err)
	}
	var vs []domain.InstructionVersion
	h.do("GET", path+"/instructions/history", nil, 200, &vs)
	if len(vs) != 3 || vs[0].Text != "three" || vs[0].Author.Kind != "bot" || vs[0].Author.Name != "Bob" ||
		vs[1].Text != "two" || vs[1].Author.Kind != "user" || vs[1].Author.Name != "Test Mac" || vs[2].Text != "one" {
		t.Fatalf("history: %+v", vs)
	}
	var back domain.Bot
	h.do("POST", path+"/instructions/restore", map[string]any{"version": 1}, 200, &back)
	h.do("GET", path+"/instructions/history", nil, 200, &vs)
	if back.Instructions != "one" || len(vs) != 4 || vs[0].RestoredFrom == nil || *vs[0].RestoredFrom != 1 {
		t.Fatalf("restored: %q %+v", back.Instructions, vs[0])
	}
	h.do("POST", path+"/instructions/restore", map[string]any{"version": 99}, 404, nil)
	h.do("GET", "/api/bots/nobody/instructions/history", nil, 404, nil)
}

func TestMemoryReachOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ann", nil)
	for range 4 {
		h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": strings.Repeat("x", 3900), "kind": "core"}, 201, nil)
	}
	var r memory.Reach
	h.do("GET", "/api/bots/"+b.ID+"/memory-reach", nil, 200, &r)
	if len(r.Always) != 3 || len(r.LeftOut) != 1 || r.LeftOut[0].Content == "" || r.LeftOut[0].Size < 3900 || r.Budget != memory.Budget {
		t.Fatalf("reach %+v", r)
	}
	rev := h.app.Memory.Revision(t.Context(), b.ID)
	h.do("PATCH", "/api/memories/"+r.LeftOut[0].ID, map[string]any{"kind": "fact"}, 200, nil)
	h.do("GET", "/api/bots/"+b.ID+"/memory-reach", nil, 200, &r)
	if len(r.LeftOut) != 0 || r.SearchOnly != 1 || h.app.Memory.Revision(t.Context(), b.ID) == rev {
		t.Fatalf("after: %+v", r)
	}
}

func TestFileSearchOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ann", nil)
	home, _ := h.app.Files.EnsureHome(b.Handle)
	_ = os.WriteFile(filepath.Join(home, "plan.md"), []byte("secret garden"), 0o644)
	var r struct {
		Hits []struct{ Path, Snippet string }
	}
	h.do("GET", "/api/files/search?root=bot:"+b.ID+"&q=garden&contents=true", nil, 200, &r)
	if len(r.Hits) != 1 || r.Hits[0].Path != "/plan.md" || r.Hits[0].Snippet != "secret garden" {
		t.Fatalf("hits %+v", r)
	}
}

func TestBackupsOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	var o backup.Overview
	h.do("GET", "/api/backups", nil, 200, &o)
	if o.Backups == nil || o.Settings.Every != "off" || o.Disk == nil || o.NextAt != nil {
		t.Fatalf("start: %+v", o)
	}
	h.do("PATCH", "/api/backups/settings", map[string]any{"every": "daily"}, 200, &o)
	if o.Settings.Keep != 7 || o.NextAt == nil {
		t.Fatalf("settings: %+v", o)
	}
	h.do("PATCH", "/api/backups/settings", map[string]any{"keep": 0}, 400, nil)
	h.do("POST", "/api/backups", nil, 202, nil)
	for i := 0; ; i++ {
		h.do("GET", "/api/backups", nil, 200, &o)
		if len(o.Backups) == 1 && o.Job == nil {
			break
		}
		if i > 200 {
			t.Fatalf("no backup: %+v", o.Last)
		}
		time.Sleep(25 * time.Millisecond)
	}
	id := o.Backups[0].ID
	h.do("POST", "/api/backups/"+id+"/download", map[string]any{"password": "short"}, 400, nil)
	plain := h.do("POST", "/api/backups/"+id+"/download", map[string]any{}, 200, nil)
	if int64(len(plain)) != o.Backups[0].Size {
		t.Fatalf("%d bytes, want %d", len(plain), o.Backups[0].Size)
	}
	locked := h.do("POST", "/api/backups/"+id+"/download", map[string]any{"password": "long enough"}, 200, nil)
	up := func(b []byte, want int, out any) {
		t.Helper()
		req, _ := http.NewRequest("POST", h.srv.URL+"/api/backups/upload", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+h.token)
		h.send(req, want, out)
	}
	var b backup.Backup
	up([]byte("nonsense"), 400, nil)
	up(locked, 201, &b)
	if !b.Locked || b.Kind != "uploaded" {
		t.Fatalf("uploaded: %+v", b)
	}
	h.do("POST", "/api/backups/"+b.ID+"/restore", map[string]any{"confirm": true}, 409, nil)
	h.do("POST", "/api/backups/"+b.ID+"/unlock", map[string]any{"password": "wrong one"}, 400, nil)
	h.do("POST", "/api/backups/"+b.ID+"/unlock", map[string]any{"password": "long enough"}, 200, &b)
	if b.Locked || b.Manifest == nil {
		t.Fatalf("unlocked: %+v", b)
	}
	h.do("DELETE", "/api/backups/"+b.ID, nil, 200, &o)
	if len(o.Backups) != 1 {
		t.Fatalf("%d left", len(o.Backups))
	}
	h.do("DELETE", "/api/backups/..%2Facorn.db", nil, 404, nil)
	h.do("POST", "/api/backups/cancel", nil, 409, nil)
	h.do("GET", "/api/storage", nil, 200, nil)
	// Bots have no way in.
	bot := h.createBot("Ann", nil)
	tok, _ := h.app.Tokens.Token(t.Context(), bot.ID)
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/backups", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("a bot token: %d", resp.StatusCode)
	}
}
