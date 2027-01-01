package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/usage"
	"acorn/internal/voice"
)

func (h *harness) withVoice(elevenLabs string) {
	h.withVoiceOf(voice.Deps{ElevenLabsURL: elevenLabs})
}

func (h *harness) withVoiceOf(d voice.Deps) {
	d.Store, d.Engine, d.Bus, d.Approvals, d.Usage = h.app.Store, h.app.Engine, h.app.Bus, h.app.Approvals, h.app.Usage
	h.app.API.Voice = voice.New(d, voice.LiveKit{APIKey: "k", APISecret: "s"}, nil, "worker-secret")
}

type call struct {
	*harness
	bot  domain.Bot
	base string
}

func newCall(t *testing.T, script fakeruntime.Script) *call { return newCallWith(t, script, "") }

func newCallWith(t *testing.T, script fakeruntime.Script, elevenLabs string) *call {
	t.Helper()
	h := newHarness(t, script)
	h.withVoice(elevenLabs)
	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, nil)
	c := &call{harness: h, bot: h.createBot("Ada", nil)}
	c.start()
	return c
}

func (c *call) start() voice.Join {
	c.t.Helper()
	var join voice.Join
	c.do("POST", "/api/threads/"+c.bot.ThreadID+"/voice", map[string]any{}, 200, &join)
	c.base = "/api/internal/voice/sessions/" + join.SessionID
	return join
}

func (c *call) worker(method, path string, body any, want int, out any) []byte {
	c.t.Helper()
	return c.send(c.request("worker-secret", method, c.base+path, body), want, out)
}

func (c *call) config() (cfg voice.WorkerConfig) {
	c.t.Helper()
	c.worker("GET", "", nil, 200, &cfg)
	return cfg
}

func (c *call) follow(path, text string) func() voice.TurnEvent {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	c.t.Cleanup(cancel)
	res, err := http.DefaultClient.Do(c.request("worker-secret", "POST", c.base+path, map[string]string{"text": text}).WithContext(ctx))
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != 200 {
		c.t.Fatalf("%s: %d", path, res.StatusCode)
	}
	lines := bufio.NewScanner(res.Body)
	return func() (ev voice.TurnEvent) {
		c.t.Helper()
		if !lines.Scan() {
			c.t.Fatalf("%s ended: %v", path, lines.Err())
		}
		if err := json.Unmarshal(lines.Bytes(), &ev); err != nil {
			c.t.Fatal(err)
		}
		return ev
	}
}

func (c *call) turn(path, text string) (types []string, reply string) {
	c.t.Helper()
	raw := c.worker("POST", path, map[string]string{"text": text}, 200, nil)
	for line := range strings.Lines(string(raw)) {
		var ev voice.TurnEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			c.t.Fatal(err)
		}
		types = append(types, string(ev.Type))
		if ev.Type == "delta" {
			reply += ev.Text
		}
	}
	return types, reply
}

func TestVoiceProviderIsNotABrain(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var p domain.ProviderInfo
	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, &p)
	if p.Purpose != "voice" || !p.Configured || p.Kind != domain.ProviderElevenLabs {
		t.Fatalf("provider %+v", p)
	}
	var brains domain.BrainsResponse
	h.do("GET", "/api/brains", nil, 200, &brains)
	for _, b := range brains.Providers {
		if b.ID == "elevenlabs" {
			t.Fatal("ElevenLabs is offered as a brain")
		}
	}
	h.do("GET", "/api/voice", nil, 501, nil)
}

