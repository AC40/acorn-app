package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/voice"
)

// waitScript works on a message with WAIT until it is stopped.
func waitScript(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	if strings.Contains(fakeruntime.PromptText(req), "WAIT") {
		select {
		case <-r.CancelCh():
			return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
		case <-ctx.Done():
			return runtime.TurnResult{}, ctx.Err()
		}
	}
	r.Say("ok")
	return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "ok"}, nil
}

// An interruption in a call stops what the call asked for, and neither the
// answer to a voice memo nor the turn of another call with the same bot.
func TestVoiceCancelStopsOnlyTheTurnOfItsCall(t *testing.T) {
	t.Parallel()
	h := newHarness(t, waitScript)
	h.withVoice("")
	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, nil)
	b := h.createBot("Ada", nil)
	newCall := func() string {
		var join voice.Join
		h.do("POST", "/api/threads/"+b.ThreadID+"/voice", map[string]any{}, 200, &join)
		return "/api/internal/voice/sessions/" + join.SessionID
	}
	post := func(path, body string) (*http.Response, error) {
		req, _ := http.NewRequest("POST", h.srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer worker-secret")
		return http.DefaultClient.Do(req)
	}
	cancel := func(call string) bool {
		t.Helper()
		res, err := post(call+"/cancel", "")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct{ Cancelled bool }
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Cancelled
	}
	works := func(want bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); (h.app.Engine.CurrentTrigger(domain.ChatSession(b.ID)) != "") != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("the bot works: %v, want %v", !want, want)
			}
		}
	}
	one, two := newCall(), newCall()

	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "WAIT, says a memo", "voice": true}, 201, nil)
	works(true)
	if cancel(one) {
		t.Fatal("the call stopped the answer to a voice memo")
	}
	h.app.Engine.Cancel(context.Background(), b.ID)
	works(false)

	reply := make(chan string, 1)
	go func() {
		res, err := post(one+"/turn", `{"text":"WAIT, says the call"}`)
		if err != nil {
			reply <- err.Error()
			return
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		reply <- string(raw)
	}()
	works(true)
	if cancel(two) {
		t.Fatal("a call stopped the turn of another call")
	}
	if !cancel(one) {
		t.Fatal("the call did not stop its own turn")
	}
	if got := <-reply; !strings.Contains(got, `"cancelled"`) {
		t.Fatalf("reply %q", got)
	}
}

// Two devices change different settings at the same time.
func TestVoiceSettingsChangedAtTheSameTime(t *testing.T) {
	t.Parallel()
	c := newCall(t, nil)
	v := c.app.API.Voice
	ctx := context.Background()
	for i := range 30 {
		lang, speed := fmt.Sprintf("l%d", i), 0.8+float64(i)/100
		errs := make(chan error, 2)
		go func() { _, err := v.SaveSettings(ctx, voice.SettingsPatch{Language: &lang}); errs <- err }()
		go func() { _, err := v.SaveSettings(ctx, voice.SettingsPatch{Speed: &speed}); errs <- err }()
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		if got, err := v.Settings(ctx); err != nil || got.Language != lang || got.Speed != speed {
			t.Fatalf("one change is lost: %+v %v", got, err)
		}
	}
}

// Settings that cannot be read are reported, and the next change does not
// write the defaults over them.
func TestVoiceSettingsThatCannotBeRead(t *testing.T) {
	t.Parallel()
	c := newCall(t, nil)
	ctx := context.Background()
	for _, key := range []string{"voice_settings", "voice_terms"} {
		if err := c.app.Store.SetSetting(ctx, key, `{"broken`); err != nil {
			t.Fatal(err)
		}
	}
	c.do("PATCH", "/api/voice/settings", map[string]any{"speed": 1.1}, 500, nil)
	c.do("POST", "/api/voice/terms", map[string]any{"term": "Nguyen"}, 500, nil)
	for _, key := range []string{"voice_settings", "voice_terms"} {
		if got, err := c.app.Store.Setting(ctx, key); err != nil || got != `{"broken` {
			t.Fatalf("%s was written over: %q %v", key, got, err)
		}
	}
}

// A sound that breaks off is an error, not a shorter answer.
func TestVoiceSpeechThatBreaksOff(t *testing.T) {
	t.Parallel()
	eleven := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte("mp3"))
	}))
	defer eleven.Close()
	c := newCallWith(t, nil, eleven.URL)
	raw := c.do("POST", "/api/voice/speech", map[string]any{"text": "Hello."}, 502, nil)
	if !strings.Contains(string(raw), "elevenlabs_unreachable") {
		t.Fatalf("%s", raw)
	}
}

// A voice memo is written down by the model that knows the user's names.
func TestVoiceMemoKnowsTheNames(t *testing.T) {
	t.Parallel()
	type form struct{ model, language, terms, audio string }
	asked := make(chan form, 1)
	eleven := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		audio, _ := io.ReadAll(f)
		asked <- form{r.FormValue("model_id"), r.FormValue("language_code"), strings.Join(r.MultipartForm.Value["keyterms"], ","), string(audio)}
		_, _ = w.Write([]byte(`{"text":" Call when today. "}`))
	}))
	defer eleven.Close()
	c := newCallWith(t, nil, eleven.URL)
	c.do("POST", "/api/voice/terms", map[string]any{"term": "Nguyen", "heard": []string{"when"}}, 200, nil)
	c.do("PATCH", "/api/voice/settings", map[string]any{"language": "en"}, 200, nil)
	req, _ := http.NewRequest("POST", c.srv.URL+"/api/voice/transcribe?name=memo.m4a", strings.NewReader("sound"))
	req.Header.Set("Authorization", "Bearer "+c.token)
	var out struct{ Text string }
	c.send(req, 200, &out)
	if out.Text != "Call Nguyen today." {
		t.Fatalf("text %q", out.Text)
	}
	if got := <-asked; got != (form{voice.ScribeModel, "en", "Nguyen", "sound"}) {
		t.Fatalf("asked %+v", got)
	}
}
