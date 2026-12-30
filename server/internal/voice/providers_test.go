package voice

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/native"
	"acorn/internal/store"
)

func ownServer(t *testing.T, s *Service, st *store.Store, base string) {
	t.Helper()
	if err := st.PutProvider(t.Context(), domain.Provider{ID: string(ByServer), Kind: domain.ProviderVoiceServer, Name: "Own server", BaseURL: base, Enabled: true}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSettings(t.Context(), SettingsPatch{ProviderPatch: ProviderPatch{ListenWith: new(ByServer), SpeakWith: new(ByServer)}}); err != nil {
		t.Fatal(err)
	}
}

func hint(err error) string {
	if e, ok := err.(*httpx.Error); ok {
		return e.Hint
	}
	return ""
}

func TestTheUsersServerSaysWhatIsWrong(t *testing.T) {
	answers := func(status int) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	off := httptest.NewServer(http.NotFoundHandler())
	off.Close()
	for what, c := range map[string]struct{ base, speaking, listening string }{
		"switched off":     {off.URL, "speech_unreachable", "speech_unreachable"},
		"refuses the key":  {answers(401), "speech_key", "speech_key"},
		"forbids the key":  {answers(403), "speech_key", "speech_key"},
		"broken":           {answers(500), "speech_error", "speech_error"},
		"moved":            {answers(301), "speech_error", "speech_error"},
		"has no lists":     {answers(404), "speech_voice", "speech_error"},
		"metadata address": {"http://[fd00:ec2::254]", "speech_unreachable", "speech_unreachable"},
	} {
		s, st := newVoice(t, LiveKit{})
		ownServer(t, s, st, c.base)
		_, err := s.Speak(t.Context(), "Hello.", nil, "", "")
		if code(err) != c.speaking {
			t.Errorf("%s: speaking says %s: %v", what, code(err), err)
		}
		if what == "moved" && !strings.Contains(err.Error(), "another address") {
			t.Errorf("%s: %v", what, err)
		}
		if what == "metadata address" && hint(err) != "Acorn does not open this address." {
			t.Errorf("%s: %q", what, hint(err))
		}
		voices := c.listening
		if what == "has no lists" {
			voices = "speech_no_voices"
		}
		if _, err := s.VoicesOf(t.Context(), string(ByServer)); code(err) != voices {
			t.Errorf("%s: the list of voices says %s: %v", what, code(err), err)
		}
		if _, err := s.Transcribe(t.Context(), "memo.m4a", strings.NewReader("sound")); code(err) != c.listening {
			t.Errorf("%s: listening says %s: %v", what, code(err), err)
		}
	}
}

func TestAListThatFailsStopsTheRequest(t *testing.T) {
	for _, broken := range []string{"/v1/models", "/v1/audio/voices"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == "POST":
				t.Errorf("%s fails, and it was asked to speak", broken)
			case r.URL.Path == broken:
				w.WriteHeader(500)
			default:
				_, _ = io.WriteString(w, `{"data":[{"id":"kokoro"}],"voices":["nova"]}`)
			}
		}))
		s, st := newVoice(t, LiveKit{})
		ownServer(t, s, st, srv.URL)
		if _, err := s.Speak(t.Context(), "Hello.", nil, "", ""); err == nil || err.Error() != "Your speech server answered 500." {
			t.Errorf("%s: %v", broken, err)
		}
		srv.Close()
	}
}

func TestAServerWithoutLists(t *testing.T) {
	model := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			http.NotFound(w, r)
			return
		}
		model = r.FormValue("model")
		_, _ = io.WriteString(w, `{"text":"Hello."}`)
	}))
	defer srv.Close()
	s, st := newVoice(t, LiveKit{})
	ownServer(t, s, st, srv.URL)
	if text, err := s.Transcribe(context.Background(), "memo.m4a", strings.NewReader("sound")); err != nil || text != "Hello." || model != "whisper-1" {
		t.Errorf("%q with %q: %v", text, model, err)
	}
	if _, err := s.ServerModels(context.Background()); code(err) != "speech_error" || hint(err) != "Type the name of the model." {
		t.Errorf("the list for the settings: %v", err)
	}
	if _, err := s.VoicesOf(context.Background(), string(ByServer)); code(err) != "speech_no_voices" || hint(err) != "Type the name of the voice." {
		t.Errorf("the voices for the settings: %v", err)
	}
}

