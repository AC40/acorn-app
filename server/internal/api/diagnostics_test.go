package api_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"

	"acorn/internal/api"
	"acorn/internal/app"
	"acorn/internal/diag"
)

func TestDiagnosticsOverHTTP(t *testing.T) {
	logs, log := diag.NewLogs(&bytes.Buffer{}, slog.LevelInfo)
	h := newHarnessWith(t, nil, app.Options{Log: log, Logs: logs})
	bot := h.createBot("Hildegard", nil)
	h.do("POST", "/api/threads/"+bot.ThreadID+"/messages", map[string]any{"text": "My blood test came back"}, 201, nil)
	h.waitItems(bot.ThreadID, hasKind("turn_summary", 1))
	if err := h.app.Store.SetSetting(context.Background(), api.SettingServerName, "Oak of Tom"); err != nil {
		t.Fatal(err)
	}

	var got struct{ Text string }
	h.do("GET", "/api/diagnostics", nil, 200, &got)
	for _, want := range []string{"Acorn " + api.Version, "ok: Database: ", "routines: on", "bots: 1", "engine: turn started turn=#", "cause=user", "engine: turn ended turn=#", "status=completed"} {
		if !strings.Contains(got.Text, want) {
			t.Errorf("%q is not in the text", want)
		}
	}
	for _, private := range []string{"Hildegard", "Oak of Tom", "blood", h.app.Opts.DataDir, bot.ID, h.token} {
		if strings.Contains(got.Text, private) {
			t.Errorf("%q is in the text", private)
		}
	}
	// Who reads docs/PRIVACY.md knows every part of it.
	doc, err := os.ReadFile("../../../docs/PRIVACY.md")
	if err != nil {
		t.Fatal(err)
	}
	titles := regexp.MustCompile(`(?m)^\S.*$`).FindAllString(got.Text, -1)
	if len(titles) != 5 {
		t.Errorf("titles: %q", titles)
	}
	for _, title := range titles {
		if !strings.Contains(string(doc), "- **"+title+":**") {
			t.Errorf("docs/PRIVACY.md does not list %q", title)
		}
	}
	if t.Failed() {
		t.Log(got.Text)
	}

	var level struct{ Detailed bool }
	h.do("PATCH", "/api/log", map[string]any{"detailed": true}, 200, &level)
	if !level.Detailed || !logs.Detailed() {
		t.Fatal("the log is not detailed")
	}
	h.do("GET", "/api/bots", nil, 200, nil)
	h.do("GET", "/api/diagnostics", nil, 200, &got)
	if !strings.Contains(got.Text, "DEBUG api: request route=GET /api/bots status=200") {
		t.Error("no line for a request")
	}
}
