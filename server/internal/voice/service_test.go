package voice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/httpx"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/usage"
)

func emptyStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func newVoice(t *testing.T, lk LiveKit) (*Service, *store.Store) {
	t.Helper()
	st := emptyStore(t)
	log := slog.New(slog.DiscardHandler)
	u := usage.New(usage.Deps{Store: st, Zone: func(context.Context) *time.Location { return time.UTC },
		Prices: usage.NewPrices(usage.PriceDeps{File: filepath.Join(t.TempDir(), "prices.json"), Client: http.DefaultClient, On: func(context.Context) bool { return false }}),
		Notify: func(context.Context, string, string, string) error { return nil }, Log: log})
	return New(Deps{Store: st, Engine: &engine.Engine{}, Bus: events.NewBus(16), Approvals: &approvals.Service{}, Usage: u, Log: log}, lk, nil, "secret"), st
}

func putKey(t *testing.T, st *store.Store, enabled bool) {
	t.Helper()
	key := "el-key"
	if err := st.PutProvider(context.Background(), domain.Provider{ID: domain.ProviderElevenLabs, Name: "ElevenLabs", Enabled: enabled}, &key); err != nil {
		t.Fatal(err)
	}
}

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestCallsNeedAKey(t *testing.T) {
	s, st := newVoice(t, LiveKit{APIKey: "k", APISecret: "s"})
	ctx := context.Background()
	bot := domain.Bot{ID: "ada", ThreadID: "thread"}
	if _, err := s.Start(ctx, bot, "mac", "box:7777"); code(err) != "voice_needs_key" || wanted(ctx, st) {
		t.Errorf("without a key: %v", err)
	}
	putKey(t, st, false)
	if _, err := s.Start(ctx, bot, "mac", "box:7777"); code(err) != "voice_needs_key" {
		t.Errorf("with a provider that is off: %v", err)
	}
	putKey(t, st, true)
	j, err := s.Start(ctx, bot, "mac", "box:7777")
	if err != nil || j.URL != "ws://box:7880" {
		t.Fatalf("join %+v %v", j, err)
	}
	if !wanted(ctx, st) {
		t.Error("nobody wants calls, with a key")
	}
	if err := st.SetSetting(ctx, "features_off", `["`+features.Voice+`"]`); err != nil {
		t.Fatal(err)
	}
	if wanted(ctx, st) {
		t.Error("the programs of voice run while it is off")
	}

	if x, err := s.session(j.SessionID); err != nil || x.BotID != "ada" || x.DeviceID != "mac" {
		t.Errorf("session %+v %v", x, err)
	}
	s.End(j.SessionID)
	if _, err := s.Config(ctx, j.SessionID); code(err) != "voice_session_not_found" {
		t.Errorf("after the end: %v", err)
	}
	if err := s.Turn(ctx, j.SessionID, "hello", nil); code(err) != "voice_session_not_found" {
		t.Errorf("speaking after the end: %v", err)
	}
	if s.Cancel(ctx, j.SessionID) {
		t.Error("stopped a turn of a call that ended")
	}
}

func TestACallWithoutAWorkerEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, st := newVoice(t, LiveKit{APIKey: "k", APISecret: "s"})
		putKey(t, st, true)
		bot := domain.Bot{ID: "ada", ThreadID: "thread"}
		j, err := s.Start(t.Context(), bot, "mac", "")
		if err != nil {
			t.Fatal(err)
		}
		sess, err := s.session(j.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		for range 60 * 30 {
			time.Sleep(time.Minute)
			if err := s.Used(t.Context(), j.SessionID, nil); err != nil {
				t.Fatalf("a call that goes on was forgotten: %v", err)
			}
		}
		if !s.InCall() {
			t.Error("a long call does not count as one")
		}
		time.Sleep(joinTime + time.Second)
		if s.InCall() {
			t.Error("a call without a worker still counts")
		}
		if !sess.lines.closed {
			t.Error("a connection of its voice can stay open")
		}
	})
}

func TestAFaultIsNoMissingKey(t *testing.T) {
	s, st := newVoice(t, LiveKit{APIKey: "k", APISecret: "s"})
	putKey(t, st, true)
	st.Close()
	if got := s.Status(t.Context()); got.State != "error" || got.Hint == nil {
		t.Errorf("status %+v", got)
	}
	if _, err := s.Start(t.Context(), domain.Bot{ID: "ada"}, "mac", ""); code(err) != "voice_error" {
		t.Errorf("a call: %v", err)
	}
}

