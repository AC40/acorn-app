package acorntools_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

// during runs a tool, hands its card to answer, and returns the result.
func during(t *testing.T, a *app.App, ctx context.Context, bot domain.Bot, tool string, args any, answer func(domain.ApprovalRequest)) tools.Result {
	t.Helper()
	ts, err := a.Tools.ToolsFor(ctx, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	tl := find(ts, tool)
	if tl == nil {
		t.Fatalf("no tool %s", tool)
	}
	raw, _ := json.Marshal(args)
	type out struct {
		r   tools.Result
		err error
	}
	ch := make(chan out, 1)
	go func() {
		r, err := tl.Handler(ctx, tools.Call{BotID: bot.ID, Args: raw})
		ch <- out{r, err}
	}()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		select {
		case o := <-ch:
			t.Fatalf("%s did not ask: %q %v", tool, text(o.r), o.err)
		default:
		}
		if ps, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10); len(ps) == 1 {
			answer(ps[0])
			o := <-ch
			if o.err != nil {
				t.Fatal(o.err)
			}
			return o.r
		}
	}
	t.Fatalf("%s: no card", tool)
	return tools.Result{}
}

func decide(t *testing.T, a *app.App, ctx context.Context, id string, in approvals.Answer) {
	t.Helper()
	if _, err := a.Approvals.DecideWith(ctx, id, in, "test"); err != nil {
		t.Fatal(err)
	}
}

func change(r domain.ApprovalRequest, label string) (c domain.ApprovalChange) {
	for _, x := range r.Changes {
		if x.Label == label {
			c = x
		}
	}
	return c
}

