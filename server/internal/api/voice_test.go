package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/voice"
)

func TestVoiceProviderIsNotABrain(t *testing.T) {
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
	// Without the voice service the endpoints say so.
	h.do("GET", "/api/voice", nil, 501, nil)
}

func TestVoiceSessionStreamsTheBotsReply(t *testing.T) {
	h := newHarness(t, nil)
	v := voice.New(voice.Deps{Store: h.app.Store, Engine: h.app.Engine, Bus: h.app.Bus}, voice.LiveKit{APIKey: "k", APISecret: "s"}, nil, "worker-secret")
	h.app.API.Voice = v
	b := h.createBot("Echo", nil)

	// No key yet: voice mode explains what is missing.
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
	// It goes with the first one, and never stands alone or twice.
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

	var join voice.Join
	h.do("POST", "/api/threads/"+b.ThreadID+"/voice", map[string]any{}, 200, &join)
	if join.Token == "" || !strings.HasPrefix(join.URL, "ws://127.0.0.1:7880") || join.SessionID == "" {
		t.Fatalf("join %+v", join)
	}

	// The worker: a wrong secret is refused; the right one gets its config.
	worker := func(method, path, secret string, body any) *http.Response {
		var rd *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, h.srv.URL+path, rd)
		req.Header.Set("Authorization", "Bearer "+secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	base := "/api/internal/voice/sessions/" + join.SessionID
	if res := worker("GET", base, h.token, nil); res.StatusCode != 401 {
		t.Fatalf("device token accepted by the worker endpoint: %d", res.StatusCode)
	}
	res := worker("GET", base, "worker-secret", nil)
	var cfg voice.WorkerConfig
	_ = json.NewDecoder(res.Body).Decode(&cfg)
	res.Body.Close()
	if cfg.ElevenLabs != "made-up-voice-key" || cfg.ThreadID != b.ThreadID || cfg.BotName != "Echo" || cfg.Settings.Speed != 1.1 {
		t.Fatalf("config %+v", cfg)
	}

	// A turn: the words go to the bot as a voice message; the reply streams back.
	res = worker("POST", base+"/turn", "worker-secret", map[string]string{"text": "hello there"})
	if res.StatusCode != 200 {
		t.Fatalf("turn %d", res.StatusCode)
	}
	var got strings.Builder
	var last string
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		var ev voice.TurnEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Type == "delta" {
			got.WriteString(ev.Text)
		}
		last = ev.Type
	}
	res.Body.Close()
	if last != "done" || !strings.Contains(got.String(), "hello there") {
		t.Fatalf("reply %q, last event %q", got.String(), last)
	}
	items := h.waitItems(b.ThreadID, func(its []domain.Item) bool { return len(its) >= 2 })
	var d domain.UserMessageData
	_ = json.Unmarshal(items[0].Data, &d)
	if items[0].Kind != domain.KindUserMessage || !d.Voice {
		t.Fatalf("first item %+v", items[0])
	}

	// Ending the session forgets it.
	worker("DELETE", base, "worker-secret", nil).Body.Close()
	if res := worker("GET", base, "worker-secret", nil); res.StatusCode != 404 {
		t.Fatalf("ended session still answers: %d", res.StatusCode)
	}
}