func TestVoiceSessionStreamsTheBotsReply(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.withVoice("")
	b := h.createBot("Echo", nil)

	var info struct {
		Status voice.Status `json:"status"`
	}
	h.do("GET", "/api/voice", nil, 200, &info)
	if info.Status.State != "needs_key" {
		t.Fatalf("status %+v", info.Status)
	}
	h.do("POST", "/api/threads/"+b.ThreadID+"/voice", map[string]any{}, 409, nil)

	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, nil)
	var set voice.Settings
	h.do("PATCH", "/api/voice/settings", map[string]any{"speed": 1.1, "language": "DE"}, 200, &set)
	if set.Speed != 1.1 || set.Language != "de" || set.VoiceID == "" || !set.Interruptions {
		t.Fatalf("settings %+v", set)
	}
	h.do("PATCH", "/api/voice/settings", map[string]any{"secondLanguage": "EN"}, 200, &set)
	if set.Language != "de" || set.SecondLanguage != "en" {
		t.Fatalf("languages %+v", set)
	}
	h.do("PATCH", "/api/voice/settings", map[string]any{"secondLanguage": "not a code"}, 400, nil)
	for _, first := range []string{"en", ""} {
		h.do("PATCH", "/api/voice/settings", map[string]any{"language": "de", "secondLanguage": "en"}, 200, nil)
		h.do("PATCH", "/api/voice/settings", map[string]any{"language": first}, 200, &set)
		if set.Language != first || set.SecondLanguage != "" {
			t.Fatalf("languages after %q: %+v", first, set)
		}
	}
	h.do("PATCH", "/api/voice/settings", map[string]any{"language": "de"}, 200, nil)
	h.do("PATCH", "/api/voice/settings", map[string]any{"speed": 3}, 400, nil)
	h.do("PATCH", "/api/voice/settings", map[string]any{"model": "gpt-4o"}, 400, nil)

	c := &call{harness: h, bot: b}
	join := c.start()
	if join.Token == "" || !strings.HasPrefix(join.URL, "ws://127.0.0.1:7880") || join.SessionID == "" {
		t.Fatalf("join %+v", join)
	}

	h.do("GET", c.base, nil, 401, nil)
	cfg := c.config()
	if cfg.ElevenLabs != "made-up-voice-key" || cfg.ThreadID != b.ThreadID || cfg.BotName != "Echo" || cfg.Settings.Speed != 1.1 {
		t.Fatalf("config %+v", cfg)
	}

	c.worker("POST", "/usage", map[string]any{"uses": []map[string]any{{"kind": "stt", "model": "scribe_v3_live", "seconds": 3600}}}, 204, nil)
	var spent usage.Spending
	h.do("PATCH", "/api/usage/spending", map[string]any{"botId": b.ID, "limitUsd": 0.2}, 200, &spent)
	if len(spent.Bots) != 1 || spent.Bots[0].SpentUSD < 0.2 {
		t.Fatalf("spent %+v", spent)
	}
	h.do("POST", "/api/threads/"+b.ThreadID+"/voice", map[string]any{}, 409, nil)
	h.do("PATCH", "/api/usage/spending", map[string]any{"botId": b.ID, "limitUsd": nil}, 200, nil)

	types, reply := c.turn("/turn", "hello there")
	if types[len(types)-1] != "done" || !strings.Contains(reply, "hello there") {
		t.Fatalf("reply %q, events %v", reply, types)
	}
	items := h.waitItems(b.ThreadID, func(its []domain.Item) bool { return len(its) >= 2 })
	var d domain.UserMessageData
	_ = json.Unmarshal(items[0].Data, &d)
	if items[0].Kind != domain.KindUserMessage || !d.Voice {
		t.Fatalf("first item %+v", items[0])
	}

	c.worker("DELETE", "", nil, 204, nil)
	c.worker("GET", "", nil, 404, nil)
}