func careful(t *testing.T, a *app.App, ctx context.Context, name string) domain.Bot {
	b := mkBot(t, a, ctx, name, domain.BotPermissions{ManageBots: true, Shell: true})
	b, err := a.Bots.Update(ctx, b.ID, domain.BotInput{ApprovalPreset: domain.Ptr(domain.PresetCareful)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCardShowsBeforeAndAfter(t *testing.T) {
	a, ctx := setup(t)
	me := careful(t, a, ctx, "Boss")
	other := mkBot(t, a, ctx, "Helper", domain.BotPermissions{})
	if _, err := a.Bots.Update(ctx, other.ID, domain.BotInput{Role: domain.Ptr("Cook")}); err != nil {
		t.Fatal(err)
	}
	yes := approvals.Answer{Decision: domain.DecisionAllowOnce}

	// A bot. The reason is shown, and is not part of the input.
	during(t, a, ctx, me, "bot_update", map[string]any{"bot": "@" + other.Handle, "role": "Baker", "name": "Helper", "reason": "You asked for bread"}, func(r domain.ApprovalRequest) {
		if c := change(r, "Role"); c.Before != "Cook" || c.After != "Baker" || len(r.Changes) != 1 {
			t.Errorf("changes %+v", r.Changes)
		}
		if r.Reason != "You asked for bread" || strings.Contains(string(r.Input), "bread") || r.Summary == "" {
			t.Errorf("card %+v input %s", r.ApprovalDetails, r.Input)
		}
		decide(t, a, ctx, r.ID, yes)
	})
	if b, _ := a.Store.Bot(ctx, other.ID); b.Role != "Baker" {
		t.Fatalf("role %q", b.Role)
	}

	// A new bot: the card shows the rights it really gets, not the ones asked for.
	during(t, a, ctx, me, "bot_create", map[string]any{"name": "Kid", "role": "Helps", "instructions": "Help.", "approvalPreset": "autonomous",
		"permissions": map[string]any{"useComputer": true, "shell": true}}, func(r domain.ApprovalRequest) {
		if may := change(r, "It may").After; may != "run commands" || !strings.HasPrefix(change(r, "It asks you").After, "Before everything") {
			t.Errorf("new bot %+v", r.Changes)
		}
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionDeny})
	})

	// A routine.
	during(t, a, ctx, me, "routine_create", map[string]any{"name": "News", "prompt": "Read the news", "schedule": map[string]any{"type": "cron", "cron": "0 8 * * *"}}, func(r domain.ApprovalRequest) {
		if c := change(r, "Starts"); c.Before != "" || !strings.Contains(c.After, "8") || change(r, "Prompt").After != "Read the news" {
			t.Errorf("new routine %+v", r.Changes)
		}
		decide(t, a, ctx, r.ID, yes)
	})
	rs, _ := a.Store.Routines(ctx, me.ID)
	if len(rs) != 1 {
		t.Fatalf("routines %+v", rs)
	}
	during(t, a, ctx, me, "routine_update", map[string]any{"id": rs[0].ID, "prompt": "Read the news and the weather", "schedule": map[string]any{"type": "cron", "cron": "0 9 * * *"}, "enabled": false,
		"beside": true, "endsAt": "2030-12-24", "maxRuns": 5, "model": "haiku"}, func(r domain.ApprovalRequest) {
		if c := change(r, "Starts"); c.Before == c.After || !strings.Contains(c.Before, "8") || !strings.Contains(c.After, "9") {
			t.Errorf("starts %+v", c)
		}
		if c := change(r, "Prompt"); c.Before != "Read the news" || c.After != "Read the news and the weather" {
			t.Errorf("prompt %+v", c)
		}
		if c := change(r, "Ends"); c.Before != "Never" || !strings.Contains(c.After, "2030-12-24") || !strings.Contains(c.After, "after 5 runs") {
			t.Errorf("ends %+v", c)
		}
		if a, b := change(r, "Runs"), change(r, "Model"); a.After == "" || a.Before == a.After || b.Before != "The bot's own" || !strings.Contains(strings.ToLower(b.After), "haiku") {
			t.Errorf("options %+v %+v", a, b)
		}
		if c := change(r, "Switched on"); c.Before == c.After {
			t.Errorf("enabled %+v", c)
		}
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionDeny, Note: "Keep 8"})
	})
	if r, _ := a.Store.Routine(ctx, rs[0].ID); r.Prompt != "Read the news" || !r.Enabled {
		t.Fatal("a denied change was made")
	}

	// A page: new, then changed.
	during(t, a, ctx, me, "page_write", map[string]any{"name": "plan", "title": "Plan", "content": "# Plan\n\nOne"}, func(r domain.ApprovalRequest) {
		if c := change(r, "Content"); c.Before != "" || c.After != "# Plan\n\nOne" {
			t.Errorf("page %+v", c)
		}
		decide(t, a, ctx, r.ID, yes)
	})
	res := during(t, a, ctx, me, "page_update", map[string]any{"name": "plan", "edits": []map[string]string{{"find": "One", "replace": "Two"}}}, func(r domain.ApprovalRequest) {
		if c := change(r, "Content"); c.Before != "# Plan\n\nOne" || c.After != "# Plan\n\nTwo" {
			t.Errorf("page %+v", c)
		}
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionDeny, Note: "Leave it"})
	})
	if !strings.Contains(text(res), "Leave it") {
		t.Fatalf("the note is lost: %q", text(res))
	}
	if p, _ := a.Store.PageByName(ctx, me.ID, "plan"); domain.Deref(p.Content) != "# Plan\n\nOne" {
		t.Fatal("a denied change was made")
	}
}

