package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/api"
	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/usertz"
)

type harness struct {
	t     *testing.T
	app   *app.App
	srv   *httptest.Server
	token string
	fake  *fakeruntime.Factory
}

func newHarness(t *testing.T, script fakeruntime.Script) *harness {
	t.Helper()
	return newHarnessWith(t, script, app.Options{})
}

func newHarnessWith(t *testing.T, script fakeruntime.Script, o app.Options) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script}
	o.DataDir, o.Sealer, o.Factories = storetest.Dir(t), store.NewDevSealer(), []runtime.Factory{fake}
	a, err := app.New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	a.API.Agents, a.API.Connections, a.API.Providers = &fakeAgents{}, &fakeConnections{}, storeProviders{st: a.Store}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.API.Handler())
	t.Cleanup(func() {
		srv.Close()
		cancel()
		a.Engine.Stop()
		a.Close()
	})
	h := &harness{t: t, app: a, srv: srv, fake: fake}
	code, _, err := api.NewPairingCode(ctx, a.Store, domain.RightsAll)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Token  string            `json:"token"`
		Device domain.Device     `json:"device"`
		Server domain.ServerInfo `json:"server"`
	}
	h.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "Test Mac", "platform": "macos"}, 200, &res)
	if !strings.HasPrefix(res.Token, "acd_") || res.Device.ID == "" || !res.Server.SetupComplete {
		t.Fatalf("pair %+v", res)
	}
	h.token = res.Token
	return h
}

// do sends a JSON request and decodes the answer; it fails on another status.
func (h *harness) do(method, path string, body any, want int, out any) []byte {
	h.t.Helper()
	return h.send(h.request(h.token, method, path, body), want, out)
}

// request makes a JSON request signed in with token ("" = not signed in).
func (h *harness) request(token, method, path string, body any) *http.Request {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func (h *harness) send(req *http.Request, want int, out any) []byte {
	h.t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		h.t.Fatalf("%s %s: status %d want %d: %s", req.Method, req.URL.Path, resp.StatusCode, want, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			h.t.Fatalf("decode %s: %v", b, err)
		}
	}
	return b
}

func (h *harness) createBot(name string, extra map[string]any) domain.Bot {
	body := map[string]any{"name": name, "brain": map[string]any{"kind": "acp", "agentId": "fake"}}
	for k, v := range extra {
		body[k] = v
	}
	var b domain.Bot
	h.do("POST", "/api/bots", body, 201, &b)
	return b
}

// until asks again until ok answers true.
func (h *harness) until(what string, ok func() bool) {
	h.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	h.t.Fatalf("waited too long for %s", what)
}

func (h *harness) waitItems(threadID string, cond func([]domain.Item) bool) []domain.Item {
	h.t.Helper()
	var res struct {
		Items []domain.Item `json:"items"`
	}
	h.until("the items of a thread", func() bool {
		res.Items = nil // else a field that went away stays from the last answer
		h.do("GET", "/api/threads/"+threadID+"/items?limit=200", nil, 200, &res)
		return cond(res.Items)
	})
	return res.Items
}

func hasKind(kind domain.ItemKind, n int) func([]domain.Item) bool {
	return func(items []domain.Item) bool {
		c := 0
		for _, it := range items {
			if it.Kind == kind {
				c++
			}
		}
		return c >= n
	}
}

func TestStrangerSeesOnlyInfoAndPairing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.token = ""
	var info domain.ServerInfo
	h.do("GET", "/api/info", nil, 200, &info)
	if info.Version == "" {
		t.Fatal("no version")
	}
	var e apiErr
	h.do("GET", "/api/bots", nil, 401, &e)
	if e.Error.Code != "unauthorized" || e.Error.Message == "" || e.Error.Hint == "" {
		t.Fatalf("error body %+v", e)
	}
	h.do("POST", "/api/pair", map[string]any{"code": "000000", "deviceName": "x", "platform": "macos"}, 400, &e)
	if e.Error.Code != "invalid_code" {
		t.Fatalf("%+v", e)
	}
}

