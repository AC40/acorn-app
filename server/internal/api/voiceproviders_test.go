package api_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/voice"
)

// audioServer is a stand-in for OpenAI's audio API and for a speech server
// of the user: files over REST, speech over REST and over the realtime API.
type audioServer struct {
	*httptest.Server
	mu    sync.Mutex
	key   string // it wants this key
	seen  []map[string]any
	dials int
	quota bool
	drop  bool // close the next connection before it answers
}

func newAudioServer(t *testing.T, key string) *audioServer {
	a := &audioServer{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"Systran/faster-whisper-small","task":"automatic-speech-recognition"},{"id":"kokoro"},{"id":"mystery"},{"id":"vad","task":"voice-activity"}]}`)
	})
	mux.HandleFunc("GET /v1/audio/voices", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"voices":["af_heart",{"id":"bm_george","name":"George","language":"en-gb"},{"name":"bad/id"},{"name":"af_heart"}]}`)
	})
	mux.HandleFunc("POST /v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		a.saw(in)
		_, _ = io.WriteString(w, "mp3 of "+in["input"].(string))
	})
	mux.HandleFunc("POST /v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		in := map[string]any{}
		for k, v := range r.MultipartForm.Value {
			in[k] = strings.Join(v, "|")
		}
		in["file"] = r.MultipartForm.File["file"][0].Filename
		a.saw(in)
		_, _ = io.WriteString(w, `{"text":" Call Win. "}`)
	})
	mux.HandleFunc("GET /v1/realtime", a.realtime)
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.key != "" && r.Header.Get("Authorization") != "Bearer "+a.key {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":{"message":"Incorrect API key","code":"invalid_api_key"}}`)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(a.Close)
	return a
}

func (a *audioServer) saw(in map[string]any) {
	a.mu.Lock()
	a.seen = append(a.seen, in)
	a.mu.Unlock()
}

func (a *audioServer) last() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.seen) == 0 {
		return nil
	}
	return a.seen[len(a.seen)-1]
}

func (a *audioServer) realtime(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	a.mu.Lock()
	a.dials++
	a.mu.Unlock()
	ctx := r.Context()
	_ = wsjson.Write(ctx, ws, map[string]any{"type": "session.created"})
	var voice any
	for {
		var ev struct {
			Type     string
			Session  map[string]any
			Response struct {
				Conversation string
				Input        []struct{ Content []struct{ Text string } }
			}
		}
		if wsjson.Read(ctx, ws, &ev) != nil {
			return
		}
		switch ev.Type {
		case "session.update":
			voice = ev.Session["audio"].(map[string]any)["output"].(map[string]any)["voice"]
			_ = wsjson.Write(ctx, ws, map[string]any{"type": "session.updated"})
		case "response.create":
			a.mu.Lock()
			drop, quota := a.drop, a.quota
			a.drop = false
			a.mu.Unlock()
			if drop {
				return
			}
			text := ev.Response.Input[0].Content[0].Text
			a.saw(map[string]any{"input": text, "voice": voice, "conversation": ev.Response.Conversation, "model": r.URL.Query().Get("model")})
			if quota {
				_ = wsjson.Write(ctx, ws, map[string]any{"type": "response.done", "response": map[string]any{"status": "failed",
					"status_details": map[string]any{"error": map[string]any{"code": "insufficient_quota", "message": "You exceeded your current quota."}}}})
				continue
			}
			for range 2 {
				_ = wsjson.Write(ctx, ws, map[string]any{"type": "response.output_audio.delta", "delta": base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})})
			}
			_ = wsjson.Write(ctx, ws, map[string]any{"type": "response.done", "response": map[string]any{"status": "completed", "usage": map[string]any{"input_tokens": 70, "output_tokens": 30}}})
		}
	}
}

