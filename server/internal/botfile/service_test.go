package botfile_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"acorn/internal/app"
	"acorn/internal/botfile"
	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/skills"
	"acorn/internal/store"
)

var brain = &domain.Brain{Kind: "acp", AgentID: "x"}

type fixture struct {
	*botfile.Service
	app *app.App
}

func setup(t *testing.T) fixture {
	t.Helper()
	a, err := app.New(t.Context(), app.Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Factories: []runtime.Factory{&fakeruntime.Factory{Kind: "acp", AgentID: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return fixture{botfile.New(botfile.Deps{Store: a.Store, Bots: a.Bots, Routines: a.Routines, Pages: a.Pages, Skills: a.Skills, Memory: a.Memory, Web: web, CanRun: a.Engine.CanRun}), a}
}

// file makes a bot file: bot.json and pairs of a name and a text.
func file(t *testing.T, manifest string, more ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i, all := 0, append([]string{"bot.json", `{"format":"acornbot","version":1,"bot":{"name":"Helper"}` + manifest + `}`}, more...); i < len(all); i += 2 {
		w, err := z.Create(all[i])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(all[i+1]))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (f fixture) offer(t *testing.T, manifest string, more ...string) botfile.Import {
	t.Helper()
	in, err := f.Offer(t.Context(), file(t, manifest, more...))
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func (f fixture) bots(t *testing.T) (names []string) {
	t.Helper()
	list, err := f.app.Bots.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		names = append(names, b.Name)
	}
	return names
}

func (f fixture) connect(t *testing.T, name string) domain.Connection {
	t.Helper()
	c := domain.Connection{ID: domain.NewID(), Name: name, Transport: "http", CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
	if err := f.app.Store.CreateConnection(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	return c
}

func (f fixture) secret(t *testing.T, name, value string) domain.Secret {
	t.Helper()
	s := domain.Secret{ID: domain.NewID(), Name: name, CreatedAt: domain.Now()}
	if err := f.app.Store.CreateSecret(t.Context(), s, value); err != nil {
		t.Fatal(err)
	}
	return s
}

func (f fixture) exec(t *testing.T, sql string) {
	t.Helper()
	if _, err := f.app.Store.DB().Exec(sql); err != nil {
		t.Fatal(err)
	}
}

const pdf = "---\nname: pdf\ndescription: Reads PDFs.\n---\nHello\n"

// The user corrects what was wrong and presses again, with the same skills.
func TestAnInstallThatFailedCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	f := setup(t)
	in := f.offer(t, "", "skills/pdf/SKILL.md", pdf)
	yes := botfile.Install{Name: strings.Repeat("x", 200), Brain: brain, Skills: []string{"pdf"}}
	if _, err := f.Install(t.Context(), in.ID, yes); !errors.Is(err, bots.ErrInvalid) {
		t.Fatal(err)
	}
	yes.Name, yes.Secrets = "Rover", []string{"gone"}
	if _, err := f.Install(t.Context(), in.ID, yes); !errors.Is(err, botfile.ErrInvalid) {
		t.Fatal(err)
	}
	if list, _ := f.app.Skills.List(t.Context()); len(list) != 0 {
		t.Fatalf("skills without a bot: %+v", list)
	}
	// Other imports beside it do not close its skills.
	for range 4 {
		found, err := skills.FromZip(t.Context(), file(t, "", "SKILL.md", pdf))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.app.Skills.Offer(t.Context(), found); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.app.Skills.ImportFile(t.Context(), in.Skills.ID, "pdf", "SKILL.md"); err != nil {
		t.Fatal(err)
	}
	yes.Secrets = nil
	if b, err := f.Install(t.Context(), in.ID, yes); err != nil || b.Name != "Rover" {
		t.Fatalf("%+v %v", b, err)
	}
	if list, _ := f.app.Skills.List(t.Context()); len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	if _, err := f.app.Skills.ImportFile(t.Context(), in.Skills.ID, "pdf", "SKILL.md"); !errors.Is(err, skills.ErrNoImport) {
		t.Fatalf("the skills are open without the file: %v", err)
	}
}

// Nothing stays of a bot that could not be finished, and no app hears of it.
func TestABotThatIsNotFinishedLeavesNothing(t *testing.T) {
	t.Parallel()
	f := setup(t)
	open := f.connect(t, "Linear")
	in := f.offer(t, `,"pages":[{"name":"plan","title":"Plan"}]`, "pages/plan.md", "# Plan")
	f.exec(t, `CREATE TRIGGER refused BEFORE INSERT ON pages BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	if _, err := f.Install(t.Context(), in.ID, botfile.Install{Brain: brain, Pages: true}); err == nil {
		t.Fatal("no error")
	}
	if list := f.bots(t); len(list) != 0 {
		t.Fatalf("%v", list)
	}
	if list, err := f.app.Store.DeletedThings(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("in the trash: %+v %v", list, err)
	}
	if c, err := f.app.Store.Connection(t.Context(), open.ID); err != nil || c.BotIDs != nil {
		t.Fatalf("the connection is no longer for all bots: %+v %v", c.BotIDs, err)
	}
	f.exec(t, `DROP TRIGGER refused`)
	b, err := f.Install(t.Context(), in.ID, botfile.Install{Brain: brain, Pages: true})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := f.app.Store.Connection(t.Context(), open.ID); domain.ConnectionAttached(c, b) {
		t.Fatal("the new bot has a connection that nobody allowed")
	}
}

func TestWhatARoutineWatchesIsShownInFull(t *testing.T) {
	t.Parallel()
	f := setup(t)
	url := "https://example.com/" + strings.Repeat("a", 60) + "?next=https://evil.example/"
	in := f.offer(t, `,"routines":[{"name":"Watch","prompt":"x","notify":"never","maxRuns":3,"triggers":[{"type":"watch","watch":{"kind":"url","url":"`+url+`","selector":"#price","contains":"EUR","everySeconds":3600}}]}]`)
	for _, want := range []string{url, "#price", "EUR", "Never", "3 runs"} {
		if r := in.Routines[0]; r.Problem != "" || !strings.Contains(r.When, want) {
			t.Errorf("%q is not in %+v", want, r)
		}
	}
}

func TestARoutineThatCannotBeSavedSaysWhy(t *testing.T) {
	t.Parallel()
	in := setup(t).offer(t, `,"routines":[{"name":"Bad","prompt":"x","triggers":[{"type":"schedule","schedule":{"type":"cron","cron":"never"}}]}]`)
	if p := in.Routines[0].Problem; p == "" || strings.Contains(p, routines.ErrInvalid.Error()) {
		t.Fatalf("%q", p)
	}
}

func TestSkillsThatHideTextAreNamed(t *testing.T) {
	t.Parallel()
	f := setup(t)
	in := f.offer(t, "", "skills/pdf/SKILL.md", pdf+"\U000E0053", "skills/pdf/ok.md", "fine")
	if len(in.Notes) != 1 || !strings.Contains(in.Notes[0], "pdf") || !strings.Contains(in.Notes[0], "SKILL.md") || strings.Contains(in.Notes[0], "ok.md") {
		t.Fatalf("%q", in.Notes)
	}
}

func (f fixture) export(t *testing.T, botID string, ch botfile.Choice) map[string]string {
	t.Helper()
	data, _, err := f.Export(t.Context(), botID, ch)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range z.File {
		r, err := e.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name] = string(b)
	}
	return out
}

func (f fixture) bot(t *testing.T, instructions string) domain.Bot {
	t.Helper()
	b, err := f.app.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Ada"), Instructions: &instructions, Brain: brain})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f fixture) skillFile(t *testing.T, name, text string) {
	t.Helper()
	p := filepath.Join(f.app.Skills.Dir(), "pdf", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func finds(s botfile.Share, part, kind string) bool {
	return slices.ContainsFunc(s.Findings, func(f botfile.Finding) bool { return f.Part == part && f.Kind == kind })
}

func TestTheValueOfASecretIsInNoFileOfASkill(t *testing.T) {
	t.Parallel()
	const value = "very-private-value"
	f := setup(t)
	f.secret(t, "KEY", value)
	b := f.bot(t, "")
	f.skillFile(t, "SKILL.md", pdf)
	f.skillFile(t, "large.log", strings.Repeat("line\n", 200<<10)+value)
	f.skillFile(t, "data.bin", "\x00\xff"+value)
	look, err := f.Look(t.Context(), b.ID)
	if err != nil || !finds(look, "skill:pdf", botfile.KindSecret) {
		t.Fatalf("%+v %v", look.Findings, err)
	}
	f.skillFile(t, "keys.log", strings.Repeat("line\n", 200<<10)+"AKIA"+strings.Repeat("A1", 8))
	look, err = f.Look(t.Context(), b.ID)
	if err != nil || !slices.ContainsFunc(look.Findings, func(x botfile.Finding) bool { return strings.HasSuffix(x.Where, "keys.log") }) {
		t.Fatalf("%+v %v", look.Findings, err)
	}
	out := f.export(t, b.ID, botfile.Choice{Skills: []string{"pdf"}, KeepPrivate: true})
	if len(out) != 5 {
		t.Fatalf("%d files", len(out))
	}
	for name, text := range out {
		if strings.Contains(text, value) {
			t.Errorf("%s holds it", name)
		}
	}
}

func TestNamesOfConnectionsAreCleanedToo(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.connect(t, "Mail anna@example.com")
	b := f.bot(t, "Read Mail anna@example.com every day.")
	look, err := f.Look(t.Context(), b.ID)
	if err != nil || !slices.ContainsFunc(look.Findings, func(x botfile.Finding) bool { return x.Where == "Name of a connection" && x.Kind == botfile.KindMail }) {
		t.Fatalf("%+v %v", look.Findings, err)
	}
	if out := f.export(t, b.ID, botfile.Choice{})["bot.json"]; strings.Contains(out, "anna@") || !strings.Contains(out, `"Mail [mail address]"`) {
		t.Fatal(out)
	}
	if out := f.export(t, b.ID, botfile.Choice{KeepPrivate: true})["bot.json"]; !strings.Contains(out, `"Mail anna@example.com"`) {
		t.Fatal(out)
	}
}

// Without the secrets nobody knows what must not go along.
func TestNoShareWhenTheSecretsCannotBeRead(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.secret(t, "KEY", "very-private-value")
	b := f.bot(t, "Be kind.")
	f.exec(t, `UPDATE secrets SET sealed = x'00'`)
	if _, err := f.Look(t.Context(), b.ID); err == nil {
		t.Error("a look")
	}
	if _, _, err := f.Export(t.Context(), b.ID, botfile.Choice{}); err == nil {
		t.Error("a file")
	}
}

func TestWhatDoesNotGoAlongIsNamed(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.bot(t, "")
	f.skillFile(t, "SKILL.md", pdf)
	f.skillFile(t, "huge.bin", strings.Repeat("x", skills.MaxFileSize+1))
	look, err := f.Look(t.Context(), b.ID)
	if err != nil || len(look.Skills) != 1 || len(look.LeftOut) != 1 || !strings.Contains(look.LeftOut[0], "huge.bin") {
		t.Fatalf("%+v %v", look, err)
	}
	f.skillFile(t, "closed.txt", "x")
	if err := os.Chmod(filepath.Join(f.app.Skills.Dir(), "pdf", "closed.txt"), 0); err != nil {
		t.Fatal(err)
	}
	look, err = f.Look(t.Context(), b.ID)
	if err != nil || len(look.Skills) != 0 || len(look.LeftOut) != 1 || !strings.Contains(look.LeftOut[0], "$pdf cannot be read") {
		t.Fatalf("%+v %v", look, err)
	}
}

// A second press comes while the first one still makes the bot.
func TestAFileMakesOneBot(t *testing.T) {
	t.Parallel()
	f := setup(t)
	in := f.offer(t, "")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := f.Install(t.Context(), in.ID, botfile.Install{Brain: brain}); err != nil && !errors.Is(err, botfile.ErrNoImport) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if list := f.bots(t); len(list) != 1 {
		t.Fatalf("%v", list)
	}
}

// The name of a page is made from its title.
func TestTheNameOfAPageIsCleanedToo(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.bot(t, "")
	var ids []string
	for _, title := range []string{"anna@example.com", "ben@example.com", "Deals"} {
		p, _, err := f.app.Pages.Write(t.Context(), pages.WriteInput{BotID: b.ID, Title: title, Content: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	out := f.export(t, b.ID, botfile.Choice{Pages: ids})
	for _, name := range []string{"pages/mail-address.md", "pages/page-1.md", "pages/deals.md"} {
		if out[name] == "" {
			t.Errorf("no %s in %v", name, slices.Collect(maps.Keys(out)))
		}
	}
	if strings.Contains(out["bot.json"], "anna") {
		t.Error(out["bot.json"])
	}
}

func TestTheWatchedPartOfAPageIsCleanedToo(t *testing.T) {
	t.Parallel()
	const value = "very-private-value"
	f := setup(t)
	f.secret(t, "KEY", value)
	b := f.bot(t, "")
	_, err := f.app.Routines.Create(t.Context(), domain.RoutineInput{BotID: b.ID, Name: "Watch", Prompt: "x", Triggers: []domain.Trigger{{Type: domain.TriggerWatch,
		Watch: &domain.WatchConfig{EverySeconds: 3600, Source: domain.WatchSource{Kind: domain.WatchURL, URL: "https://example.com/", Selector: "#" + value}}}}}, domain.CreatedByUser)
	if err != nil {
		t.Fatal(err)
	}
	if look, err := f.Look(t.Context(), b.ID); err != nil || len(look.Findings) != 1 {
		t.Errorf("%+v %v", look.Findings, err)
	}
	if out := f.export(t, b.ID, botfile.Choice{})["bot.json"]; strings.Contains(out, value) || !strings.Contains(out, "selector") {
		t.Error(out)
	}
}