func TestPagesDoNotAskInBalanced(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Calm", domain.BotPermissions{})
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "page_write"), b.ID, map[string]any{"name": "p", "title": "P", "content": "x", "reason": "because"})
	if p, err := a.Store.PageByName(ctx, b.ID, "p"); err != nil || domain.Deref(p.Content) != "x" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestAskUserManyQuestionsAndFiles(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Asker", domain.BotPermissions{})
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	path := t.TempDir() + "/a.png"
	if err := os.WriteFile(path, png, 0o600); err != nil {
		t.Fatal(err)
	}
	up := domain.Upload{AttachmentRef: domain.AttachmentRef{ID: domain.NewID(), Name: "sofa.png", MimeType: "image/png", Size: int64(len(png))}, Path: path, CreatedAt: domain.Now()}
	if err := a.Store.CreateUpload(ctx, up); err != nil {
		t.Fatal(err)
	}
	res := during(t, a, ctx, b, "ask_user", map[string]any{"questions": []map[string]any{
		{"question": "Which rooms?", "options": []string{"Kitchen", "Bath", "Hall"}, "multiple": true},
		{"question": "Which sofa?"}}}, func(r domain.ApprovalRequest) {
		if len(r.Questions) != 2 || !r.Questions[0].Multiple || r.Kind != approvals.KindQuestion {
			t.Errorf("%+v", r)
		}
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionAllowOnce, Answers: []domain.QuestionAnswer{
			{QuestionID: "q1", OptionIDs: []string{"option_1", "option_3"}}, {QuestionID: "q2", Text: "This one"}}, Attachments: []domain.AttachmentRef{up.AttachmentRef}})
	})
	out := text(res)
	if !strings.Contains(out, "Kitchen, Hall") || !strings.Contains(out, "This one") || !strings.Contains(out, "sofa.png") {
		t.Fatalf("%q", out)
	}
	pic := false
	for _, c := range res.Content {
		pic = pic || (c.Type == "image" && c.Data != "")
	}
	if !pic {
		t.Fatal("the picture did not reach the model")
	}
	// One plain question keeps the old form, so old apps can answer it.
	res = during(t, a, ctx, b, "ask_user", map[string]any{"question": "Color?", "options": []string{"Red", "Blue"}}, func(r domain.ApprovalRequest) {
		if len(r.Questions) != 0 || len(r.Options) != 2 || r.Title != "Color?" {
			t.Errorf("%+v", r)
		}
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: r.Options[1].ID})
	})
	if text(res) != "The user answered: Blue" {
		t.Fatalf("%q", text(res))
	}
}

func TestSecretRequestTool(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Needy", domain.BotPermissions{})
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	for _, bad := range []map[string]any{{"name": "gh token", "reason": "x"}, {"name": "A", "reason": "x", "url": "http://x.org"},
		{"name": "A", "reason": "x", "url": "javascript:alert(1)"}, {"name": "A", "reason": "x", "url": "https://u:p@x.org"}} {
		raw, _ := json.Marshal(bad)
		if r, err := find(ts, "secret_request").Handler(ctx, tools.Call{BotID: b.ID, Args: raw}); err == nil && !r.IsError {
			t.Errorf("%v accepted", bad)
		}
	}
	res := during(t, a, ctx, b, "secret_request", map[string]any{"name": "GH_TOKEN", "label": "GitHub token", "reason": "To read issues"}, func(r domain.ApprovalRequest) {
		_, err := a.Approvals.SaveSecret(ctx, r.ID, "test", func(ar domain.ApprovalRequest) error {
			now := domain.Now()
			return a.Store.CreateSecret(ctx, domain.Secret{ID: domain.NewID(), Name: ar.SecretRequest.Name, Label: "x", BotIDs: []string{b.ID}, CreatedAt: now, UpdatedAt: now}, "hunter2")
		})
		if err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(text(res), "GH_TOKEN") || strings.Contains(text(res), "hunter2") {
		t.Fatalf("%q", text(res))
	}
	// It is there now: no second card. Another bot's secret is not asked for.
	if r := call(t, ctx, find(ts, "secret_request"), b.ID, map[string]any{"name": "GH_TOKEN", "reason": "x"}); !strings.Contains(text(r), "already there") {
		t.Fatalf("%q", text(r))
	}
	c := mkBot(t, a, ctx, "Other", domain.BotPermissions{})
	ts, _ = a.Tools.ToolsFor(ctx, c.ID)
	if r := call(t, ctx, find(ts, "secret_request"), c.ID, map[string]any{"name": "GH_TOKEN", "reason": "x", "replace": true}); !strings.Contains(text(r), "may not use") {
		t.Fatalf("%q", text(r))
	}
}