// A call with a talker: spoken lines are kept in the thread, work goes to
// the brain, and the brain knows what was said without it.
func TestVoiceTalkerCall(t *testing.T) {
	h := newHarness(t, nil)
	v := voice.New(voice.Deps{Store: h.app.Store, Engine: h.app.Engine, Bus: h.app.Bus}, voice.LiveKit{APIKey: "k", APISecret: "s"}, nil, "worker-secret")
	h.app.API.Voice = v
	b := h.createBot("Echo", nil)
	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, nil)

	call := func(base, method, path string, body any, want int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, h.srv.URL+base+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer worker-secret")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out bytes.Buffer
		_, _ = out.ReadFrom(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, out.String())
		}
		return out.Bytes()
	}
	config := func() (string, voice.WorkerConfig) {
		var join voice.Join
		h.do("POST", "/api/threads/"+b.ThreadID+"/voice", map[string]any{}, 200, &join)
		base := "/api/internal/voice/sessions/" + join.SessionID
		var cfg voice.WorkerConfig
		_ = json.Unmarshal(call(base, "GET", "", nil, 200), &cfg)
		return base, cfg
	}

	// Without a key for a fast model the brain talks itself.
	if _, cfg := config(); cfg.Talker != nil {
		t.Fatalf("talker without a key: %+v", cfg.Talker)
	}
	h.do("PUT", "/api/providers/openrouter", map[string]any{"apiKey": "made-up-router-key"}, 200, nil)
	base, cfg := config()
	if cfg.Talker == nil || cfg.Talker.ID != voice.Talkers[0].ID || cfg.Talker.APIKey != "made-up-router-key" || !strings.Contains(cfg.Prompt, "You are Echo") {
		t.Fatalf("talker %+v, prompt %q", cfg.Talker, cfg.Prompt)
	}

	call(base, "POST", "/log", voice.Line{Role: "user", Text: "My cat is called Biscuit."}, 204)
	call(base, "POST", "/log", voice.Line{Role: "assistant", Text: "Nice na", Interrupted: true}, 204)
	call(base, "POST", "/log", voice.Line{Role: "system", Text: "x"}, 400)
	items := h.waitItems(b.ThreadID, func(its []domain.Item) bool { return len(its) >= 2 })
	var line domain.CallLineData
	_ = json.Unmarshal(items[1].Data, &line)
	if len(items) != 2 || items[0].Kind != domain.KindUserMessage || items[1].Kind != domain.KindAssistantMessage || line.Call == "" || !line.Interrupted {
		t.Fatalf("items %+v", items)
	}

	// Work: the echo brain repeats its input, so the reply shows what it knew.
	events := func(raw []byte) (types []string, text string) {
		for _, l := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var ev voice.TurnEvent
			if err := json.Unmarshal(l, &ev); err != nil {
				t.Fatal(err)
			}
			types = append(types, ev.Type)
			if ev.Type == "delta" {
				text += ev.Text
			}
		}
		return types, text
	}
	types, text := events(call(base, "POST", "/tasks", map[string]string{"text": "Find a vet nearby."}, 200))
	if types[0] != "started" || types[len(types)-1] != "done" || !strings.Contains(text, "Find a vet nearby.") || !strings.Contains(text, "My cat is called Biscuit.") {
		t.Fatalf("events %v, text %q", types, text)
	}
	// The same lines are not told twice.
	if _, text := events(call(base, "POST", "/tasks", map[string]string{"text": "Now call them."}, 200)); strings.Contains(text, "Biscuit") {
		t.Fatalf("old lines again: %q", text)
	}
	if out := call(base, "DELETE", "/tasks/none", nil, 200); !strings.Contains(string(out), "false") {
		t.Fatalf("stopped a task that does not exist: %s", out)
	}

	call(base, "POST", "/remember", map[string]string{"text": "Sam is allergic to walnuts."}, 204)
	if out := call(base, "POST", "/recall", map[string]string{"text": "walnuts"}, 200); !strings.Contains(string(out), "allergic to walnuts") {
		t.Fatalf("recall %s", out)
	}
	if _, cfg := config(); !strings.Contains(cfg.Prompt, "allergic to walnuts") {
		t.Fatalf("the next call does not know the new fact: %q", cfg.Prompt)
	}

	h.do("PATCH", "/api/voice/settings", map[string]any{"talker": "nonsense"}, 400, nil)
	h.do("PATCH", "/api/voice/settings", map[string]any{"talker": voice.TalkerOff}, 200, nil)
	if _, cfg := config(); cfg.Talker != nil {
		t.Fatal("the talker is off but was sent")
	}
}

// A background task that ends during a call is told in the call.
func TestVoiceCallHearsBackgroundTasks(t *testing.T) {
	h := newHarness(t, taskScript)
	v := voice.New(voice.Deps{Store: h.app.Store, Engine: h.app.Engine, Bus: h.app.Bus}, voice.LiveKit{APIKey: "k", APISecret: "s"}, nil, "worker-secret")
	h.app.API.Voice = v
	b := h.createBot("Ada", nil)
	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, nil)
	var join voice.Join
	h.do("POST", "/api/threads/"+b.ThreadID+"/voice", map[string]any{}, 200, &join)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", h.srv.URL+"/api/internal/voice/sessions/"+join.SessionID+"/news", strings.NewReader(`{"text":""}`))
	req.Header.Set("Authorization", "Bearer worker-secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	next := func() (ev voice.TurnEvent) {
		if !lines.Scan() {
			t.Fatalf("the news ended: %v", lines.Err())
		}
		_ = json.Unmarshal(lines.Bytes(), &ev)
		return ev
	}
	if ev := next(); ev.Type != "started" {
		t.Fatalf("first %+v", ev)
	}
	if _, err := h.app.Engine.StartTasks(ctx, engine.TaskStart{OwnerID: b.ID, Specs: []domain.TaskSpec{{Prompt: "Compare train prices"}}}); err != nil {
		t.Fatal(err)
	}
	if ev := next(); ev.Type != "result" || ev.Text != "chat answer" {
		t.Fatalf("news %+v", ev)
	}
}