func TestVoiceTalkerCall(t *testing.T) {
	t.Parallel()
	c := newCall(t, nil)
	if cfg := c.config(); cfg.Talker != nil {
		t.Fatalf("talker without a key: %+v", cfg.Talker)
	}
	c.do("PUT", "/api/providers/openrouter", map[string]any{"apiKey": "made-up-router-key"}, 200, nil)
	c.start()
	cfg := c.config()
	if cfg.Talker == nil || cfg.Talker.ID != voice.Talkers[0].ID || cfg.Talker.APIKey != "made-up-router-key" || !strings.Contains(cfg.Prompt, "You are Ada") {
		t.Fatalf("talker %+v, prompt %q", cfg.Talker, cfg.Prompt)
	}

	c.worker("POST", "/log", voice.Line{Role: "user", Text: "My cat is called Biscuit."}, 204, nil)
	c.worker("POST", "/log", voice.Line{Role: "assistant", Text: "Nice na", Interrupted: true}, 204, nil)
	c.worker("POST", "/log", voice.Line{Role: "system", Text: "x"}, 400, nil)
	items := c.waitItems(c.bot.ThreadID, func(its []domain.Item) bool { return len(its) >= 2 })
	var line domain.CallLineData
	_ = json.Unmarshal(items[1].Data, &line)
	if len(items) != 2 || items[0].Kind != domain.KindUserMessage || items[1].Kind != domain.KindAssistantMessage || line.Call == "" || !line.Interrupted {
		t.Fatalf("items %+v", items)
	}

	types, text := c.turn("/tasks", "Find a vet nearby.")
	if types[0] != "started" || types[len(types)-1] != "done" || !strings.Contains(text, "Find a vet nearby.") || !strings.Contains(text, "My cat is called Biscuit.") {
		t.Fatalf("events %v, text %q", types, text)
	}
	if _, text := c.turn("/tasks", "Now call them."); strings.Contains(text, "Biscuit") {
		t.Fatalf("old lines again: %q", text)
	}
	if out := c.worker("DELETE", "/tasks/none", nil, 200, nil); !strings.Contains(string(out), "false") {
		t.Fatalf("stopped a task that does not exist: %s", out)
	}

	c.worker("POST", "/remember", map[string]string{"text": "Sam is allergic to walnuts."}, 204, nil)
	if out := c.worker("POST", "/recall", map[string]string{"text": "walnuts"}, 200, nil); !strings.Contains(string(out), "allergic to walnuts") {
		t.Fatalf("recall %s", out)
	}
	c.start()
	if cfg := c.config(); !strings.Contains(cfg.Prompt, "allergic to walnuts") {
		t.Fatalf("the next call does not know the new fact: %q", cfg.Prompt)
	}

	c.do("PATCH", "/api/voice/settings", map[string]any{"talker": "nonsense"}, 400, nil)
	c.do("PATCH", "/api/voice/settings", map[string]any{"talker": voice.TalkerOff}, 200, nil)
	c.start()
	if cfg := c.config(); cfg.Talker != nil {
		t.Fatal("the talker is off but was sent")
	}
}

func TestVoiceCallHearsBackgroundTasks(t *testing.T) {
	t.Parallel()
	var c *call
	start := func(group, title, prompt string) {
		if _, err := c.app.Engine.StartTasks(context.Background(), engine.TaskStart{OwnerID: c.bot.ID, GroupID: group, Specs: []domain.TaskSpec{{Title: title, Prompt: prompt}}}); err != nil {
			t.Error(err)
		}
	}
	c = newCall(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "compare trains") && fakeruntime.SessionOf(r.Config()).TaskID() == "" {
			start("", "Train prices", "WAIT")
		}
		return taskScript(ctx, r, req)
	})
	other := c.createBot("Bob", nil)
	var g domain.Group
	c.do("POST", "/api/groups", map[string]any{"memberIds": []string{c.bot.ID, other.ID}}, 201, &g)
	start(g.ID, "Group work", "WAIT")
	start("", "Before the call", "WAIT")

	next := c.follow("/news", "")
	if ev := next(); ev.Type != "started" {
		t.Fatalf("first %+v", ev)
	}
	runs := func(what string, titles ...string) {
		t.Helper()
		for {
			ev := next()
			if ev.Type != "running" || strings.Contains(ev.Text, "Group work") {
				t.Fatalf("%s: %+v", what, ev)
			}
			if strings.Count(ev.Text, "\n") == len(titles) && !slices.ContainsFunc(titles, func(s string) bool { return !strings.Contains(ev.Text, s) }) {
				return
			}
		}
	}
	runs("at the start", "Before the call")
	raw := c.worker("POST", "/tasks", map[string]string{"text": "compare trains"}, 200, nil)
	if !strings.Contains(string(raw), `{"type":"done","background":true}`) {
		t.Fatalf("work that only started: %s", raw)
	}
	runs("after a start", "Before the call", "Train prices")
	c.do("POST", "/api/tasks/stop", map[string]any{"botId": c.bot.ID}, 200, nil)
	runs("after the end")

	start("", "Quick one", "Compare bus prices")
	for ev := next(); ; ev = next() {
		if ev.Type == "result" && ev.Text == "chat answer" {
			break
		}
		if ev.Type != "running" {
			t.Fatalf("news %+v", ev)
		}
	}
	if raw := c.worker("POST", "/tasks", map[string]string{"text": "say hello"}, 200, nil); strings.Contains(string(raw), "background") {
		t.Fatalf("an ordinary answer: %s", raw)
	}
}

