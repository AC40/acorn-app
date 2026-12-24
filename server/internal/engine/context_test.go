package engine_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/runtime"
	"acorn/internal/skills"
)

const pdfSkill = "---\nname: pdf-tools\ndescription: Fill PDF forms.\n---\n\n# PDF\n\nAlways use qpdf.\n"

func newSkillEnv(t *testing.T) (*env, *skills.Library) {
	t.Helper()
	var lib *skills.Library
	e := newEnvWith(t, nil, nil, func(dir string, d *engine.Deps) {
		lib = skills.New(filepath.Join(dir, "skills"), d.Bus)
		d.Skills = lib
	})
	if _, err := lib.Create(e.ctx, pdfSkill, skills.SourceUser); err != nil {
		t.Fatal(err)
	}
	return e, lib
}

// send posts a user message and waits for its turn; it returns the text the
// brain got.
func (e *env) send(b domain.Bot, m engine.MessageInput) (domain.Item, runtime.PromptRequest) {
	e.t.Helper()
	before := count(e.items(b), domain.KindTurnSummary)
	it, err := e.eng.SendUserMessage(e.ctx, b.ID, m)
	if err != nil {
		e.t.Fatal(err)
	}
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == before+1 })
	ps := e.fake.Last().Prompts()
	return it, ps[len(ps)-1]
}

func TestSkillTokensExpand(t *testing.T) {
	e, lib := newSkillEnv(t)
	b := e.bot("ada", domain.BotPermissions{})
	typed := "Fill this with $pdf-tools. It costs $5, and $nope is no skill."
	it, req := e.send(b, engine.MessageInput{Text: typed})
	text := fakeruntime.PromptText(req)

	block := `<skill name="pdf-tools" path="` + filepath.Join(lib.Dir(), "pdf-tools") + `">`
	if !strings.Contains(text, block) || !strings.Contains(text, "Always use qpdf.") ||
		!strings.Contains(text, `The user invoked the skill "pdf-tools"`) {
		t.Fatalf("skill not attached:\n%s", text)
	}
	if strings.Count(text, "<skill ") != 1 || !strings.HasSuffix(text, "</skill>\n\n"+typed) {
		t.Fatalf("prompt:\n%s", text)
	}
	// The stored message is what the user typed.
	stored, _ := e.store.Item(e.ctx, it.ID)
	if domain.Deref(stored.Text) != typed {
		t.Fatalf("stored %q", domain.Deref(stored.Text))
	}

	// "$5" alone is not a skill: nothing is attached.
	_, req = e.send(b, engine.MessageInput{Text: "send me $5"})
	if text := fakeruntime.PromptText(req); strings.Contains(text, "<skill") || strings.Contains(text, "invoked") {
		t.Fatalf("$5 expanded:\n%s", text)
	}

	cfg := e.fake.Last().Config()
	if !strings.Contains(cfg.SystemPrompt, "## Skills") || !strings.Contains(cfg.SystemPrompt, "- pdf-tools: Fill PDF forms.") ||
		!strings.Contains(cfg.SystemPrompt, "skill_read") {
		t.Fatalf("system prompt:\n%s", cfg.SystemPrompt)
	}
	if len(cfg.ReadOnlyDirs) != 1 || cfg.ReadOnlyDirs[0] != lib.Dir() {
		t.Fatalf("read-only dirs %v", cfg.ReadOnlyDirs)
	}
}

