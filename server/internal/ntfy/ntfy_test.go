package ntfy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/api"
	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/ntfy"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

// fakeNtfy is an ntfy server that keeps what is published.
type fakeNtfy struct {
	*httptest.Server
	mu     sync.Mutex
	sent   []map[string]any
	auth   []string
	status int
}

func newFakeNtfy(t *testing.T) *fakeNtfy {
	f := &fakeNtfy{status: 200}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		if f.status != 200 {
			w.WriteHeader(f.status)
			return
		}
		f.sent = append(f.sent, m)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "x1", "event": "message", "topic": m["topic"]})
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeNtfy) all() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.sent...)
}

func (f *fakeNtfy) answer(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

type harness struct {
	t     *testing.T
	app   *app.App
	srv   *httptest.Server
	token string
	ntfy  *fakeNtfy
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	script := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "BREAK") {
			return runtime.TurnResult{}, io.ErrUnexpectedEOF
		}
		return fakeruntime.Echo(ctx, r, req)
	}
	a, err := app.New(ctx, app.Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(),
		Factories: []runtime.Factory{&fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, app: a, srv: httptest.NewServer(a.API.Handler()), ntfy: newFakeNtfy(t)}
	t.Cleanup(func() {
		h.srv.Close()
		cancel()
		a.Engine.Stop()
		a.Close()
	})
	code, _, err := api.NewPairingCode(ctx, a.Store, domain.RightsAll)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Token string `json:"token"`
	}
	h.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "Mac", "platform": "macos"}, 200, &res)
	h.token = res.Token
	return h
}

func (h *harness) do(method, path string, body any, want int, out any) string {
	h.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, h.srv.URL+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		h.t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			h.t.Fatal(err)
		}
	}
	return string(raw)
}

func (h *harness) bot(name string) domain.Bot {
	var b domain.Bot
	h.do("POST", "/api/bots", map[string]any{"name": name, "brain": map[string]any{"kind": "acp", "agentId": "fake"}}, 201, &b)
	return b
}

func (h *harness) on(more map[string]any) ntfy.View {
	in := map[string]any{"enabled": true, "server": h.ntfy.URL}
	for k, v := range more {
		in[k] = v
	}
	var v ntfy.View
	h.do("PATCH", "/api/ntfy", in, 200, &v)
	return v
}

func (h *harness) wait(what string, n int) []map[string]any {
	h.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if s := h.ntfy.all(); len(s) >= n {
			return s
		}
	}
	h.t.Fatalf("%s: only %d messages: %v", what, len(h.ntfy.all()), h.ntfy.all())
	return nil
}

func (h *harness) ask(b domain.Bot) {
	go h.app.Approvals.Ask(context.Background(), approvals.Request{BotID: b.ID, Kind: "execute", Title: "Run rm -rf build", Preview: "rm -rf build",
		Input: json.RawMessage(`{"command":"rm -rf build"}`)})
}

func TestOffByDefault(t *testing.T) {
	h := newHarness(t)
	var v ntfy.View
	h.do("GET", "/api/ntfy", nil, 200, &v)
	if v.Enabled || v.FullText || v.Server != ntfy.DefaultServer || v.Topic != "" {
		t.Fatalf("%+v", v)
	}
	h.do("PATCH", "/api/ntfy", map[string]any{"server": h.ntfy.URL}, 200, &v)
	if v.Enabled || len(v.Topic) < 26 {
		t.Fatalf("%+v", v)
	}
}

func TestPrivateByDefault(t *testing.T) {
	h := newHarness(t)
	b := h.bot("Clover")
	v := h.on(nil)
	h.ask(b)
	m := h.wait("approval", 1)[0]
	if m["message"] != "Clover needs your approval" || m["title"] != "Acorn" || m["topic"] != v.Topic || !strings.HasPrefix(m["click"].(string), "acorn://approval/") {
		t.Fatalf("%v", m)
	}
	if _, err := h.app.Notify.Notify(context.Background(), b.ID, "Rent is due", "500 euros", nil); err != nil {
		t.Fatal(err)
	}
	if m = h.wait("note", 2)[1]; m["message"] != "Clover has news for you" || m["click"] != "acorn://bot/"+b.ID {
		t.Fatalf("%v", m)
	}
	for _, m := range h.ntfy.all() {
		if m["actions"] != nil {
			t.Fatalf("nothing is decided through ntfy: %v", m)
		}
		if s := string(domain.MustJSON(m)); strings.Contains(s, "rm -rf") || strings.Contains(s, "euros") || strings.Contains(s, "Rent") {
			t.Fatalf("content left Acorn: %s", s)
		}
	}
}

