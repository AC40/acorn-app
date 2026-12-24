package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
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
	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script}
	a, err := app.New(ctx, app.Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Factories: []runtime.Factory{fake}})
	if err != nil {
		t.Fatal(err)
	}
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
	code, _, err := api.NewPairingCode(ctx, a.Store)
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
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	return h.send(req, want, out)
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

func (h *harness) waitItems(threadID string, cond func([]domain.Item) bool) []domain.Item {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var res struct {
			Items   []domain.Item `json:"items"`
			HasMore bool          `json:"hasMore"`
		}
		h.do("GET", "/api/threads/"+threadID+"/items?limit=200", nil, 200, &res)
		if cond(res.Items) {
			return res.Items
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out; items: %d", len(res.Items))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func hasKind(kind string, n int) func([]domain.Item) bool {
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

func TestAuthAndErrors(t *testing.T) {
	h := newHarness(t, nil)
	var info domain.ServerInfo
	tok := h.token
	h.token = ""
	h.do("GET", "/api/info", nil, 200, &info)
	if info.Version == "" {
		t.Fatal("no version")
	}
	var e struct {
		Error struct{ Code, Message, Hint string } `json:"error"`
	}
	h.do("GET", "/api/bots", nil, 401, &e)
	if e.Error.Code != "unauthorized" || e.Error.Message == "" || e.Error.Hint == "" {
		t.Fatalf("error body %+v", e)
	}
	h.do("POST", "/api/pair", map[string]any{"code": "000000", "deviceName": "x", "platform": "macos"}, 400, &e)
	if e.Error.Code != "invalid_code" {
		t.Fatalf("%+v", e)
	}
	h.token = tok
	h.do("GET", "/api/bots/nope", nil, 404, &e)
	h.do("GET", "/api/nothing-here", nil, 404, &e)
	h.do("POST", "/api/bots", map[string]any{"name": ""}, 400, &e)
	if e.Error.Code != "invalid_input" {
		t.Fatalf("%+v", e)
	}
	// Default services answer clearly.
	h.do("POST", "/api/agents/x/install", nil, 501, &e)
	var agents []domain.AgentInfo
	h.do("GET", "/api/agents", nil, 200, &agents)
	var brains domain.BrainsResponse
	h.do("GET", "/api/brains", nil, 200, &brains)
	if brains.Agents == nil || brains.Providers == nil {
		t.Fatal("brains must be arrays")
	}
	var devs []domain.Device
	h.do("GET", "/api/devices", nil, 200, &devs)
	if len(devs) != 1 {
		t.Fatalf("devices %d", len(devs))
	}
	// Revoking the device locks it out.
	h.do("DELETE", "/api/devices/"+devs[0].ID, nil, 204, nil)
	h.do("GET", "/api/bots", nil, 401, nil)
}

func TestBotsThreadAndWebSocket(t *testing.T) {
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
	if m := read(); m["type"] != "bot.updated" || m["seq"].(float64) <= lastSeq {
		t.Fatalf("replay %v", m)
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
	h := newHarness(t, fakeruntime.ToolWithPermission(runtime.ToolCall{ID: "t1", Title: "Delete notes", Kind: "delete"}))
	b := h.createBot("Del", nil)
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "go"}, 201, nil)
	var pending []domain.ApprovalRequest
	deadline := time.Now().Add(5 * time.Second)
	for len(pending) == 0 && time.Now().Before(deadline) {
		h.do("GET", "/api/approvals?state=pending", nil, 200, &pending)
		time.Sleep(20 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatal("no pending approval")
	}
	var e struct {
		Error struct{ Code string } `json:"error"`
	}
	h.do("POST", "/api/approvals/"+pending[0].ID, map[string]any{"decision": "maybe"}, 400, &e)
	var ar domain.ApprovalRequest
	h.do("POST", "/api/approvals/"+pending[0].ID, map[string]any{"decision": "deny_always"}, 200, &ar)
	if ar.State != domain.ApprovalDenied || ar.DecidedBy == nil || *ar.DecidedBy != "Test Mac" {
		t.Fatalf("decided %+v", ar)
	}
	h.do("POST", "/api/approvals/"+pending[0].ID, map[string]any{"decision": "allow_once"}, 409, &e)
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
	var pending []domain.ApprovalRequest
	for range 400 {
		if pending, _ = h.app.Store.ApprovalRequests(context.Background(), domain.ApprovalPending, 10); len(pending) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(pending) != 1 || pending[0].Kind != "secret" {
		t.Fatalf("no secret card: %+v", pending)
	}
	h.token = devTok
	h.do("POST", "/api/approvals/"+pending[0].ID, map[string]any{"decision": "allow_always"}, 200, nil)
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

func TestFilesRoutinesMemoryUploads(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Fil", nil)
	root := "root=bot:" + b.ID
	req, _ := http.NewRequest("PUT", h.srv.URL+"/api/files/content?"+root+"&path=/notes/a.txt", strings.NewReader("hello file"))
	req.Header.Set("Authorization", "Bearer "+h.token)
	h.send(req, 200, nil)
	var entries []domain.FileEntry
	h.do("GET", "/api/files?"+root+"&path=/notes", nil, 200, &entries)
	if len(entries) != 1 || entries[0].Name != "a.txt" || entries[0].Size != 10 {
		t.Fatalf("entries %+v", entries)
	}
	body := h.do("GET", "/api/files/content?"+root+"&path=/notes/a.txt", nil, 200, nil)
	if string(body) != "hello file" {
		t.Fatalf("content %q", body)
	}
	h.do("GET", "/api/files?"+root+"&path=../../..", nil, 200, &entries) // clamped to the root
	h.do("GET", "/api/files?root=shared&path=/", nil, 200, &entries)
	h.do("DELETE", "/api/files?"+root+"&path=/", nil, 400, nil)
	h.do("DELETE", "/api/files?"+root+"&path=/notes", nil, 204, nil)
	h.do("GET", "/api/files?root=elsewhere", nil, 400, nil)

	var m domain.Memory
	h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": "Likes green tea", "kind": "core"}, 201, &m)
	var ms []domain.Memory
	h.do("GET", "/api/bots/"+b.ID+"/memories?q=tea", nil, 200, &ms)
	if len(ms) != 1 {
		t.Fatalf("memories %+v", ms)
	}
	h.do("PATCH", "/api/memories/"+m.ID, map[string]any{"pinned": true}, 200, &m)
	if !m.Pinned {
		t.Fatal("not pinned")
	}
	h.do("DELETE", "/api/memories/"+m.ID, nil, 204, nil)

	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": b.Handle, "name": "Daily", "prompt": "Say hi",
		"schedule": map[string]any{"type": "cron", "cron": "0 9 * * *", "timezone": "Europe/Berlin"}, "enabled": true}, 201, &r)
	if r.HumanSchedule != "Every day at 09:00 (Europe/Berlin)" || r.NextRunAt == nil || r.BotID != b.ID {
		t.Fatalf("routine %+v", r)
	}
	h.do("POST", "/api/routines/"+r.ID+"/run", nil, 202, nil)
	items := h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))
	if items[0].Kind != domain.KindRoutineRun || !strings.Contains(domain.Deref(items[1].Text), "routine \"Daily\"") {
		t.Fatalf("routine items %s / %q", items[0].Kind, domain.Deref(items[1].Text))
	}
	var runs []domain.RoutineRun
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.do("GET", "/api/routines/"+r.ID+"/runs", nil, 200, &runs)
		if len(runs) == 1 && runs[0].Status == domain.RunOK {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(runs) != 1 || runs[0].Status != domain.RunOK || runs[0].ItemID == nil {
		t.Fatalf("runs %+v", runs)
	}
	h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Bad", "prompt": "x",
		"schedule": map[string]any{"type": "cron", "cron": "nope"}}, 400, nil)

	// Upload an image and send it.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "dot.png")
	fw.Write([]byte("\x89PNG\r\n\x1a\nfake"))
	mw.Close()
	req, _ = http.NewRequest("POST", h.srv.URL+"/api/uploads", &buf)
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var att domain.AttachmentRef
	h.send(req, 201, &att)
	if att.MimeType != "image/png" || att.URL != "/api/uploads/"+att.ID {
		t.Fatalf("attachment %+v", att)
	}
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "look", "attachments": []map[string]string{{"id": att.ID}}}, 201, nil)
	h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 2))
	last := h.fake.Last().Prompts()
	p := last[len(last)-1]
	if len(p.Content) != 2 || p.Content[1].Type != "image" || p.Content[1].MimeType != "image/png" {
		t.Fatalf("prompt content %+v", p.Content)
	}
	got := h.do("GET", att.URL, nil, 200, nil)
	if !bytes.HasPrefix(got, []byte("\x89PNG")) {
		t.Fatal("upload download")
	}
}