func TestCheckKey(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path + " " + r.Header.Get("xi-api-key") + r.Header.Get("Authorization")
		if strings.HasSuffix(asked, "wrong") {
			w.WriteHeader(401)
		} else if r.URL.Path == "/v1/models" {
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	t.Setenv("ACORN_ELEVENLABS_URL", srv.URL+"/v1")
	for _, c := range []struct {
		rec         native.ProviderRecord
		asked, want string
	}{
		{native.ProviderRecord{ID: "elevenlabs", APIKey: "good"}, "/v2/voices good", ""},
		{native.ProviderRecord{ID: "elevenlabs", APIKey: "wrong"}, "/v2/voices wrong", "Check the ElevenLabs key"},
		{native.ProviderRecord{ID: "voice-server", BaseURL: srv.URL}, "/v1/models ", ""},
		{native.ProviderRecord{ID: "voice-server", BaseURL: srv.URL + "/v1/", APIKey: "wrong"}, "/v1/models Bearer wrong", "did not accept the key"},
		{native.ProviderRecord{ID: "voice-server", BaseURL: "http://169.254.169.254"}, "", "does not open this address"},
	} {
		asked = ""
		err := CheckKey(t.Context(), c.rec)
		if asked != c.asked || (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: asked %q, %v", c.rec, asked, err)
		}
	}
}

type slow time.Duration

func (d slow) RoundTrip(r *http.Request) (*http.Response, error) {
	_, _ = io.Copy(io.Discard, r.Body)
	select {
	case <-time.After(time.Duration(d)):
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"text":"Hello."}`)), Request: r}, nil
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
}

func TestALongRecordingHasTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := endpointOf(ByServer, "http://nas:8000", "")
		e.http = &http.Client{Transport: slow(20 * time.Minute)}
		if text, err := e.writeDown(t.Context(), DefaultSettings(), nil, "memo.m4a", strings.NewReader("sound")); err != nil || text != "Hello." {
			t.Errorf("a long memo: %q %v", text, err)
		}
		set := DefaultSettings()
		set.ServerVoice = "nova"
		if _, err := e.serverSpeaks(t.Context(), set, "Hello.", "mp3"); err == nil || err.Error() != "Your speech server did not answer in time." {
			t.Errorf("a sentence: %v", err)
		}
	})
}

func TestSpeechFollowsNoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("it went to another address") }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	e := endpointOf(ByOpenAI, srv.URL, "key")
	if _, err := e.dial(t.Context(), e.lineKey(DefaultSettings())); err == nil {
		t.Error("a redirect gave a connection")
	}
}

func TestAConnectionEndsWithItsCall(t *testing.T) {
	ended := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err == nil {
			for err == nil {
				_, _, err = ws.Read(r.Context())
			}
		}
		ended <- err
	}))
	defer srv.Close()
	e := endpointOf(ByOpenAI, srv.URL, "key")
	x, err := e.dial(t.Context(), e.lineKey(DefaultSettings()))
	if err != nil {
		t.Fatal(err)
	}
	var l lines
	l.close()
	l.keep(x)
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the connection is still open")
	}
	if l.take(x.who) != nil {
		t.Error("a call that is over has a connection")
	}
}

func TestTheEndWaitsForTheStepsBeside(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newVoice(t, LiveKit{})
		ctx, stop := context.WithCancel(t.Context())
		done, ran := false, make(chan struct{})
		go func() { s.Run(ctx); close(ran) }()
		s.beside("test", func(ctx context.Context) error {
			<-ctx.Done()
			time.Sleep(time.Second)
			done = true
			return nil
		})
		stop()
		<-ran
		if !done {
			t.Error("a step still runs")
		}
		s.beside("test", func(context.Context) error { t.Error("began after the end"); return nil })
		synctest.Wait()
	})
}