func TestErrorsNameTheFault(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	for _, c := range []struct {
		method, path string
		body         any
		status       int
		code         string
	}{
		{"GET", "/api/bots/nope", nil, 404, "not_found"},
		{"GET", "/api/nothing-here", nil, 404, "not_found"},
		{"POST", "/api/bots", map[string]any{"name": ""}, 400, "invalid_input"},
		{"POST", "/api/bots", map[string]any{"name": 3}, 400, "bad_request"},
		// The features with routes of their own answer the same way.
		{"PATCH", "/api/mail/settings", map[string]any{"keepDays": 31}, 400, "invalid_input"},
		{"PATCH", "/api/mail/accounts/nope", map[string]any{"name": "x"}, 404, "not_found"},
		{"POST", "/api/meetings/recordings", map[string]any{"source": "tv"}, 400, "invalid_input"},
		{"GET", "/api/meetings/nope", nil, 404, "not_found"},
		{"POST", "/api/channels", map[string]any{"kind": "fax"}, 400, "invalid_input"},
		{"GET", "/api/channels/nope", nil, 404, "not_found"},
		{"PUT", "/api/apple/bots/nope", map[string]any{"kinds": []string{"dreams"}}, 400, "invalid_input"},
		{"GET", "/api/chief/nope", nil, 404, "not_found"},
		{"POST", "/api/voice/terms", map[string]any{"term": ""}, 400, "invalid_input"},
	} {
		var e apiErr
		if h.do(c.method, c.path, c.body, c.status, &e); e.Error.Code != c.code {
			t.Errorf("%s %s: %+v", c.method, c.path, e)
		}
	}
}

func TestBrainsAreArrays(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var brains domain.BrainsResponse
	h.do("GET", "/api/brains", nil, 200, &brains)
	if brains.Agents == nil || brains.Providers == nil {
		t.Fatal("brains must be arrays")
	}
}

func TestRemovedDeviceIsLockedOut(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var devs []domain.Device
	h.do("GET", "/api/devices", nil, 200, &devs)
	if len(devs) != 1 {
		t.Fatalf("devices %d", len(devs))
	}
	h.do("DELETE", "/api/devices/"+devs[0].ID, nil, 204, nil)
	h.do("GET", "/api/bots", nil, 401, nil)
}