func TestComputerOverWebSocket(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(h.srv.URL, "http")+"/api/ws?token="+h.token, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"computer.status","data":{"enabled":true,"screen":true,"accessibility":true,"shell":true,"appleScript":true,"displayName":"Test Mac"}}`))

	var dev domain.Device
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ds, _ := h.app.Computer.Devices(ctx)
		if len(ds) == 1 {
			dev = ds[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if dev.ID == "" {
		t.Fatal("device not available")
	}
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
				Action    string         `json:"action"`
				Params    map[string]any `json:"params"`
			}
			json.Unmarshal(m.Data, &req)
			resp, _ := json.Marshal(map[string]any{"type": "computer.response", "data": map[string]any{
				"requestId": req.RequestID, "ok": true, "result": map[string]any{"typed": req.Params["text"]}}})
			c.Write(ctx, websocket.MessageText, resp)
		}
	}()
	res, err := h.app.Computer.Do(ctx, dev.ID, "bot", "Bot", "type", map[string]any{"text": "hello"}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res), `"typed":"hello"`) {
		t.Fatalf("result %s", res)
	}
}

// An app reports its time zone; bad names are refused and change nothing.
func TestDeviceReportsTimezone(t *testing.T) {
	h := newHarness(t, nil)
	h.do("PATCH", "/api/devices/me", map[string]any{"timezone": "Europe/Berlin"}, 200, nil)
	if got := usertz.Name(context.Background(), h.app.Store); got != "Europe/Berlin" {
		t.Fatalf("zone %q", got)
	}
	h.do("PATCH", "/api/devices/me", map[string]any{"timezone": "Mars/Olympus"}, 400, nil)
	h.do("PATCH", "/api/devices/me", map[string]any{"name": "Phone"}, 200, nil)
	if got := usertz.Name(context.Background(), h.app.Store); got != "Europe/Berlin" {
		t.Fatalf("zone after other patches %q", got)
	}
}