func TestVoiceCancelStopsOnlySpokenTurns(t *testing.T) {
	t.Parallel()
	c := newCall(t, fakeruntime.WaitForCancel)
	var out struct{ Cancelled bool }
	c.do("POST", "/api/threads/"+c.bot.ThreadID+"/messages", map[string]any{"text": "typed"}, 201, nil)
	c.waitPrompts(1)
	c.worker("POST", "/cancel", nil, 200, &out)
	if out.Cancelled {
		t.Fatal("a typed message was stopped")
	}
	c.do("POST", "/api/threads/"+c.bot.ThreadID+"/cancel", nil, 200, nil)
	c.waitIdle(c.bot.ID)

	next := c.follow("/turn", "spoken")
	c.waitPrompts(2)
	c.worker("POST", "/cancel", nil, 200, &out)
	if !out.Cancelled {
		t.Fatal("the spoken turn was not stopped")
	}
	for ev := next(); ev.Type != "done"; ev = next() {
		if ev.Type != "delta" {
			t.Fatalf("event %+v", ev)
		}
	}
	c.waitIdle(c.bot.ID)
}

func TestVoiceTalksOnlyInABotsOwnChat(t *testing.T) {
	t.Parallel()
	c := newCall(t, taskScript)
	other := c.createBot("Bob", nil)
	var g domain.Group
	c.do("POST", "/api/groups", map[string]any{"memberIds": []string{c.bot.ID, other.ID}}, 201, &g)
	var task domain.Task
	c.do("POST", "/api/tasks", map[string]any{"botId": c.bot.ID, "prompt": "x"}, 201, &task)
	var side struct{ Side domain.SideChat }
	c.do("POST", "/api/bots/"+c.bot.ID+"/side", map[string]any{"text": "a question"}, 201, &side)
	for name, thread := range map[string]string{"group": g.ThreadID, "task": task.ThreadID, "side question": side.Side.ThreadID} {
		var e apiErr
		c.do("POST", "/api/threads/"+thread+"/voice", map[string]any{}, 409, &e)
		if e.Error.Code != "voice_group" {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func TestVoiceDictationAndVoices(t *testing.T) {
	t.Parallel()
	var name, sound, language string
	eleven := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/speech-to-text":
			f, hdr, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			b, _ := io.ReadAll(f)
			name, sound, language = hdr.Filename, string(b), r.FormValue("language_code")
			_, _ = w.Write([]byte(`{"text":" Ask when about the roof. "}`))
		case "/v2/voices":
			_, _ = w.Write([]byte(`{"voices":[{"voice_id":"g","name":"George","category":"premade"},{"voice_id":"m","name":"Mine","category":"cloned"}]}`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer eleven.Close()

	h := newHarness(t, nil)
	h.withVoice(eleven.URL)
	dictate := func(query string, want int, out any) {
		t.Helper()
		req := h.request(h.token, "POST", "/api/voice/transcribe"+query, nil)
		req.Body = io.NopCloser(strings.NewReader("the sound"))
		req.Header.Set("Content-Type", "application/octet-stream")
		h.send(req, want, out)
	}
	var e apiErr
	dictate("", 409, &e)
	if e.Error.Code != "voice_needs_key" {
		t.Fatalf("%+v", e)
	}
	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, nil)
	h.do("PATCH", "/api/voice/settings", map[string]any{"language": "de"}, 200, nil)
	h.do("POST", "/api/voice/terms", map[string]any{"term": "Nguyen", "heard": []string{"when"}}, 200, nil)

	var got struct{ Text string }
	dictate("?name=note.wav", 200, &got)
	if got.Text != "Ask Nguyen about the roof." || name != "note.wav" || sound != "the sound" || language != "de" {
		t.Fatalf("text %q from the file %q with %q in %q", got.Text, name, sound, language)
	}

	var voices []voice.Voice
	h.do("GET", "/api/voice/voices", nil, 200, &voices)
	if len(voices) != 2 || voices[0].Name != "Mine" || voices[1].ID != "g" || voices[1].Labels == nil {
		t.Fatalf("voices %+v", voices)
	}
}

func TestVoiceTermsAndBotVoice(t *testing.T) {
	t.Parallel()
	var got, spoken map[string]any
	eleven := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		spoken = map[string]any{"path": r.URL.Path}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		spoken["text"] = in["text"]
		if in["text"] == "broke" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"detail":{"status":"quota_exceeded","message":"This request exceeds your quota of 10000."}}`))
			return
		}
		_, _ = w.Write([]byte("mp3"))
	}))
	defer eleven.Close()
	c := newCallWith(t, nil, eleven.URL)

	var term voice.Term
	c.do("POST", "/api/voice/terms", map[string]any{"term": " Nguyen ", "say": "Win", "heard": []string{"when", "Nguyen", ""}}, 200, &term)
	if term.ID == "" || term.Term != "Nguyen" || len(term.Heard) != 1 {
		t.Fatalf("%+v", term)
	}
	c.do("POST", "/api/voice/terms", map[string]any{"term": "nguyen"}, 409, nil)
	c.do("POST", "/api/voice/terms", map[string]any{"term": ""}, 400, nil)
	c.do("PATCH", "/api/voice/terms/nope", map[string]any{"term": "x"}, 404, nil)
	c.do("PATCH", "/api/voice/terms/"+term.ID, map[string]any{"heard": []string{}}, 200, &term)
	if term.Say != "Win" || len(term.Heard) != 0 {
		t.Fatalf("%+v", term)
	}

	c.do("PATCH", "/api/bots/"+c.bot.ID, map[string]any{"voice": map[string]any{"id": "bad/id"}}, 400, nil)
	c.do("PATCH", "/api/bots/"+c.bot.ID, map[string]any{"voice": map[string]any{"id": "v123", "name": "Lily", "system": "com.apple.voice.compact.en-GB.Daniel"}}, 200, &got)
	c.do("PATCH", "/api/bots/"+c.bot.ID, map[string]any{"role": "Helper"}, 200, nil)
	var bot, dup domain.Bot
	c.do("GET", "/api/bots/"+c.bot.ID, nil, 200, &bot)
	c.do("POST", "/api/bots/"+c.bot.ID+"/duplicate", map[string]any{}, 201, &dup)
	if bot.Voice == nil || bot.Voice.Name != "Lily" || dup.Voice == nil || *dup.Voice != *bot.Voice {
		t.Fatalf("bot %+v, copy %+v", bot.Voice, dup.Voice)
	}

	c.do("POST", "/api/voice/speech", map[string]any{"text": "Ask Nguyen.", "botId": c.bot.ID}, 200, nil)
	if spoken["path"] != "/v1/text-to-speech/v123" || spoken["text"] != "Ask Win." {
		t.Fatalf("spoken %v", spoken)
	}
	raw := c.do("POST", "/api/voice/speech", map[string]any{"text": "broke"}, 502, nil)
	if !strings.Contains(string(raw), "elevenlabs_quota") {
		t.Fatalf("%s", raw)
	}
	cfg := c.config()
	if cfg.Settings.VoiceID != "v123" || len(cfg.Terms) != 1 || !strings.Contains(strings.Join(cfg.Keyterms, ","), "Acorn,Ada,Nguyen") {
		t.Fatalf("config %+v", cfg)
	}
	c.do("PATCH", "/api/bots/"+c.bot.ID, map[string]any{"voice": nil}, 200, &bot)
	got = nil
	c.do("GET", "/api/bots/"+c.bot.ID, nil, 200, &got)
	if _, ok := got["voice"]; ok {
		t.Fatalf("voice stays: %v", got["voice"])
	}
	c.do("DELETE", "/api/voice/terms/"+term.ID, nil, 204, nil)
}

func TestVoiceAnswersByName(t *testing.T) {
	t.Parallel()
	c := newCall(t, nil)
	var info struct{ Settings voice.Settings }
	c.do("GET", "/api/voice", nil, 200, &info)
	if s := info.Settings; s.Answer != voice.AnswerAll || strings.Join(s.CallWords, ",") != "Acorn" {
		t.Fatalf("at the start: %+v", s)
	}
	var s voice.Settings
	c.do("PATCH", "/api/voice/settings", map[string]any{"answer": "name", "callWords": []string{" Computer ", "computer", "", "Hey  Du"}}, 200, &s)
	if s.Answer != voice.AnswerName || strings.Join(s.CallWords, ",") != "Computer,Hey Du" {
		t.Fatalf("saved %+v", s)
	}
	cfg := c.config()
	if cfg.Settings.Answer != voice.AnswerName || !strings.HasPrefix(strings.Join(cfg.Keyterms, ","), "Acorn,Ada,Computer,Hey Du") {
		t.Fatalf("the worker gets %+v, %v", cfg.Settings, cfg.Keyterms)
	}

	for _, bad := range []map[string]any{
		{"answer": "never"},
		{"callWords": []string{"Al"}},
		{"callWords": []string{strings.Repeat("a", 21)}},
		{"callWords": []string{"one", "two", "three", "four", "five", "six"}},
		{"answer": "all", "callWords": []string{"x"}},
	} {
		c.do("PATCH", "/api/voice/settings", bad, 400, nil)
	}
	c.do("PATCH", "/api/voice/settings", map[string]any{"callWords": []string{}}, 200, nil)
	raw := c.do("PATCH", "/api/voice/settings", map[string]any{"speed": 1.1}, 200, nil)
	if !strings.Contains(string(raw), `"callWords":[]`) || !strings.Contains(string(raw), `"answer":"name"`) {
		t.Fatalf("%s", raw)
	}

	if cfg.Decider != nil {
		t.Fatalf("a decider without a key: %+v", cfg.Decider)
	}
	c.do("PUT", "/api/providers/openrouter", map[string]any{"apiKey": "made-up-router-key"}, 200, nil)
	if d := c.config().Decider; d == nil || d.APIKey != "made-up-router-key" || d.URL != "https://openrouter.ai/api/alpha/decisions" || d.Model == "" {
		t.Fatalf("decider %+v", d)
	}
}

func TestVoiceTermsWithoutCalls(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.app.API.Voice = nil
	var list []voice.Term
	h.do("GET", "/api/voice/terms", nil, 200, &list)
	if list == nil || len(list) != 0 {
		t.Fatalf("%+v", list)
	}
	var term voice.Term
	h.do("POST", "/api/voice/terms", map[string]any{"term": "Nguyen"}, 200, &term)
	h.do("GET", "/api/voice/terms", nil, 200, &list)
	if len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	h.do("DELETE", "/api/voice/terms/"+term.ID, nil, 204, nil)
}