func TestFullTextWithoutSecrets(t *testing.T) {
	h := newHarness(t)
	b := h.bot("Clover")
	h.on(map[string]any{"fullText": true})
	now := domain.Now()
	if err := h.app.Store.CreateSecret(context.Background(), domain.Secret{ID: domain.NewID(), Name: "BANK", CreatedAt: now, UpdatedAt: now}, "hunter2-hunter2"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.Notify.Notify(context.Background(), b.ID, "Rent", "Pay with hunter2-hunter2", nil); err != nil {
		t.Fatal(err)
	}
	if m := h.wait("note", 1)[0]; m["title"] != "Rent · Clover" || m["message"] != "Pay with [secret:BANK]" {
		t.Fatalf("%v", m)
	}
}

func (h *harness) say(b domain.Bot, text string) {
	h.t.Helper()
	if _, err := h.app.Engine.SendUserMessage(context.Background(), b.ID, engine.MessageInput{Text: text}); err != nil {
		h.t.Fatal(err)
	}
}

func TestAnswersAndErrors(t *testing.T) {
	h := newHarness(t)
	b := h.bot("Clover")
	h.on(nil)
	h.say(b, "hello")
	if m := h.wait("answer", 1)[0]; m["message"] != "Clover answered" || !strings.HasPrefix(m["click"].(string), "acorn://bot/"+b.ID+"?item=") {
		t.Fatalf("%v", m)
	}
	h.say(b, "BREAK")
	if m := h.wait("error", 2)[1]; m["message"] != "Clover stopped with an error" {
		t.Fatalf("%v", m)
	}
}

func TestMutedChat(t *testing.T) {
	h := newHarness(t)
	quiet, loud := h.bot("Quiet"), h.bot("Loud")
	h.on(nil)
	h.do("PATCH", "/api/chat-list/chats/"+quiet.ID, map[string]any{"muted": true}, 200, nil)
	for _, b := range []domain.Bot{quiet, loud} {
		if _, err := h.app.Notify.Notify(context.Background(), b.ID, "News", "x", nil); err != nil {
			t.Fatal(err)
		}
	}
	// They go out one after the other, so the quiet one would be here first.
	if s := h.wait("note", 1); s[0]["message"] != "Loud has news for you" {
		t.Fatalf("%v", s)
	}
}

func TestTokenAndProblems(t *testing.T) {
	h := newHarness(t)
	v := h.on(map[string]any{"token": "tk_verysecret"})
	if !v.HasToken {
		t.Fatal("token not kept")
	}
	h.do("POST", "/api/ntfy/test", nil, 200, nil)
	if h.ntfy.auth[0] != "Bearer tk_verysecret" {
		t.Fatal(h.ntfy.auth)
	}
	if s := h.do("GET", "/api/ntfy", nil, 200, nil); strings.Contains(s, "verysecret") {
		t.Fatal("the token is shown")
	}
	if raw, _ := h.app.Store.Setting(context.Background(), "ntfy_token"); raw == "" || strings.Contains(raw, "verysecret") {
		t.Fatal("the token is not sealed")
	}
	h.ntfy.answer(403)
	if s := h.do("POST", "/api/ntfy/test", nil, 400, nil); !strings.Contains(s, "does not accept the token") {
		t.Fatal(s)
	}
	h.do("GET", "/api/ntfy", nil, 200, &v)
	if v.Problem == nil {
		t.Fatal("the problem is not shown")
	}
	// The token does not go to another server.
	other := newFakeNtfy(t)
	h.do("PATCH", "/api/ntfy", map[string]any{"server": other.URL}, 200, &v)
	h.do("POST", "/api/ntfy/test", nil, 200, nil)
	if v.HasToken || other.auth[0] != "" {
		t.Fatalf("the token went to another server: %v", other.auth)
	}
	h.do("PATCH", "/api/ntfy", map[string]any{"topic": "a b"}, 400, nil)
	h.do("PATCH", "/api/ntfy", map[string]any{"server": "http://169.254.169.254"}, 200, nil)
	h.do("POST", "/api/ntfy/test", nil, 400, nil)
}