func TestVoiceWithTheUsersOwnServer(t *testing.T) {
	t.Parallel()
	a := newAudioServer(t, "")
	h := newHarness(t, nil)
	h.withVoice("")
	b := h.createBot("Ada", nil)

	var info struct {
		Status    voice.Status
		Settings  voice.Settings
		Providers []voice.Provider
	}
	h.do("GET", "/api/voice", nil, 200, &info)
	if info.Settings.ListenWith != "elevenlabs" || info.Settings.SpeakWith != "elevenlabs" || len(info.Providers) != 3 || info.Providers[2].Ready {
		t.Fatalf("at the start %+v", info)
	}
	h.do("PATCH", "/api/voice/settings", map[string]any{"listenWith": "someone"}, 400, nil)
	h.do("PATCH", "/api/voice/settings", map[string]any{"serverVoice": "a/b"}, 400, nil)
	h.do("PATCH", "/api/voice/settings", map[string]any{"listenWith": "voice-server", "speakWith": "voice-server"}, 200, nil)
	h.do("GET", "/api/voice", nil, 200, &info)
	if info.Status.State != "needs_key" || !strings.Contains(*info.Status.Message, "address of your speech server") {
		t.Fatalf("without an address: %+v", info.Status)
	}
	h.do("PUT", "/api/providers/voice-server", map[string]any{"baseUrl": a.URL}, 200, nil)
	h.do("GET", "/api/voice", nil, 200, &info)
	if info.Status.State != "ready" || !info.Providers[2].Ready || info.Providers[0].Ready {
		t.Fatalf("with an address, no ElevenLabs key: %+v", info)
	}

	var models voice.ServerModels
	h.do("GET", "/api/voice/server", nil, 200, &models)
	if strings.Join(models.Listening, ",") != "Systran/faster-whisper-small,mystery" || strings.Join(models.Speaking, ",") != "kokoro,mystery" {
		t.Fatalf("models %+v", models)
	}
	var voices []voice.Voice
	h.do("GET", "/api/voice/voices?provider=voice-server", nil, 200, &voices)
	if len(voices) != 2 || voices[0].ID != "af_heart" || voices[1].Name != "George" {
		t.Fatalf("voices %+v", voices)
	}

	// Nothing chosen: the first of each. A bot's voice counts only while its
	// provider speaks.
	h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"voice": map[string]any{"id": "v123", "name": "Lily"}}, 200, nil)
	c := &call{harness: h, bot: b}
	c.start()
	cfg := c.config()
	if cfg.Hear == nil || cfg.Hear.BaseURL != a.URL+"/v1" || cfg.Hear.Model != "Systran/faster-whisper-small" ||
		cfg.Speak == nil || cfg.Speak.Model != "kokoro" || cfg.Speak.Voice != "af_heart" || cfg.ElevenLabs != "" {
		t.Fatalf("config %+v %+v", cfg.Hear, cfg.Speak)
	}
	h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"voice": map[string]any{"id": "bm_george", "provider": "voice-server"}}, 200, nil)
	if cfg = c.config(); cfg.Speak.Voice != "bm_george" || cfg.Settings.VoiceID != info.Settings.VoiceID {
		t.Fatalf("the bot's own voice: %+v", cfg.Speak)
	}

	h.do("PATCH", "/api/voice/settings", map[string]any{"serverListenModel": "Systran/other", "language": "de"}, 200, nil)
	h.do("POST", "/api/voice/terms", map[string]any{"term": "Nguyen", "say": "Win", "heard": []string{"Win"}}, 200, nil)
	if raw := h.do("POST", "/api/voice/speech", map[string]any{"text": "Ask Nguyen.", "botId": b.ID}, 200, nil); string(raw) != "mp3 of Ask Win." {
		t.Fatalf("spoken %q", raw)
	}
	if in := a.last(); in["voice"] != "bm_george" || in["model"] != "kokoro" || in["response_format"] != "mp3" {
		t.Fatalf("asked for %v", in)
	}
	var memo struct{ Text string }
	h.do("POST", "/api/voice/transcribe?name=memo.m4a", map[string]any{}, 200, &memo)
	if in := a.last(); memo.Text != "Call Nguyen." || in["model"] != "Systran/other" || in["language"] != "de" || in["prompt"] != "Nguyen" || in["file"] != "memo.m4a" {
		t.Fatalf("%q from %v", memo.Text, in)
	}

	var trial voice.Trial
	h.do("POST", "/api/voice/test", map[string]any{}, 200, &trial)
	if !trial.Speaking.OK || !trial.Listening.OK || trial.Heard != "Call Win." || !strings.HasPrefix(string(trial.Audio), "mp3 of Hello") {
		t.Fatalf("%+v", trial)
	}

	// A request is read out by a voice that says it word for word.
	r, _ := c.ask(issue("Fix the roof"))
	if x := c.say(r.ID, "Yes."); !x.Commit {
		t.Fatalf("%+v", x)
	}

	// The server is away: a call says so before it starts, and the test, too.
	a.Close()
	if raw := h.do("POST", "/api/threads/"+b.ThreadID+"/voice", map[string]any{}, 409, nil); !strings.Contains(string(raw), "Your speech server could not be reached.") {
		t.Fatalf("%s", raw)
	}
	h.do("POST", "/api/voice/test", map[string]any{}, 200, &trial)
	if trial.Speaking.OK || trial.Listening.OK || !strings.Contains(trial.Speaking.Message, "could not be reached") {
		t.Fatalf("%+v", trial)
	}
}

