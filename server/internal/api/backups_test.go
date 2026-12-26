package api_test

import (
	"bytes"
	"net/http"
	"testing"

	"acorn/internal/backup"
)

func TestBackupsOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	// The room on the machine that runs the test does not count.
	h.app.Backups.Disk = func(string) (backup.Disk, error) {
		return backup.Disk{Total: 100 << 30, Free: 90 << 30, WarnBelow: 5 << 30, Level: backup.DiskOK}, nil
	}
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
	h.until("the backup", func() bool {
		o.Job = nil
		h.do("GET", "/api/backups", nil, 200, &o)
		return len(o.Backups) == 1 && o.Job == nil
	})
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
	h.send(h.request(tok, "GET", "/api/backups", nil), 401, nil)
}