func TestMentionsResolve(t *testing.T) {
	e, _ := newSkillEnv(t)
	me := e.bot("ada", domain.BotPermissions{MessageBots: true})
	other := e.bot("bob", domain.BotPermissions{})

	shared := e.eng.Files.SharedDir()
	_ = os.MkdirAll(filepath.Join(shared, "notes"), 0o755)
	_ = os.WriteFile(filepath.Join(shared, "notes", "a.md"), []byte("note"), 0o644)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top secret"), 0o644)
	_ = os.Symlink(outside, filepath.Join(shared, "escape"))
	bobHome, err := e.eng.Files.EnsureHome(other.Handle)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(bobHome, "report.txt"), []byte("bob's"), 0o644)

	now := domain.Now()
	r := domain.Routine{RoutineInput: domain.RoutineInput{BotID: me.ID, Name: "Mail check", Prompt: "Check the mail.",
		Schedule: domain.Schedule{Type: "interval", EverySeconds: 4 * 3600}, Enabled: true, Notify: domain.NotifyOnFindings},
		ID: domain.NewID(), CreatedBy: "user", CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateRoutine(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	given := domain.Connection{ConnectionInput: domain.ConnectionInput{Name: "Git Hub", Transport: "http", URL: domain.Ptr("https://x")},
		ID: domain.NewID(), Status: "ok", Auth: "none", CreatedAt: now, UpdatedAt: now}
	notGiven := domain.Connection{ConnectionInput: domain.ConnectionInput{Name: "Gmail", Transport: "http", URL: domain.Ptr("https://y"),
		BotIDs: []string{other.ID}}, ID: domain.NewID(), Status: "ok", Auth: "none", CreatedAt: now, UpdatedAt: now}
	for _, c := range []domain.Connection{given, notGiven} {
		if err := e.store.CreateConnection(e.ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	mentions := []domain.Mention{
		{Kind: "bot", ID: other.ID, Label: "Bob"},
		{Kind: "file", ID: "shared:/notes/a.md", Label: "a.md"},
		{Kind: "file", ID: "shared:/escape/secret.txt", Label: "secret.txt"},
		{Kind: "file", ID: "shared:/../../../etc/passwd", Label: "passwd"},
		{Kind: "file", ID: "bot:" + other.ID + ":/report.txt", Label: "report.txt"},
		{Kind: "file", ID: "/etc/passwd", Label: "raw"},
		{Kind: "routine", ID: r.ID, Label: "Mail check"},
		{Kind: "skill", ID: "pdf-tools", Label: "pdf-tools"},
		{Kind: "connection", ID: given.ID, Label: "Git Hub"},
		{Kind: "connection", ID: notGiven.ID, Label: "Gmail"},
		{Kind: "bot", ID: "gone", Label: "Ghost"},
	}
	it, req := e.send(me, engine.MessageInput{Text: "look at these", Mentions: mentions})
	text := fakeruntime.PromptText(req)

	var d domain.UserMessageData
	stored, _ := e.store.Item(e.ctx, it.ID)
	if err := json.Unmarshal(stored.Data, &d); err != nil || len(d.Mentions) != len(mentions) || d.Mentions[1].ID != "shared:/notes/a.md" {
		t.Fatalf("stored mentions %+v %v", d.Mentions, err)
	}
	if domain.Deref(stored.Text) != "look at these" {
		t.Fatalf("stored text %q", domain.Deref(stored.Text))
	}
	want := []string{
		`bot @bob (Bob). Reach it with bot_message (to: "@bob").`,
		`file "a.md" at ` + filepath.Join(shared, "notes", "a.md"),
		`file "secret.txt": refused, the path leaves its folder.`,
		`file "passwd": not found`,
		`file "report.txt" (from another bot's folder) copied for you to ` + filepath.Join(e.eng.Files.HomeDir("ada"), "mentions"),
		`file "raw": not a file of the shared folder or of a bot`,
		`routine "Mail check" (id ` + r.ID + `) of bot @ada (you): Every 4 hours, enabled, notify on_findings. Prompt: "Check the mail."`,
		`<skill name="pdf-tools"`,
		`connection "Git Hub": its tools are available to you on the MCP server "git_hub".`,
		`connection "Gmail": it is not given to you`,
		`bot "Ghost": not found`,
	}
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("prompt lacks %q", w)
		}
	}
	if strings.Contains(text, outside) || strings.Contains(text, "top secret") {
		t.Fatalf("a path outside the roots leaked:\n%s", text)
	}
	if !strings.HasSuffix(text, "]\n\nlook at these") {
		t.Fatalf("user text not last:\n%s", text)
	}
	if t.Failed() {
		t.Log(text)
	}

	// A mention of an unknown kind is refused.
	if _, err := e.eng.SendUserMessage(e.ctx, me.ID, engine.MessageInput{Text: "x", Mentions: []domain.Mention{{Kind: "planet", ID: "x"}}}); err == nil {
		t.Fatal("unknown mention kind accepted")
	}
}

func TestSlashCommandUnchanged(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.Commands = []runtime.Command{{Name: "review", Description: "Review", Hint: domain.Ptr("what")}}
	b := e.bot("ada", domain.BotPermissions{})
	sub, _, _, _ := e.bus.Subscribe(0, 4096)
	defer sub.Close()

	_, req := e.send(b, engine.MessageInput{Text: "hello"})
	if req.Content[0].Text == "hello" {
		t.Fatal("a normal message lost its header")
	}
	_, req = e.send(b, engine.MessageInput{Text: "/review the parser"})
	if len(req.Content) != 1 || req.Content[0].Text != "/review the parser" {
		t.Fatalf("slash command changed: %+v", req.Content)
	}
	// A path is not a command.
	_, req = e.send(b, engine.MessageInput{Text: "/home/x is broken"})
	if req.Content[0].Text == "/home/x is broken" {
		t.Fatal("a path was sent as a command")
	}

	got := e.eng.Commands(e.ctx, b)
	if len(got) != 1 || got[0].Name != "review" || domain.Deref(got[0].Hint) != "what" {
		t.Fatalf("commands %+v", got)
	}
	found := false
	for !found {
		select {
		case ev := <-sub.C:
			found = ev.Type == events.TypeBotCommands && strings.Contains(string(ev.Data), `"botId":"`+b.ID+`"`)
		default:
			t.Fatal("no bot.commands event")
		}
	}
	// An API brain has no commands.
	api := b
	api.Brain = domain.Brain{Kind: "api", Provider: "other"}
	if got := e.eng.Commands(e.ctx, api); len(got) != 0 {
		t.Fatalf("api brain commands %+v", got)
	}
}

func TestSlashCommandDefersHandoff(t *testing.T) {
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	e.send(b, engine.MessageInput{Text: "remember the word acorn"})
	// A new session (as after a restart) does not hold the thread yet.
	e.eng.BotRemoved(e.ctx, b.ID)
	_, req := e.send(b, engine.MessageInput{Text: "/compact"})
	if req.Handoff != nil || req.Content[0].Text != "/compact" {
		t.Fatalf("slash turn: %+v", req)
	}
	_, req = e.send(b, engine.MessageInput{Text: "what was the word?"})
	if req.Handoff == nil {
		t.Fatal("the next turn did not carry the handoff")
	}
}