func TestCallsAreWantedWithoutElevenLabs(t *testing.T) {
	s, st := newVoice(t, LiveKit{})
	ctx := context.Background()
	key := "sk-openai"
	if err := st.PutProvider(ctx, domain.Provider{ID: domain.ProviderOpenAI, Name: "OpenAI", Enabled: true}, &key); err != nil {
		t.Fatal(err)
	}
	if wanted(ctx, st) {
		t.Error("wanted, but ElevenLabs is chosen and has no key")
	}
	if _, err := s.SaveSettings(ctx, SettingsPatch{ProviderPatch: ProviderPatch{ListenWith: new(ByOpenAI), SpeakWith: new(ByOpenAI)}}); err != nil {
		t.Fatal(err)
	}
	if !wanted(ctx, st) {
		t.Error("nobody wants calls, with OpenAI chosen and its key there")
	}
}

func TestWhereAppsReachLiveKit(t *testing.T) {
	for host, want := range map[string]string{"box:7777": "ws://box:9100", "box": "ws://box:9100", "[fd7a::1]:7777": "ws://[fd7a::1]:9100", "": "ws://127.0.0.1:9100"} {
		if got := (&Service{lk: LiveKit{ClientPort: "9100"}}).clientURL(host); got != want {
			t.Errorf("%q: %s", host, got)
		}
	}
	if got := (&Service{lk: LiveKit{ClientURL: "wss://acorn.example.com"}}).clientURL("box"); got != "wss://acorn.example.com" {
		t.Errorf("with a domain: %s", got)
	}
}

func TestSettings(t *testing.T) {
	s, st := newVoice(t, LiveKit{})
	ctx := context.Background()
	if got, err := s.Settings(ctx); err != nil || got.VoiceID != defaultVoiceID || got.Speed != 1 || !got.Interruptions {
		t.Errorf("a new server: %+v %v", got, err)
	}
	for what, p := range map[string]SettingsPatch{
		"a voice":      {VoiceID: new("../models")},
		"no voice":     {VoiceID: new(" ")},
		"a model":      {Model: new("x")},
		"a language":   {Language: new("not a language")},
		"a speed":      {Speed: new(3.0)},
		"a talker":     {Talker: new("x")},
		"an answer":    {Answer: new("never")},
		"a short word": {CallWords: &[]string{"Al"}},
		"many words":   {CallWords: &[]string{"one", "two", "three", "four", "five", "six"}},
	} {
		p.VoiceName = new("changed")
		if _, err := s.SaveSettings(ctx, p); code(err) != "invalid_input" {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got, _ := s.Settings(ctx); got.VoiceName != defaultVoiceName {
		t.Errorf("half of a wrong change was saved: %+v", got)
	}
	got, err := s.SaveSettings(ctx, SettingsPatch{Language: new(" DE "), Second: new("en"), CallWords: &[]string{"Computer", " computer ", ""}, Interruptions: new(false)})
	if err != nil || got.Language != "de" || got.SecondLanguage != "en" || got.Interruptions || !slices.Equal(got.CallWords, []string{"Computer"}) {
		t.Errorf("saved %+v %v", got, err)
	}
	if got, _ := s.SaveSettings(ctx, SettingsPatch{Language: new("")}); got.SecondLanguage != "" {
		t.Errorf("saved %+v", got)
	}
	if err := st.SetSetting(ctx, settingsKey, `{"speed":`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Settings(ctx); err == nil {
		t.Error("settings that cannot be read count as read")
	}
}

func TestTheWorkerReportsFarMoreOftenThanACallIsForgotten(t *testing.T) {
	script, err := os.ReadFile("agent/used.py")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^EVERY = ([\d.]+)$`).FindSubmatch(script)
	if m == nil {
		t.Fatal("used.py has no EVERY")
	}
	every, err := time.ParseDuration(string(m[1]) + "s")
	if err != nil {
		t.Fatal(err)
	}
	if joinTime < 5*every {
		t.Errorf("a silent call is forgotten after %s, and its worker reports every %s", joinTime, every)
	}
}

func TestTheVoicePrintIsInNoLog(t *testing.T) {
	numbers := []float32{0.25, 0.5}
	for _, v := range []any{voicePrint{Print: numbers}, WorkerPrint{Print: numbers}, &WorkerPrint{Print: numbers}, Learned{Print: numbers}, WorkerPrint{Print: numbers}.Print} {
		var log bytes.Buffer
		slog.New(slog.NewTextHandler(&log, nil)).Info("x", "print", v)
		if out := log.String() + fmt.Sprintf("%v %+v %#v", v, v, v); strings.Contains(out, "0.25") {
			t.Errorf("%T: %s", v, out)
		}
	}
}
