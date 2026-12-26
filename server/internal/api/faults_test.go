package api_test

import (
	"bytes"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/api"
	"acorn/internal/domain"
	"acorn/internal/skills"
)

// away takes a table out of the database, so that each query of it fails like
// on a broken disk.
func (h *harness) away(table string) {
	h.t.Helper()
	if _, err := h.app.Store.DB().Exec(`ALTER TABLE ` + table + ` RENAME TO ` + table + `_away`); err != nil {
		h.t.Fatal(err)
	}
}

// An app that gets 401 takes it for "signed out" and stops trying. So a
// database that cannot be read for a moment is a fault, and nothing else.
func TestAFaultOfTheDatabaseSignsNobodyOut(t *testing.T) {
	proof := map[string]string{"nonce": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("n", 32)))}
	for _, c := range []struct {
		name, table, method, path string
		body                      any
	}{
		{"a call of an app", "devices", "GET", "/api/bots", nil},
		{"the WebSocket", "devices", "GET", "/api/ws", nil},
		{"who the server is", "devices", "GET", "/api/info", nil},
		{"the proof of the server", "devices", "POST", "/api/prove", proof},
		{"the setting that signs out", "settings", "GET", "/api/bots", nil},
		{"pairing", "pairing_codes", "POST", "/api/pair", map[string]string{"code": "123456", "platform": "ios"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, nil)
			h.away(c.table)
			var e apiErr
			if h.do(c.method, c.path, c.body, 500, &e); e.Error.Code != "internal" {
				t.Errorf("%+v", e)
			}
		})
	}
}

// The same holds for a bot: its token is as good as before.
func TestAFaultOfTheDatabaseIsNoWrongBotToken(t *testing.T) {
	h := newHarness(t, nil)
	token, err := h.app.Tokens.Token(t.Context(), h.createBot("Ada", nil).ID)
	if err != nil {
		t.Fatal(err)
	}
	h.away("bots")
	h.as(token, func() { h.do("GET", "/api/internal/secrets", nil, 500, nil) })
	h.as("", func() { h.do("GET", "/api/internal/secrets", nil, 401, nil) })
}

func TestAFaultOfTheDatabaseIsNoMissingAttachment(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	say := func(want int) {
		h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "Look", "attachments": []map[string]string{{"id": "nope"}}}, want, nil)
	}
	say(400)
	h.away("uploads")
	say(500)
}

// A lost phone does not come in because the setting that keeps it out cannot
// be read, and the page of the setting does not say "never".
func TestTheTimeUntilSignOutIsNeverGuessed(t *testing.T) {
	h := newHarness(t, nil)
	h.do("PUT", "/api/device-settings", map[string]any{"signOutAfterDays": 30}, 200, nil)
	if err := h.app.Store.SetSetting(t.Context(), "devices_sign_out_days", "a lot"); err != nil {
		t.Fatal(err)
	}
	h.do("GET", "/api/device-settings", nil, 500, nil)
}

// Only a code that is taken is worth another try. The user and the log hear
// of every other fault.
func TestAPairingCodeThatCannotBeStoredIsAFault(t *testing.T) {
	h := newHarness(t, nil)
	h.away("pairing_codes")
	_, _, err := api.NewPairingCode(t.Context(), h.app.Store, domain.RightsAll)
	if err == nil || !strings.Contains(err.Error(), "no such table") {
		t.Errorf("the cause is lost: %v", err)
	}
}

// zeros posts size bytes that hold nothing.
func (h *harness) zeros(path, kind string, size, want int) (e apiErr) {
	h.t.Helper()
	req := h.request(h.token, "POST", path, nil)
	req.Header.Set("Content-Type", kind)
	req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(make([]byte, size))), int64(size)
	h.send(req, want, &e)
	return e
}

func TestABodyOverTheLimitSaysSo(t *testing.T) {
	h := newHarness(t, nil)
	for path, words := range map[string]string{"/api/bot-imports": "too large for a bot", "/api/skill-imports": "too large for skills"} {
		if e := h.zeros(path, "application/zip", skills.MaxArchive+1, 413); e.Error.Code != "too_large" || !strings.Contains(e.Error.Message, words) {
			t.Errorf("%s: %+v", path, e)
		}
	}
}

// A body that cannot be read says what is wrong with it: a long text is not
// the fault of an old app.
func TestABodyThatCannotBeReadSaysWhy(t *testing.T) {
	h := newHarness(t, nil)
	for _, c := range []struct {
		path, words string
		body        any
	}{
		{"/api/memory-imports", "too large", map[string]string{"text": strings.Repeat("a", 5<<20)}},
		{"/api/bots", `"name" has the wrong type`, map[string]any{"name": 3}},
		{"/api/bots", "no body", nil},
	} {
		var e apiErr
		if h.do("POST", c.path, c.body, 400, &e); e.Error.Code != "bad_request" || !strings.Contains(e.Error.Message, c.words) {
			t.Errorf("%s: %+v", c.path, e)
		}
	}
}

func TestAnUploadThatCannotBeReadIsNotMissing(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	h := newHarness(t, nil)
	var att domain.AttachmentRef
	h.upload("a.txt", "hello", 201, &att)
	up, err := h.app.Store.Upload(t.Context(), att.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(up.Path, 0); err != nil {
		t.Fatal(err)
	}
	h.do("GET", att.URL, nil, 500, nil)
	if err := os.Remove(up.Path); err != nil {
		t.Fatal(err)
	}
	h.do("GET", att.URL, nil, 404, nil)
}

func TestASkillWithAFileThatCannotBeReadIsAFault(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	h := newHarness(t, nil)
	h.do("POST", "/api/skills", map[string]any{"content": apiSkill}, 201, nil)
	if err := os.WriteFile(filepath.Join(h.app.Opts.DataDir, "skills", "haiku", "run.sh"), []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	h.do("GET", "/api/skills/haiku", nil, 500, nil)
}
