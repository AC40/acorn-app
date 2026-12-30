package botfile

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func targz(t *testing.T, pairs ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for i := 0; i < len(pairs); i += 2 {
		if err := w.WriteHeader(&tar.Header{Name: pairs[i], Mode: 0o644, Size: int64(len(pairs[i+1])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(pairs[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const hermesSkill = "---\nname: arxiv\ndescription: Finds papers on arXiv.\n---\n\nSearch, then read the abstract.\n"

func hermesExport(t *testing.T) []byte {
	return targz(t,
		"research-bot/SOUL.md", "You are a careful research assistant.\n",
		"research-bot/distribution.yaml", "name: research-bot\nversion: 1.0.0\ndescription: \"Reads papers, and says what is new\"\nauthor: Ada  # the maker\nenv_requires:\n  - name: SERPAPI_KEY\n    description: \"for search\"\n  - name: \"OPENAI_API_KEY\"\nlicense: MIT\n",
		"research-bot/cron/jobs.json", `{"jobs": [
			{"id": "a", "name": "Morning papers", "prompt": "List new papers.", "skills": ["arxiv"], "schedule": {"kind": "cron", "expr": "0 8 * * 1-5", "display": "weekdays"}, "timezone": "America/New_York"},
			{"id": "b", "name": "Pulse", "prompt": "Check the feed.", "schedule": {"kind": "interval", "minutes": 120}},
			{"id": "c", "name": "Once", "prompt": "Say hello.", "schedule": {"kind": "once", "run_at": "2026-01-01T00:00:00"}},
			{"id": "d", "name": "Script", "script": "backup.sh", "no_agent": true, "schedule": {"kind": "cron", "expr": "0 3 * * *"}}]}`,
		"research-bot/memories/MEMORY.md", "The user reads papers on Mondays.\n§\nThe lab\nis in Oldtown.\n§\n",
		"research-bot/memories/USER.md", "Prefers short answers.",
		"research-bot/mcp.json", `{"mcpServers": {"zotero": {"command": "x"}, "arxiv-search": {"url": "https://example.com"}}}`,
		"research-bot/skills/.bundled_manifest", "github-pr:abc123\nplain-old\n",
		"research-bot/skills/research/arxiv/SKILL.md", hermesSkill,
		"research-bot/skills/research/arxiv/scripts/find.py", "print('x')\n",
		"research-bot/skills/dev/github-pr/SKILL.md", "---\nname: github-pr\ndescription: Came with Hermes.\n---\n\nSteps.\n",
		"research-bot/sessions/2026/copy/SOUL.md", "An old chat.",
		"research-bot/auth.json", `{"token": "private"}`,
		"research-bot/.env", "OPENAI_API_KEY=private")
}

func TestAHermesExportIsRead(t *testing.T) {
	t.Parallel()
	c, err := read(t.Context(), hermesExport(t))
	if err != nil {
		t.Fatal(err)
	}
	b := c.Bot
	if b.Name != "research-bot" || b.Role != "Reads papers, and says what is new" || b.Instructions != "You are a careful research assistant." || c.from != (Source{Kind: SourceHermes, Author: "Ada"}) {
		t.Errorf("bot: %+v from %+v", b, c.from)
	}
	if !b.Permissions.Shell || !b.Permissions.Network || b.Approvals != "" || b.Brain != nil {
		t.Errorf("it asks for commands and the internet, and for nothing else: %+v", b)
	}
	if want := []string{"The user reads papers on Mondays.", "The lab\nis in Oldtown.", "Prefers short answers."}; !slices.Equal(c.memories, want) {
		t.Errorf("memories: %q", c.memories)
	}
	if !slices.Equal(c.Secrets, []string{"SERPAPI_KEY", "OPENAI_API_KEY"}) || !slices.Equal(c.Connections, []string{"arxiv-search", "zotero"}) {
		t.Errorf("needs: %q %q", c.Secrets, c.Connections)
	}
	if len(c.Routines) != 2 {
		t.Fatalf("routines: %+v", c.Routines)
	}
	first, second := c.Routines[0], c.Routines[1]
	if s := first.Triggers[0].Schedule; first.Name != "Morning papers" || first.Prompt != "Use the skill $arxiv.\n\nList new papers." || s.Cron != "0 8 * * 1-5" || s.Timezone != "America/New_York" {
		t.Errorf("first: %+v %+v", first, s)
	}
	if s := second.Triggers[0].Schedule; s.Type != "interval" || s.EverySeconds != 7200 {
		t.Errorf("second: %+v", s)
	}
	if c.found == nil || len(c.found.Skills) != 1 || c.found.Skills[0].Name != "arxiv" || c.found.Skills[0].File("scripts/find.py") == nil {
		t.Errorf("skills: %+v", c.found)
	}
	notes := strings.Join(c.notes, "\n")
	for _, want := range []string{"2 jobs of the agent are left out", "1 skill that comes with Hermes is left out."} {
		if !strings.Contains(notes, want) {
			t.Errorf("no note %q in:\n%s", want, notes)
		}
	}
	if all := strings.Join(append(c.memories, b.Instructions, notes), " "); strings.Contains(all, "private") || strings.Contains(all, "old chat") {
		t.Errorf("a sign-in or a chat came along: %s", all)
	}
}

func TestTheModelOfAHermesAgentIsRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ config, provider, model string }{
		"openrouter":                        {"# Hermes\nmodel:\n  # the default\n  default: \"anthropic/claude-opus-4.6\"  # best\n\n  provider: openrouter\n  base_url: https://openrouter.ai/api/v1\n  api_key: private\nterminal:\n  default: other\n", "openrouter", "anthropic/claude-opus-4.6"},
		"the key model, by Windows":         {"model:\r\n    provider: 'openrouter'\r\n    model: qwen/qwen3-coder:free\r\n", "openrouter", "qwen/qwen3-coder:free"},
		"anthropic writes hyphens":          {"model:\n  default: anthropic/claude-opus-4.6\n  provider: anthropic\n", "anthropic", "claude-opus-4-6"},
		"openai":                            {"model:\n  default: gpt-5.4\n  provider: openai-api\n  base_url: \"\"\n", "openai", "gpt-5.4"},
		"gemini":                            {"model:\n  default: google/gemini-3-pro\n  provider: Gemini\n", "google", "gemini-3-pro"},
		"what lies deeper is not the model": {"model:\n  provider: anthropic\n  extra:\n    default: x\n  default: claude-sonnet-5\n", "anthropic", "claude-sonnet-5"},

		"no file":                      {"", "", ""},
		"no model":                     {"terminal:\n  default: gpt-5\n  provider: openai\n", "", ""},
		"an empty model":               {"model:\n  default: \"\"\n  provider: openrouter\n", "", ""},
		"no provider":                  {"model: anthropic/claude-opus-4.6\n", "", ""},
		"a provider found by its keys": {"model:\n  default: gpt-5\n  provider: auto\n", "", ""},
		"a provider Acorn lacks":       {"model:\n  default: hermes-4\n  provider: nous\n", "", ""},
		"a server of its own":          {"model:\n  default: gpt-5\n  provider: openai\n  base_url: http://127.0.0.1:1234/v1\n", "", ""},
		"the model of another maker":   {"model:\n  default: openai/gpt-5\n  provider: anthropic\n", "", ""},
		"openrouter without a maker":   {"model:\n  default: gpt-5\n  provider: openrouter\n", "", ""},
		"a model that is a sentence":   {"model:\n  default: gpt-5 and more\n  provider: openai\n", "", ""},
		"a model that does not end":    {"model:\n  default: " + strings.Repeat("x", 201) + "\n  provider: openai\n", "", ""},
		"a key in place of a model":    {"model:\n  default: sk-fake-fake-fake-fake-fake\n  provider: openai\n", "", ""},
		"no text":                      {"model:\n  default: gpt-5\n  provider: openai\n\xff", "", ""},
		"too large":                    {"model:\n  default: gpt-5\n  provider: openai\n" + strings.Repeat("#", hermesText), "", ""},
	} {
		c, err := read(t.Context(), targz(t, "desk/SOUL.md", "Be kind.", "desk/config.yaml", tc.config, "desk/sessions/config.yaml", "model:\n  default: gpt-1\n  provider: openai\n"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		b := c.Bot.Brain
		switch {
		case tc.model == "" && b != nil:
			t.Errorf("%s: %+v", name, *b)
		case tc.model != "" && (b == nil || b.Check() != nil || b.Provider != tc.provider || b.Model != tc.model):
			t.Errorf("%s: %+v", name, b)
		}
	}
}

func TestWhereAHermesAgentLies(t *testing.T) {
	t.Parallel()
	soul := "Be kind."
	for name, tc := range map[string]struct {
		data []byte
		from hermesFrom
		want string
	}{
		"a repository":             {targz(t, "helper-main/SOUL.md", soul, "helper-main/README.md", "x"), hermesFrom{name: "helper", repository: true}, "helper"},
		"its manifest says more":   {targz(t, "helper-main/SOUL.md", soul, "helper-main/distribution.yaml", "name: 'Desk Helper'\n"), hermesFrom{name: "helper", repository: true}, "Desk Helper"},
		"a folder of it":           {targz(t, "many-main/SOUL.md", "The wrong one.", "many-main/agents/desk/SOUL.md", soul), hermesFrom{name: "many", folder: "agents/desk", repository: true}, "many"},
		"a folder without one":     {targz(t, "many-main/SOUL.md", soul), hermesFrom{name: "many", folder: "agents/desk", repository: true}, ""},
		"the files at the top":     {targz(t, "SOUL.md", soul, "config.yaml", "model: x"), hermesFrom{}, "Hermes"},
		"the first agent":          {targz(t, "default/SOUL.md", soul), hermesFrom{}, "Hermes"},
		"only deep down":           {targz(t, "a/b/c/SOUL.md", soul), hermesFrom{}, ""},
		"nothing of Hermes":        {targz(t, "notes/README.md", "x"), hermesFrom{}, ""},
		"a path out of the folder": {targz(t, "../SOUL.md", soul), hermesFrom{}, ""},
	} {
		c, err := fromHermes(t.Context(), tc.data, tc.from)
		switch {
		case tc.want == "" && !errors.Is(err, ErrInvalid):
			t.Errorf("%s: %+v, %v", name, c.Bot, err)
		case tc.want != "" && (err != nil || c.Bot.Name != tc.want || c.Bot.Instructions == "The wrong one."):
			t.Errorf("%s: %+v, %v", name, c.Bot, err)
		}
	}
	if _, err := read(t.Context(), []byte{0x1f, 0x8b, 1, 2, 3}); err == nil || !strings.Contains(err.Error(), "not a bot file") {
		t.Errorf("a damaged file: %v", err)
	}
}

const grokTestPage = `<!DOCTYPE html><html><head><title>Desk Owl · Bot Marketplace | Grok</title>
<meta name="description" content="Keeps the team desk tidy. Sorts what comes in, and asks before it sends anything."/>
<meta property="og:title" content="Desk Owl · Bot Marketplace | Grok"/></head><body>
<script>(self.__next_f=self.__next_f||[]).push([0])</script>
<header><nav><ul><li><a href="/pricing">Pricing</a></li></ul></nav></header>
<h1>Desk <span>Owl</span></h1><p>Keeps the team desk tidy. Sorts what comes in…</p>
<div><span aria-hidden="true" class="share-template-mark" style="width:132px;height:132px;--share-coat-light:#1CC3B0;--share-coat-dark:#00A592"><svg></svg></span></div>
<dl><div><dt>Made by</dt><dd><span><img alt="" src="x.png"/>Mira Stone</span></dd></div><div><dt>Apps</dt><dd><ul><li><button aria-label="Tracker"></button></li></ul></dd></div></dl>
<section aria-labelledby="knows"><h2 id="knows">What it already knows</h2><ul>
<li><div><p>The desk opens at nine.</p></div></li><li><div><p>Invoices go to Mira.</p></div></li></ul><button>Show all 3</button></section>
<section aria-labelledby="skills"><h2 id="skills">Playbooks it can run</h2><ul>
<li><div><p>Sort the inbox</p><p>Use when new mail came in.</p></div></li><li><div><p>Weekly review</p></div></li></ul></section>
<section aria-labelledby="routines"><h2 id="routines">Jobs that run on their own</h2><ul>
<li><div><p>morning-sort</p><p>Cron 30 7 * * 1-5 (weekdays 7:30 local). Sorts the mail of the night; stays quiet when there is none.</p></div></li>
<li><div><p>on-request</p><p>Runs when a teammate asks for a summary.</p></div></li></ul></section>
<section aria-labelledby="integrations"><h2 id="integrations">Apps it can use</h2><ul><li><span><img alt=""/></span><div><p>Tracker</p><p>Tasks of the team.</p></div></li></ul></section>
<section aria-labelledby="related"><h2 id="related">More</h2><ul><li><span class="share-template-mark" style="width:40px;height:40px;--share-coat-light:#FF5EB1;--share-coat-dark:#E02A88"></span><div><p>Another Bot</p><p>Not this one.</p></div></li></ul></section>
<script>self.__next_f.push([1,"5:[\"$\",\"$L60\",null,{\"notes\":[\"The desk opens at nine.\",\"Invoices go to Mira.\",\"Say \\\"we\\\", not \\\"I\\\".\"]}]\n"])</script>
` + grokMarks + `</body></html>`

const grokMarks = `<script>self.__next_f.push([1,"66:[\"$\",\"li\",\"another-bot\",{\"children\":[[\"$\",\"span\",null,{\"aria-hidden\":true,\"style\":{\"width\":40,\"height\":40,\"--share-coat-light\":\"#FF5EB1\",\"--share-coat-dark\":\"#E02A88\"},\"children\":[\"$\",\"$L59\",null,{\"size\":40,\"shape\":\"cylinder\",\"state\":\"idle\"}]}]]}]\n67:[\"$\",\"span\",null,{\"aria-hidden\":true,\"style\":{\"width\":132,\"height\":132,\"--share-coat-light\":\"#1CC3B0\",\"--share-coat-dark\":\"#00A592\"},\"children\":[\"$\",\"$L59\",null,{\"size\":132,\"shape\":\"wedge\",\"state\":\"idle\"}]}]\n"])</script>`

func TestAGrokPageIsRead(t *testing.T) {
	t.Parallel()
	c, err := fromGrok([]byte(grokTestPage), "https://grok.com/marketplace/bots/desk-owl")
	if err != nil {
		t.Fatal(err)
	}
	b := c.Bot
	if b.Name != "Desk Owl" || b.Role != "Keeps the team desk tidy." || c.from != (Source{Kind: SourceGrok, URL: "https://grok.com/marketplace/bots/desk-owl", Author: "Mira Stone"}) {
		t.Errorf("bot: %+v from %+v", b, c.from)
	}
	if !strings.HasPrefix(b.Instructions, "Keeps the team desk tidy. Sorts what comes in, and asks before it sends anything.\n\n## Playbooks it had at Grok") ||
		!strings.Contains(b.Instructions, "\n- Sort the inbox: Use when new mail came in.\n- Weekly review") || strings.Contains(b.Instructions, "Another Bot") {
		t.Errorf("instructions: %s", b.Instructions)
	}
	if want := []string{"The desk opens at nine.", "Invoices go to Mira.", `Say "we", not "I".`}; !slices.Equal(c.memories, want) {
		t.Errorf("all it knows, not only what shows: %q", c.memories)
	}
	if len(c.Routines) != 2 {
		t.Fatalf("routines: %+v", c.Routines)
	}
	if r := c.Routines[0]; r.Name != "morning-sort" || r.Prompt != "Sorts the mail of the night; stays quiet when there is none." || r.Triggers[0].Schedule.Cron != "30 7 * * 1-5" {
		t.Errorf("a job by the clock: %+v", r)
	}
	if r := c.Routines[1]; r.Prompt != "Runs when a teammate asks for a summary." || len(r.Triggers) != 0 {
		t.Errorf("a job without a time: %+v", r)
	}
	if !slices.Equal(c.Connections, []string{"Tracker"}) || !strings.Contains(strings.Join(c.notes, " "), "2 playbooks, but not their steps") {
		t.Errorf("apps %q, notes %q", c.Connections, c.notes)
	}

	long := "Grüße to the desk: " + strings.Repeat("a long note ", 30)
	row := fmt.Sprintf("62:T%x,%s", len(long), long)
	quoted, _ := json.Marshal(row + "5:[\"$\",\"$L60\",null,{\"notes\":[\"Short.\",\"$62\"]}]\n")
	page := grokTestPage[:strings.Index(grokTestPage, "<script>self.__next_f.push([1,")] + "<script>self.__next_f.push([1," + string(quoted) + "])</script></body></html>"
	if c, err := fromGrok([]byte(page), ""); err != nil || !slices.Equal(c.memories, []string{"Short.", long}) {
		t.Errorf("a note in a row of its own: %q, %v", c.memories, err)
	}
	if c, err := fromGrok([]byte(strings.Replace(page, "62:T", "63:T", 1)), ""); err != nil || !slices.Equal(c.memories, []string{"The desk opens at nine.", "Invoices go to Mira."}) {
		t.Errorf("a note that points nowhere: %q, %v", c.memories, err)
	}

	c, err = fromGrok([]byte(strings.Replace(grokTestPage, `\"notes\"`, `\"other\"`, 1)), "")
	if err != nil || len(c.memories) != 2 {
		t.Errorf("only what shows: %q, %v", c.memories, err)
	}
	for name, page := range map[string]string{"another page": "<html><head><title>Not found</title></head><body><h1></h1><p>Nothing here.</p></body></html>", "no page": ""} {
		if c, err := fromGrok([]byte(page), ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %+v, %v", name, c.Bot, err)
		}
	}
}

func TestAnAnswerIsRead(t *testing.T) {
	t.Parallel()
	text := "Sure! Here is {everything} about me:\n\n```json\n" + `{
  "name": "Atlas",
  "role": "Plans trips",
  "instructions": ["Be brief.", "Ask before you book."],
  "memories": ["Likes window seats", {"text": "Flies from Oldtown"}, "", 7],
  "routines": [
    {"name": "Fares", "prompt": "Check the fares.", "cron": "0 7 * * *", "timezone": "Europe/Berlin"},
    {"name": "Pulse", "prompt": "Look at the news.", "everyMinutes": 90},
    {"prompt": "Pack list, when asked."},
    {"name": "Empty"},
    "not a routine"],
  "skills": [{"name": "Book a Flight!", "description": "When a trip is \"on\"", "instructions": "1. Compare.\n2. Ask."}, {"name": "No steps"}],
  "connections": "Calendar\n- Mail",
  "secrets": ["AIRLINE_KEY", "sk-fake-fake-fake-fake-fake"],
  "abilities": {"commands": false, "internet": "yes"}
}` + "\n```\nLet me know if you need more."
	c, err := fromAnswer(t.Context(), text)
	if err != nil {
		t.Fatal(err)
	}
	b := c.Bot
	if b.Name != "Atlas" || b.Role != "Plans trips" || b.Instructions != "Be brief.\nAsk before you book." || c.from.Kind != SourceAnswer || b.Permissions.Shell || !b.Permissions.Network {
		t.Errorf("bot: %+v", b)
	}
	if !slices.Equal(c.memories, []string{"Likes window seats", "Flies from Oldtown", "7"}) || !slices.Equal(c.Connections, []string{"Calendar", "Mail"}) {
		t.Errorf("memories %q, connections %q", c.memories, c.Connections)
	}
	if !slices.Equal(c.Secrets, []string{"AIRLINE_KEY"}) || !strings.Contains(strings.Join(c.notes, " "), "looks like a password or a key") {
		t.Errorf("a key that was written out stays out, with a note: %q %q", c.Secrets, c.notes)
	}
	if len(c.Routines) != 3 || c.Routines[0].Triggers[0].Schedule.Timezone != "Europe/Berlin" || c.Routines[1].Triggers[0].Schedule.EverySeconds != 5400 ||
		c.Routines[2].Name != "Routine 3" || len(c.Routines[2].Triggers) != 0 {
		t.Errorf("routines: %+v", c.Routines)
	}
	if c.found == nil || len(c.found.Skills) != 1 || c.found.Skills[0].Name != "book-a-flight" || c.found.Skills[0].Description != `When a trip is "on"` {
		t.Errorf("skills: %+v", c.found)
	}

	curly := "{“name”: “Pip”, “role”: “Helps”}"
	if c, err := fromAnswer(t.Context(), curly); err != nil || c.Bot.Name != "Pip" {
		t.Errorf("quotes that a chat app made curly: %+v, %v", c.Bot, err)
	}
	for name, text := range map[string]string{"prose": "I am Atlas and I plan trips.", "another object": `{"city": "Oldtown"}`, "nothing": "  ", "cut off": `{"name": "Atlas", "role": "x", "instructions": "Be`} {
		if _, err := fromAnswer(t.Context(), text); !errors.Is(err, errNoBot) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := fromAnswer(t.Context(), `{"name": "", "role": "x"}`); !errors.Is(err, ErrInvalid) {
		t.Errorf("no name: %v", err)
	}
}

var (
	HermesExport = hermesExport
	Targz        = targz
)

const GrokTestPage = grokTestPage

const grokSharePage = `<!DOCTYPE html><html><head><title>Lantern by Mira</title>
<meta name="description" content="Keeps a reading list. It finds what is new each week, and says why it..."/></head>
<body><section><h1>Lantern</h1><p>by Mira</p><p>Keeps a reading list. It finds what is new each week, and says why it matters.</p>
<div><p>This bot was made by somebody else.</p><a href="grokbot://app/v1/bot-template?id=Ab3_xY-9kQ">Add to Grok Bot</a></div></section>
` + grokShareData + `</body></html>`

const grokShareData = `<script>self.__next_f.push([1,"5b:[\"$\",\"$L81\",null,{\"state\":{\"queries\":[{\"state\":{\"data\":{\"id\":\"Ab3_xY-9kQ\",\"ownerType\":\"USER\",\"sharerName\":\"Mira Stone\",\"botName\":\"Lantern\",\"description\":\"Keeps a reading list. It finds what is new each week, and says why it matters.\",\"color\":\"#00C972\",\"shape\":\"flower\"}}}]}}]\n"])</script>`

const GrokSharePage = grokSharePage

func TestTheLinkOfASharedGrokBotIsRead(t *testing.T) {
	t.Parallel()
	const about = "Keeps a reading list. It finds what is new each week, and says why it matters."
	c, err := fromGrokShare([]byte(grokSharePage), "https://grok.com/product/bot/Ab3_xY-9kQ")
	if err != nil {
		t.Fatal(err)
	}
	if c.Bot.Name != "Lantern" || c.Bot.Role != "Keeps a reading list." || c.Bot.Instructions != about {
		t.Errorf("%+v", c.Bot)
	}
	if c.from != (Source{Kind: SourceGrok, URL: "https://grok.com/product/bot/Ab3_xY-9kQ", Author: "Mira Stone"}) {
		t.Errorf("%+v", c.from)
	}
	if len(c.memories)+len(c.Routines)+len(c.Connections) != 0 || len(c.notes) != 1 || !strings.Contains(c.notes[0], "not public") {
		t.Errorf("%v %v %v %q", c.memories, c.Routines, c.Connections, c.notes)
	}

	plain := strings.Replace(grokSharePage, grokShareData, "", 1)
	if c, err = fromGrokShare([]byte(plain), ""); err != nil || c.Bot.Name != "Lantern" || c.from.Author != "Mira" || c.Bot.Instructions != about {
		t.Errorf("without the data: %+v %+v %v", c.Bot, c.from, err)
	}
	other := strings.Replace(grokSharePage, `botName\":\"Lantern`, `botName\":\"Somebody Else`, 1)
	if c, err = fromGrokShare([]byte(other), ""); err != nil || c.Bot.Name != "Lantern" || c.from.Author != "Mira" {
		t.Errorf("the data of another bot: %+v %+v %v", c.Bot, c.from, err)
	}
	if _, err = fromGrokShare([]byte(`<html><body><h1>Page not found</h1></body></html>`), ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("a page with no bot: %v", err)
	}
}

func TestAGrokBotKeepsItsColorAndTheClosestShape(t *testing.T) {
	t.Parallel()
	market := func(old, now string) avatar {
		t.Helper()
		if !strings.Contains(grokTestPage, old) {
			t.Fatalf("the page has no %s", old)
		}
		c, err := fromGrok([]byte(strings.ReplaceAll(grokTestPage, old, now)), "")
		if err != nil {
			t.Fatal(err)
		}
		return c.Bot.Avatar
	}
	shared := func(old, now string) avatar {
		t.Helper()
		if !strings.Contains(grokSharePage, old) {
			t.Fatalf("the page has no %s", old)
		}
		c, err := fromGrokShare([]byte(strings.ReplaceAll(grokSharePage, old, now)), "")
		if err != nil || c.from.Author != "Mira Stone" {
			t.Fatalf("%+v %v", c.from, err)
		}
		return c.Bot.Avatar
	}
	const color, shape = `\"color\":\"#00C972\"`, `\"shape\":\"flower\"`
	cyan, green := []string{"#1CC3B0", "#088E7F", "#A0E6DE"}, []string{"#00C972", "#00954E", "#94E8C4"}

	if a := market("wedge", "wedge"); a.Shape != "house" || !slices.Equal(a.Colors, cyan) {
		t.Errorf("a page of the marketplace: %+v", a)
	}
	if a := shared("flower", "flower"); a.Shape != "crown" || !slices.Equal(a.Colors, green) {
		t.Errorf("a shared bot: %+v", a)
	}
	for grok, acorn := range grokShapes {
		if !slices.Contains(domain.AvatarChoices, acorn) {
			t.Errorf("%s becomes %s, which nobody can choose", grok, acorn)
		}
		if a := shared("flower", grok); a.Shape != acorn {
			t.Errorf("%s became %s, not %s", grok, a.Shape, acorn)
		}
	}
	if a := shared("flower", " Teardrop "); a.Shape != "acorn" {
		t.Errorf("a name in other letters: %+v", a)
	}

	stable := shared("flower", "dodecahedron")
	if !slices.Contains(domain.AvatarChoices, stable.Shape) || !slices.Equal(stable.Colors, green) {
		t.Errorf("an unknown shape: %+v", stable)
	}
	for name, now := range map[string]string{"missing": `\"other\":1`, "null": `\"shape\":null`, "a number": `\"shape\":7`, "a list": `\"shape\":[\"flower\"]`,
		"empty": `\"shape\":\"\"`, "a path": `\"shape\":\"../../fox\"`, "very long": `\"shape\":\"` + strings.Repeat("x", 9000) + `\"`} {
		if a := shared(shape, now); a.Shape != stable.Shape || a.Seed != stable.Seed || !slices.Equal(a.Colors, green) {
			t.Errorf("a shape that is %s: %+v, not %+v", name, a, stable)
		}
	}
	if a := market("wedge", "dodecahedron"); a.Shape != market("--share-coat-light\\", "--other\\").Shape || !slices.Equal(a.Colors, cyan) {
		t.Errorf("an unknown shape in the marketplace: %+v", a)
	}

	if a := market(" style=", " data-style="); len(a.Colors) != 3 || slices.Equal(a.Colors, cyan) || a.Shape == "mug" {
		t.Errorf("a page without its own mark took the one of another bot: %+v", a)
	}
	for name, now := range map[string]string{"missing": `\"other\":1`, "null": `\"color\":null`, "a number": `\"color\":7`, "a name": `\"color\":\"green\"`,
		"short": `\"color\":\"#0C7\"`, "no hex": `\"color\":\"#00C97G\"`, "more than a color": `\"color\":\"#00C972;x\"`} {
		a := shared(color, now)
		if a.Shape != "crown" || len(a.Colors) != 3 || slices.Equal(a.Colors, green) || slices.ContainsFunc(a.Colors, func(c string) bool { return !hexColor.MatchString(c) }) {
			t.Errorf("a color that is %s: %+v", name, a)
		}
	}
	if a := market("#1CC3B0", "url(x)"); a.Shape != "house" || len(a.Colors) != 3 || !hexColor.MatchString(a.Colors[0]) {
		t.Errorf("a malformed color in the marketplace: %+v", a)
	}
}