func TestVoiceWithOpenAI(t *testing.T) {
	t.Parallel()
	a := newAudioServer(t, "made-up-openai-key")
	c := newCall(t, nil)
	c.do("PUT", "/api/providers/openai", map[string]any{"apiKey": "made-up-openai-key", "baseUrl": a.URL + "/v1"}, 200, nil)
	c.do("PATCH", "/api/voice/settings", map[string]any{"openaiVoice": "nobody"}, 400, nil)
	c.do("PATCH", "/api/voice/settings", map[string]any{"listenWith": "openai", "speakWith": "openai", "openaiVoice": "cedar", "language": "de", "secondLanguage": "en"}, 200, nil)
	c.do("POST", "/api/voice/terms", map[string]any{"term": "Nguyen", "heard": []string{"Win"}}, 200, nil)

	cfg := c.config()
	if cfg.Hear == nil || cfg.Hear.Model != "gpt-live-transcribe" || cfg.Hear.APIKey != "made-up-openai-key" ||
		cfg.Speak == nil || cfg.Speak.BaseURL != "" || cfg.Speak.APIKey != "" || cfg.Speak.Voice != "cedar" {
		t.Fatalf("config %+v %+v", cfg.Hear, cfg.Speak)
	}

	raw := c.do("POST", "/api/voice/speech", map[string]any{"text": "What time is it?"}, 200, nil)
	if string(raw[:4]) != "RIFF" || len(raw) != 44+8 || binary.LittleEndian.Uint32(raw[24:]) != 24000 || binary.LittleEndian.Uint32(raw[40:]) != 8 {
		t.Fatalf("no wav: %d bytes %q", len(raw), raw[:4])
	}
	if in := a.last(); in["input"] != "What time is it?" || in["voice"] != "cedar" || in["conversation"] != "none" || in["model"] != "gpt-realtime-2.1-mini" {
		t.Fatalf("asked for %v", in)
	}
	var memo struct{ Text string }
	c.do("POST", "/api/voice/transcribe", map[string]any{}, 200, &memo)
	if in := a.last(); memo.Text != "Call Nguyen." || in["model"] != "gpt-transcribe" || in["languages[]"] != "de|en" || in["keywords[]"] != "Nguyen" {
		t.Fatalf("%q from %v", memo.Text, in)
	}

	// For the worker the server speaks like OpenAI's own /audio/speech, over
	// one connection, and again when that one was closed meanwhile.
	speech := func(want int) string {
		t.Helper()
		return string(c.worker("POST", "/openai/audio/speech", map[string]any{"input": "Hello.", "stream_format": "sse"}, want, nil))
	}
	before := a.dials
	c.worker("GET", "/openai/", nil, 204, nil)
	for i, dials := range []int{1, 1, 2} {
		if i == 2 {
			a.mu.Lock()
			a.drop = true
			a.mu.Unlock()
		}
		out := speech(200)
		if strings.Count(out, `"speech.audio.delta"`) != 2 || !strings.Contains(out, `"input_tokens":70`) {
			t.Fatalf("%d: %s", i, out)
		}
		if a.dials-before != dials {
			t.Fatalf("%d: %d connections, not %d", i, a.dials-before, dials)
		}
	}
	a.mu.Lock()
	a.quota = true
	a.mu.Unlock()
	if out := speech(402); !strings.Contains(out, "no credit left") {
		t.Fatalf("%s", out)
	}

	// This voice may change words, so no spoken yes decides anything.
	r, done := c.ask(issue("Fix the roof"))
	var next struct{ Ask *voice.Ask }
	c.worker("GET", "/asks/next", nil, 200, &next)
	if next.Ask == nil || next.Ask.ByVoice || !strings.Contains(next.Ask.Text, "on your screen") {
		t.Fatalf("read out as %+v", next.Ask)
	}
	if x := c.say(r.ID, "Yes."); x.Commit || !strings.Contains(x.Say, "can't take that by voice") {
		t.Fatalf("%+v", x)
	}
	c.worker("POST", "/asks/"+r.ID+"/commit", nil, 409, nil)
	if c.state(r.ID).State != domain.ApprovalPending {
		t.Fatal("decided by voice")
	}
	c.do("POST", "/api/approvals/"+r.ID, map[string]any{"decision": "allow_once"}, 200, nil)
	select {
	case d := <-done:
		_ = approvals.Decision(d)
	case <-time.After(5 * time.Second):
		t.Fatal("the screen does not decide it")
	}

	// A wrong key is said in words.
	c.do("PUT", "/api/providers/openai", map[string]any{"apiKey": "another-made-up-key"}, 200, nil)
	if raw := c.do("POST", "/api/voice/speech", map[string]any{"text": "Hi"}, 502, nil); !strings.Contains(string(raw), "speech_key") {
		t.Fatalf("%s", raw)
	}
}
