package acorntools_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/acorntools"
	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

type fakeComputer struct {
	reply string
	seen  *any
}

func (f fakeComputer) Devices(context.Context) ([]domain.Device, error) {
	return []domain.Device{{ID: "d1", Name: "Mac"}}, nil
}
func (f fakeComputer) Pick(context.Context, string) (domain.Device, error) {
	return domain.Device{ID: "d1", Name: "Mac"}, nil
}
func (f fakeComputer) DoIn(_ context.Context, _, _, _, _, _ string, args any, _ time.Duration) (json.RawMessage, error) {
	if f.seen != nil {
		*f.seen = args
	}
	return json.RawMessage(f.reply), nil
}

// onMac runs a computer tool of a bot against a Mac that answers with reply.
// It returns what the bot reads and the arguments that reached the Mac.
func onMac(t *testing.T, a *app.App, ctx context.Context, b domain.Bot, reply, tool string, args map[string]any) (tools.Result, map[string]any) {
	t.Helper()
	var seen any
	d := a.Tools.Deps
	d.Computer = fakeComputer{reply: reply, seen: &seen}
	ts, err := acorntools.New(d).ToolsFor(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := call(t, ctx, find(ts, tool), b.ID, args)
	m, _ := seen.(map[string]any)
	return r, m
}

func mkOperator(t *testing.T, a *app.App, ctx context.Context) domain.Bot {
	t.Helper()
	return mkBotWith(t, a, ctx, "Operator", domain.BotPermissions{UseComputer: true}, domain.PresetAutonomous)
}

// Models often pass "value" to computer_ui_set_value; it must arrive as "text".
func TestUISetValueAcceptsValue(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	_, sent := onMac(t, a, ctx, mkOperator(t, a, ctx), `{"ok":true}`, "computer_ui_set_value", map[string]any{"app": "Notes", "element": "w0.1", "value": "Buy oat milk"})
	if sent["text"] != "Buy oat milk" || sent["value"] != nil {
		t.Fatalf("args sent to the Mac: %#v", sent)
	}
}

// The Mac gets the value of a secret, the bot never does.
func TestComputerTypesSecrets(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkOperator(t, a, ctx)
	mkSecret(t, a, ctx, "PIN", "471109", nil)
	mkSecret(t, a, ctx, "HIDDEN", "nope-nope", []string{})
	r, sent := onMac(t, a, ctx, b, `"typed 471109"`, "computer_type", map[string]any{"text": "pin is {{secret:PIN}}!"})
	if sent["text"] != "pin is 471109!" || r.IsError || strings.Contains(text(r), "471109") {
		t.Fatalf("sent %#v, the bot reads %s", sent, text(r))
	}
	if x, _ := a.Store.Secret(ctx, "PIN"); x.UseCount != 1 {
		t.Errorf("used once, counted %d", x.UseCount)
	}
	for name, why := range map[string]string{"HIDDEN": "not allowed to use the secret HIDDEN", "NONE": "no secret named NONE", "with-dash": "no secret named with-dash"} {
		if r, sent := onMac(t, a, ctx, b, "null", "computer_type", map[string]any{"text": "{{secret:" + name + "}}"}); !r.IsError || !strings.Contains(text(r), why) || sent != nil {
			t.Errorf("%s: sent %#v, answer %s", name, sent, text(r))
		}
	}
}

// A secret that was typed earlier into a plain field must not come back in a
// later result, raw or encoded.
func TestComputerResultsHideSecrets(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	mkSecret(t, a, ctx, "API_KEY", "sk-live-123456789", nil) // gitleaks:allow
	tree := `{"app":"Notes","windows":1,"text":"w0 window \"Notes\"\n  w0.1 textfield value=\"sk-live-123456789\" (c2stbGl2ZS0xMjM0NTY3ODk=)"}`
	r, _ := onMac(t, a, ctx, mkOperator(t, a, ctx), tree, "computer_ui_tree", map[string]any{"app": "Notes"})
	if out := text(r); strings.Contains(out, "sk-live-123456789") || strings.Contains(out, "c2stbGl2ZS0xMjM0NTY3ODk=") || !strings.Contains(out, "textfield") {
		t.Fatalf("not hidden: %q", out)
	}
	// The value was read only to look for it: that is no use.
	if x, _ := a.Store.Secret(ctx, "API_KEY"); x.UseCount != 0 {
		t.Fatalf("counted a use: %d", x.UseCount)
	}
}

// Without the list of secrets nothing can be taken out of a result, so the
// Mac is not asked at all.
func TestComputerNeedsTheSecretsToHide(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkOperator(t, a, ctx)
	db, err := sql.Open("sqlite", "file:"+app.DBPath(a.Opts.DataDir))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `PRAGMA busy_timeout = 5000; ALTER TABLE secrets RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	r, sent := onMac(t, a, ctx, b, `{"app":"Notes","windows":1,"text":"sk-live"}`, "computer_ui_tree", map[string]any{"app": "Notes"})
	if !r.IsError || sent != nil || strings.Contains(text(r), "sk-live") {
		t.Fatalf("sent %#v, the bot reads %s", sent, text(r))
	}
}