func TestBotsThreadAndWebSocket(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	wsURL := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/api/ws?token=" + h.token
	c, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	read := func() map[string]any {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, b, err := c.Read(rctx)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.Unmarshal(b, &m)
		return m
	}
	hello := read()
	if hello["type"] != "hello" {
		t.Fatalf("first message %v", hello)
	}

	b := h.createBot("Ada Lovelace", nil)
	if b.Handle != "ada-lovelace" || b.Status.State != domain.StateIdle || b.ConnectionIDs == nil {
		t.Fatalf("bot %+v", b)
	}
	var got domain.Bot
	h.do("GET", "/api/bots/ada-lovelace", nil, 200, &got)
	h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"role": "Mathematician", "secretIds": []string{}}, 200, &got)
	if got.Role != "Mathematician" || got.SecretIDs == nil || len(got.SecretIDs) != 0 {
		t.Fatalf("patch %+v", got)
	}
	h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"secretIds": nil}, 200, &got)
	if got.SecretIDs != nil {
		t.Fatal("secretIds null not applied")
	}

	var msg domain.Item
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "hi", "clientId": "c1"}, 201, &msg)
	if msg.Kind != domain.KindUserMessage || msg.Seq != 1 {
		t.Fatalf("message %+v", msg)
	}
	items := h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))
	if got := domain.Deref(items[1].Text); !strings.HasPrefix(got, "echo: [") || !strings.HasSuffix(got, "]\n\nhi") {
		t.Fatalf("answer %q", domain.Deref(items[1].Text))
	}

	// The socket saw the turn.
	seen := map[string]bool{}
	var lastSeq float64
	for !seen["turn.completed"] {
		m := read()
		seen[m["type"].(string)] = true
		if s, ok := m["seq"].(float64); ok {
			lastSeq = s
		}
	}
	for _, typ := range []string{"bot.updated", "item.created", "item.updated", "turn.started", "bot.status"} {
		if !seen[typ] {
			t.Errorf("no %s event", typ)
		}
	}
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`))
	for read()["type"] != "pong" {
	}
	c.Close(websocket.StatusNormalClosure, "")

	// Resume: events after a seq are replayed; an unknown seq asks for resync.
	h.do("POST", "/api/threads/"+b.ThreadID+"/read", map[string]any{"seq": 3}, 204, nil)
	c2, _, err := websocket.Dial(ctx, wsURL+"&since="+jsonNum(lastSeq), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.CloseNow()
	c = c2
	if read()["type"] != "hello" {
		t.Fatal("no hello on resume")
	}
	// The server also sends events of its own accord, so others can be between,
	// but none is left out.
	for replayed := ""; replayed != "bot.updated"; {
		m := read()
		seq, _ := m["seq"].(float64)
		if seq != lastSeq+1 {
			t.Fatalf("after event %v came %v", lastSeq, m)
		}
		replayed, lastSeq = m["type"].(string), seq
	}
	c3, _, err := websocket.Dial(ctx, wsURL+"&since=999999999", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c3.CloseNow()
	c = c3
	read()
	if m := read(); m["type"] != "resync" {
		t.Fatalf("want resync, got %v", m)
	}

	// Paging.
	var page struct {
		Items   []domain.Item `json:"items"`
		HasMore bool          `json:"hasMore"`
	}
	h.do("GET", "/api/threads/"+b.ThreadID+"/items?limit=1", nil, 200, &page)
	if len(page.Items) != 1 || !page.HasMore {
		t.Fatalf("page %+v", page)
	}
	h.do("DELETE", "/api/bots/"+b.ID, nil, 204, nil)
	h.do("GET", "/api/bots/"+b.ID, nil, 404, nil)
}

func jsonNum(f float64) string { b, _ := json.Marshal(int64(f)); return string(b) }

func TestApprovalOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.ToolWithPermission(runtime.ToolCall{ID: "t1", Title: "Delete notes", Kind: "delete"}))
	b := h.createBot("Del", nil)
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "go"}, 201, nil)
	card := h.pendingApproval()
	var e struct {
		Error struct{ Code string } `json:"error"`
	}
	h.do("POST", "/api/approvals/"+card.ID, map[string]any{"decision": "maybe"}, 400, &e)
	var ar domain.ApprovalRequest
	h.do("POST", "/api/approvals/"+card.ID, map[string]any{"decision": "deny_always"}, 200, &ar)
	if ar.State != domain.ApprovalDenied || ar.DecidedBy == nil || *ar.DecidedBy != "Test Mac" {
		t.Fatalf("decided %+v", ar)
	}
	h.do("POST", "/api/approvals/"+card.ID, map[string]any{"decision": "allow_once"}, 409, &e)
	if e.Error.Code != "already_decided" {
		t.Fatalf("%+v", e)
	}
	var rules []domain.ApprovalRule
	h.do("GET", "/api/approval-rules", nil, 200, &rules)
	if len(rules) != 1 || rules[0].Action != "deny" {
		t.Fatalf("rules %+v", rules)
	}
	var rule domain.ApprovalRule
	h.do("PATCH", "/api/approval-rules/"+rules[0].ID, map[string]any{"action": "allow", "botId": nil}, 200, &rule)
	if rule.Action != "allow" || rule.BotID != nil {
		t.Fatalf("patched %+v", rule)
	}
	h.do("POST", "/api/approval-rules", map[string]any{"match": map[string]string{"kind": "execute"}, "action": "never"}, 400, nil)
	h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))
}

func TestSecretsAndInternalResolve(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Sec", nil)
	var x domain.Secret
	h.do("POST", "/api/secrets", map[string]any{"name": "bad name", "value": "v"}, 400, nil)
	h.do("POST", "/api/secrets", map[string]any{"name": "API_TOKEN", "label": "API", "value": "tok-123456"}, 201, &x)
	raw := h.do("GET", "/api/secrets", nil, 200, nil)
	if strings.Contains(string(raw), "tok-123456") {
		t.Fatal("secret value leaked in list")
	}
	h.do("POST", "/api/secrets", map[string]any{"name": "API_TOKEN", "value": "x"}, 409, nil)
	h.do("POST", "/api/secrets", map[string]any{"name": "OTHER", "value": "zzzz9999", "botIds": []string{}}, 201, nil)

	botTok, err := h.app.Tokens.Token(context.Background(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	devTok := h.token
	h.token = botTok
	var names []map[string]string
	h.do("GET", "/api/internal/secrets", nil, 200, &names)
	if len(names) != 1 || names[0]["name"] != "API_TOKEN" {
		t.Fatalf("names %v", names)
	}
	var res struct {
		Values map[string]string `json:"values"`
	}
	// balanced asks before a secret leaves the vault (no plaintext without
	// a card or a rule).
	type resp struct {
		status int
		body   []byte
	}
	got := make(chan resp, 1)
	go func() {
		b, _ := json.Marshal(map[string]any{"names": []string{"API_TOKEN"}, "command": "curl"})
		req, _ := http.NewRequest("POST", h.srv.URL+"/api/internal/secrets/resolve", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+botTok)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			got <- resp{}
			return
		}
		defer r.Body.Close()
		body, _ := io.ReadAll(r.Body)
		got <- resp{r.StatusCode, body}
	}()
	h.token = devTok
	card := h.pendingApproval()
	if card.Kind != "secret" {
		t.Fatalf("no secret card: %+v", card)
	}
	h.do("POST", "/api/approvals/"+card.ID, map[string]any{"decision": "allow_always"}, 200, nil)
	h.token = botTok
	r := <-got
	if r.status != 200 || json.Unmarshal(r.body, &res) != nil || res.Values["API_TOKEN"] != "tok-123456" {
		t.Fatalf("resolve after allow: %d %s", r.status, r.body)
	}
	// The rule covers the same secret and command, without a card.
	res.Values = nil
	h.do("POST", "/api/internal/secrets/resolve", map[string]any{"names": []string{"API_TOKEN"}, "command": "curl"}, 200, &res)
	if res.Values["API_TOKEN"] != "tok-123456" {
		t.Fatalf("values %v", res.Values)
	}
	h.do("POST", "/api/internal/secrets/resolve", map[string]any{"names": []string{"OTHER"}}, 403, nil)
	h.do("POST", "/api/internal/secrets/resolve", map[string]any{"names": []string{"NOPE"}}, 404, nil)
	// Device tokens do not work on internal endpoints, and bot tokens not on device endpoints.
	h.token = devTok
	h.do("GET", "/api/internal/secrets", nil, 401, nil)
	h.token = botTok
	h.do("GET", "/api/bots", nil, 401, nil)
	h.token = devTok
	h.do("PATCH", "/api/secrets/"+x.ID, map[string]any{"value": "tok-new-value"}, 200, &x)
	if x.ValueHint != "••••" {
		t.Fatalf("hint %q", x.ValueHint)
	}
}

func TestComputerOverWebSocket(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(h.srv.URL, "http")+"/api/ws?token="+h.token, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"computer.status","data":{"enabled":true,"screen":true,"accessibility":true,"shell":true,"appleScript":true,"displayName":"Test Mac"}}`))

	var dev domain.Device
	h.until("the computer of the device", func() bool {
		ds, _ := h.app.Computer.Devices(ctx)
		if len(ds) == 1 {
			dev = ds[0]
		}
		return len(ds) == 1
	})
	// Answer requests like the Mac app does.
	go func() {
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			json.Unmarshal(b, &m)
			if m.Type != "computer.request" {
				continue
			}
			var req struct {
				RequestID string         `json:"requestId"`
				ThreadID  string         `json:"threadId"`
				Params    map[string]any `json:"params"`
			}
			json.Unmarshal(m.Data, &req)
			resp, _ := json.Marshal(map[string]any{"type": "computer.response", "data": map[string]any{
				"requestId": req.RequestID, "ok": true, "result": map[string]any{"typed": req.Params["text"], "in": req.ThreadID}}})
			c.Write(ctx, websocket.MessageText, resp)
		}
	}()
	res, err := h.app.Computer.DoIn(ctx, "thread", dev.ID, "bot", "Bot", "type", map[string]any{"text": "hello"}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res), `"typed":"hello"`) || !strings.Contains(string(res), `"in":"thread"`) {
		t.Fatalf("result %s", res)
	}
}

// An app reports its time zone; bad names are refused and change nothing.
func TestDeviceReportsTimezone(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.do("PATCH", "/api/devices/me", map[string]any{"timezone": "Europe/Berlin"}, 200, nil)
	if got := usertz.Location(context.Background(), h.app.Store).String(); got != "Europe/Berlin" {
		t.Fatalf("zone %q", got)
	}
	h.do("PATCH", "/api/devices/me", map[string]any{"timezone": "Mars/Olympus"}, 400, nil)
	h.do("PATCH", "/api/devices/me", map[string]any{"name": "Phone"}, 200, nil)
	if got := usertz.Location(context.Background(), h.app.Store).String(); got != "Europe/Berlin" {
		t.Fatalf("zone after other patches %q", got)
	}
}
