package api_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/voice"
)

// A new route is not reachable for a limited device by accident, and nobody
// forgets to decide.
func TestEveryRouteHasRights(t *testing.T) {
	h := newHarness(t, nil)
	if miss := h.app.API.UnsortedRoutes(); len(miss) > 0 {
		t.Errorf("say in internal/api/rights.go who may use these routes:\n%s", strings.Join(miss, "\n"))
	}
	none := slices.DeleteFunc(h.app.API.RoutesNobodyHas(), func(p string) bool { return strings.Contains(p, "/api/chief/") }) // its own mux has them
	if len(none) > 0 {
		t.Errorf("rights.go names routes that do not exist:\n%s", strings.Join(none, "\n"))
	}
}

// pair makes a device with rights and returns its token and id.
func (h *harness) pair(rights domain.Rights) (token, id string) {
	h.t.Helper()
	var code struct {
		Code   string
		Rights domain.Rights
	}
	h.do("POST", "/api/devices/pairing-code", map[string]any{"rights": rights}, 200, &code)
	var res struct {
		Token  string
		Device domain.Device
		Server domain.ServerInfo
	}
	h.do("POST", "/api/pair", map[string]any{"code": code.Code, "deviceName": rights, "platform": "ios"}, 200, &res)
	if code.Rights != rights || res.Device.Rights != rights || (res.Server.DataDir != "") != (rights == domain.RightsAll) {
		h.t.Fatalf("%+v %+v", code, res)
	}
	return res.Token, res.Device.ID
}

func (h *harness) as(token string, fn func()) {
	old := h.token
	h.token = token
	defer func() { h.token = old }()
	fn()
}

// dial opens the socket of a device and returns a reader for the next event,
// which is "closed" when the server ended the connection.
func (h *harness) dial(token, more string) (*websocket.Conn, func() events.Event) {
	h.t.Helper()
	c, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(h.srv.URL, "http")+"/api/ws?token="+token+more, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { c.CloseNow() })
	return c, func() events.Event {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, b, err := c.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				h.t.Fatal("the connection is open, and nothing came")
			}
			return events.Event{Type: "closed"}
		}
		var ev events.Event
		_ = json.Unmarshal(b, &ev)
		return ev
	}
}

// untilClosed reads to the end of a stream. An event that was sent before the
// rights changed can still be on its way; read fails the test when the
// connection stays open.
func untilClosed(read func() events.Event) {
	for read().Type != "closed" {
	}
}

func (h *harness) card(bot domain.Bot, kind string) domain.ApprovalRequest {
	h.t.Helper()
	ar := domain.ApprovalRequest{ID: domain.NewID(), BotID: bot.ID, ThreadID: bot.ThreadID, Title: "x", Kind: kind, Risk: "low", State: domain.ApprovalPending, CreatedAt: domain.Now(),
		Preview: domain.Ptr("ls"), Options: []domain.ApprovalOption{{ID: "allow_once", Kind: "allow_once"}, {ID: "allow_always", Kind: "allow_always"}, {ID: "deny", Kind: "deny"}}}
	if err := h.app.Store.CreateApprovalRequest(context.Background(), ar); err != nil {
		h.t.Fatal(err)
	}
	return ar
}

func TestLimitedDevices(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	chat, chatID := h.pair(domain.RightsChat)
	approve, approveID := h.pair(domain.RightsApprove)
	all := h.token
	decide := func(token string, ar domain.ApprovalRequest, decision string, want int) {
		t.Helper()
		h.as(token, func() { h.do("POST", "/api/approvals/"+ar.ID, map[string]any{"decision": decision}, want, nil) })
	}

	for _, token := range []string{chat, approve} {
		h.as(token, func() {
			h.do("GET", "/api/bots", nil, 200, nil)
			h.do("GET", "/api/chief/"+b.ID, nil, 200, nil)
			h.do("POST", "/api/threads/"+b.ThreadID+"/read", map[string]any{"seq": 1}, 204, nil)
			for _, r := range [][2]string{{"GET", "/api/secrets"}, {"GET", "/api/files/content?path=.env"}, {"GET", "/api/connections"}, {"GET", "/api/providers"},
				{"GET", "/api/bots/" + b.ID + "/memories"}, {"PATCH", "/api/bots/" + b.ID}, {"DELETE", "/api/bots/" + b.ID}, {"POST", "/api/devices/pairing-code"},
				{"PATCH", "/api/devices/" + chatID}, {"PUT", "/api/device-settings"}, {"PATCH", "/api/safety"}, {"POST", "/api/approval-rules"}, {"POST", "/api/approval-rules/preview"},
				{"GET", "/api/mail"}, {"GET", "/api/meetings"}, {"POST", "/api/meetings/1/pause"}, {"POST", "/api/meetings/1/resume"}, {"GET", "/api/channels"}, {"GET", "/api/apple"}, {"PUT", "/api/apple/bots/" + b.ID}, {"PUT", "/api/chief/" + b.ID},
				{"DELETE", "/api/chief/" + b.ID + "/lessons/1"}, {"POST", "/api/mail/accounts"}, {"GET", "/api/mail/anything/new"}, {"GET", "/api/backups"}, {"HEAD", "/api/secrets"}} {
				var e struct {
					Error struct{ Code string }
				}
				out := any(&e)
				if r[0] == "HEAD" {
					out = nil
				}
				if h.do(r[0], r[1], nil, 403, out); r[0] != "HEAD" && e.Error.Code != "device_limited" {
					t.Errorf("%v: %+v", r, e)
				}
			}
			var ds []domain.Device
			if h.do("GET", "/api/devices", nil, 200, &ds); len(ds) != 1 {
				t.Errorf("it sees other devices: %+v", ds)
			}
		})
	}
	// It cannot sign out others, or offer itself as a computer, or move the user's clock.
	var mine domain.Device
	h.as(chat, func() {
		h.do("DELETE", "/api/devices/"+approveID, nil, 403, nil)
		h.do("PATCH", "/api/devices/me", map[string]any{"name": "Kitchen", "timezone": "nonsense", "computer": map[string]any{"enabled": true}}, 200, &mine)
	})
	if mine.Name != "Kitchen" || mine.Computer != nil {
		t.Fatalf("%+v", mine)
	}

	// Chat: questions only. Approve: one request at a time.
	question, tool, second := h.card(b, "question"), h.card(b, "execute"), h.card(b, "execute")
	site := h.card(b, "site")
	decide(approve, site, "allow_once", 403) // it stays on the list
	decide(approve, site, "deny", 200)
	decide(chat, tool, "allow_once", 403)
	decide(chat, tool, "deny", 403)
	decide(chat, question, "deny", 200)
	decide(approve, tool, "allow_always", 403)
	decide(approve, tool, "deny_always", 403)
	decide(approve, tool, "allow_once", 200)
	decide(all, second, "allow_always", 200)
	h.as(chat, func() { h.do("POST", "/api/approvals/"+tool.ID+"/overrule", nil, 403, nil) })
	h.as(approve, func() { h.do("POST", "/api/approvals/"+tool.ID+"/overrule", nil, 409, nil) })
	h.as(approve, func() {
		h.do("POST", "/api/approvals/"+tool.ID+"/secret", map[string]any{"value": "x"}, 403, nil)
	})
}

// The yes to "Keep this in your vault?" saves a secret for good, so a device
// that approves single requests does not give it, by a tap or in a call.
func TestLimitedDeviceSavesNoSecret(t *testing.T) {
	c := newCall(t, nil)
	keep := approvals.Request{Kind: "acorn", Server: "acorn", Tool: "secret_keep", Title: "Keep this in your vault: Wi-Fi?",
		Options: []domain.ApprovalOption{{ID: domain.DecisionAllowOnce, Name: "Keep in vault", Kind: domain.DecisionAllowOnce}, {ID: domain.DecisionDeny, Name: "No", Kind: domain.DecisionDeny}}}
	r, _ := c.ask(keep)
	watch, _ := c.ask(approvals.Request{Kind: "execute", Server: "acorn", Tool: "routine_watch_command", Title: "Run a command every 5 minutes"})
	approve, id := c.pair(domain.RightsApprove)
	c.as(approve, func() {
		// A routine runs it again and again.
		c.do("POST", "/api/approvals/"+watch.ID, map[string]any{"decision": "allow_once"}, 403, nil)
		c.do("POST", "/api/approvals/"+watch.ID, map[string]any{"decision": "deny"}, 200, nil)
		for _, d := range []string{"allow_once", "allow_always", "", "yes"} {
			c.do("POST", "/api/approvals/"+r.ID, map[string]any{"decision": d}, 403, nil)
		}
		c.do("POST", "/api/approvals/"+r.ID+"/secret", map[string]any{"value": "x"}, 403, nil)
		c.start()
	})
	if a := c.say(r.ID, "Yes, go ahead."); a.Commit {
		t.Errorf("a spoken yes: %+v", a)
	}
	c.worker("POST", "/asks/"+r.ID+"/commit", nil, 409, nil)
	if s := c.state(r.ID).State; s != domain.ApprovalPending {
		t.Fatalf("decided: %s", s)
	}
	c.as(approve, func() { c.do("POST", "/api/approvals/"+r.ID, map[string]any{"decision": "deny"}, 200, nil) })
	r, _ = c.ask(keep)
	c.do("PATCH", "/api/devices/"+id, map[string]any{"rights": "all"}, 200, nil)
	c.as(approve, func() { c.do("POST", "/api/approvals/"+r.ID, map[string]any{"decision": "allow_once"}, 200, nil) })
}

func TestLimitedDeviceSeesNoSetup(t *testing.T) {
	h := newHarness(t, nil)
	h.do("PUT", "/api/providers/openrouter", map[string]any{"apiKey": "made-up-key-1234", "baseUrl": "http://127.0.0.1:1/v1"}, 200, nil)
	brains := func() string {
		var raw json.RawMessage
		h.do("GET", "/api/brains", nil, 200, &raw)
		return string(raw)
	}
	if all := brains(); !strings.Contains(all, "1234") || !strings.Contains(all, "127.0.0.1:1") {
		t.Fatalf("not set up: %s", all)
	}
	chat, _ := h.pair(domain.RightsChat)
	h.as(chat, func() {
		if got := brains(); strings.Contains(got, "1234") || strings.Contains(got, "127.0.0.1:1") || !strings.Contains(got, "openrouter") {
			t.Errorf("%s", got)
		}
	})
}

// A spoken yes counts no more than a tap: a call from a device that only
// chats leaves the request on the screen, also when its rights end mid-call.
func TestVoiceYesNeedsTheRightToApprove(t *testing.T) {
	c := newCall(t, nil)
	r, _ := c.ask(issue("Fix the roof"))
	if a := c.say(r.ID, "Yes, go ahead."); !a.Commit {
		t.Fatalf("yes: %+v", a)
	}
	ds, err := c.app.Store.Devices(context.Background())
	if err != nil || len(ds) != 1 {
		t.Fatal(ds, err)
	}
	c.pair(domain.RightsAll) // so that this one can be lowered
	if _, err := c.app.Store.SetDeviceRights(context.Background(), ds[0].ID, domain.RightsChat); err != nil {
		t.Fatal(err)
	}
	c.worker("POST", "/asks/"+r.ID+"/commit", nil, 200, nil)
	if a := c.say(r.ID, "Yes, go ahead."); a.Commit || !strings.Contains(a.Say, "may only chat") {
		t.Fatalf("after lowering: %+v", a)
	}
	if s := c.state(r.ID).State; s != domain.ApprovalPending {
		t.Fatalf("decided: %s", s)
	}
	var next struct{ Ask *voice.Ask }
	c.worker("GET", "/asks/next?again=1", nil, 200, &next)
	if next.Ask != nil && next.Ask.ByVoice {
		t.Fatalf("%+v", next.Ask)
	}
}

func TestLimitedDeviceEvents(t *testing.T) {
	h := newHarness(t, nil)
	chat, id := h.pair(domain.RightsChat)
	c, read := h.dial(chat, "")
	var hello struct{ Rights domain.Rights }
	if ev := read(); ev.Type != "hello" || json.Unmarshal(ev.Data, &hello) != nil || hello.Rights != domain.RightsChat {
		t.Fatalf("%+v", ev)
	}
	since := h.app.Bus.Seq()
	publish := func() {
		h.app.Bus.Publish(events.TypeConnection, map[string]string{"x": "y"})
		h.app.Bus.Publish("mail.updated", nil)
		h.app.Bus.Publish("something.new", nil)
		h.app.Bus.Publish(events.TypeBotStatus, nil)
	}
	publish()
	if ev := read(); ev.Type != events.TypeBotStatus {
		t.Fatalf("it got %s", ev.Type)
	}
	// Also not when they are sent again.
	_, again := h.dial(chat, "&since="+jsonNum(float64(max(since, 1))))
	again()
	if ev := again(); ev.Type != events.TypeBotStatus {
		t.Fatalf("replayed: %s", ev.Type)
	}
	// It is no computer for bots.
	ctx := context.Background()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"computer.status","data":{"enabled":true}}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`)); err != nil {
		t.Fatal(err)
	}
	if ev := read(); ev.Type != "pong" {
		t.Fatal(ev.Type)
	}
	if ds, _ := h.app.Computer.Devices(ctx); len(ds) != 0 {
		t.Fatalf("%+v", ds)
	}
	if err := h.app.Hub.SendTo(id, events.TypeComputerRequest, nil); err != events.ErrOffline {
		t.Fatal(err)
	}
	// New rights: the open connection ends, the next one sees everything.
	h.do("PATCH", "/api/devices/"+id, map[string]any{"rights": "all"}, 200, nil)
	untilClosed(read)
	_, read = h.dial(chat, "")
	read()
	publish()
	if ev := read(); ev.Type != events.TypeConnection {
		t.Fatal(ev.Type)
	}
}

// A stream with every event must not go on after the device may only chat.
func TestLoweredRightsCutTheOpenConnection(t *testing.T) {
	h := newHarness(t, nil)
	token, id := h.pair(domain.RightsAll)
	_, read := h.dial(token, "")
	if ev := read(); ev.Type != events.TypeHello {
		t.Fatal(ev.Type)
	}
	h.do("PATCH", "/api/devices/"+id, map[string]any{"rights": "chat"}, 200, nil)
	untilClosed(read)
}

func TestChangeRights(t *testing.T) {
	h := newHarness(t, nil)
	var ds []domain.Device
	h.do("GET", "/api/devices", nil, 200, &ds)
	me := ds[0].ID
	if ds[0].Rights != domain.RightsAll {
		t.Fatalf("%+v", ds)
	}
	h.do("PATCH", "/api/devices/"+me, map[string]any{"rights": "chat"}, 409, nil)
	_, limited := h.pair(domain.RightsApprove)
	h.do("PATCH", "/api/devices/"+me, map[string]any{"rights": "chat"}, 409, nil) // a limited one does not help
	h.do("PATCH", "/api/devices/"+limited, map[string]any{"rights": "king"}, 400, nil)
	h.do("PATCH", "/api/devices/nobody", map[string]any{"rights": "chat"}, 404, nil)
	h.do("POST", "/api/devices/pairing-code", map[string]any{"rights": "king"}, 400, nil)
	h.do("POST", "/api/devices/pairing-code", nil, 200, nil) // an older app sends no body

	other, _ := h.pair(domain.RightsAll)
	h.do("PATCH", "/api/devices/me", map[string]any{"computer": map[string]any{"enabled": true}}, 200, nil)
	var d domain.Device
	if h.do("PATCH", "/api/devices/"+me, map[string]any{"rights": "chat"}, 200, &d); d.Computer != nil || d.Rights != domain.RightsChat {
		t.Fatalf("%+v", d)
	}
	h.do("GET", "/api/secrets", nil, 403, nil) // at once
	h.do("PATCH", "/api/devices/"+me, map[string]any{"rights": "all"}, 403, nil)
	h.as(other, func() { h.do("PATCH", "/api/devices/"+me, map[string]any{"rights": "all"}, 200, nil) })
	h.do("GET", "/api/secrets", nil, 200, nil)
}

func TestSignOutIdleDevices(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	old, oldID := h.pair(domain.RightsAll)
	online, onlineID := h.pair(domain.RightsChat)
	var ds []domain.Device
	h.do("GET", "/api/devices", nil, 200, &ds)
	past := domain.Now().Add(-31 * 24 * time.Hour)
	for _, d := range ds {
		if err := h.app.Store.TouchDevice(ctx, d.ID, past); err != nil {
			t.Fatal(err)
		}
	}
	// Off by default: whoever comes back after a long time is let in.
	var set domain.DeviceSettings
	if h.do("GET", "/api/device-settings", nil, 200, &set); set.SignOutAfterDays != 0 {
		t.Fatalf("%+v", set)
	}
	h.as(old, func() { h.do("GET", "/api/bots", nil, 200, nil) })
	_ = h.app.Store.TouchDevice(ctx, oldID, past.Add(-time.Hour))
	_, read := h.dial(online, "")
	read()
	_ = h.app.Store.TouchDevice(ctx, onlineID, past)

	h.do("PUT", "/api/device-settings", map[string]any{"signOutAfterDays": 7}, 400, nil)
	h.do("PUT", "/api/device-settings", map[string]any{"signOutAfterDays": 30}, 200, &set)
	h.as(old, func() { h.do("GET", "/api/bots", nil, 401, nil) })
	h.as(online, func() { h.do("GET", "/api/bots", nil, 200, nil) }) // an open connection is use

	// The last device with every right gets in however long it was away.
	h.do("GET", "/api/devices", nil, 200, &ds)
	if len(ds) != 2 {
		t.Fatalf("%+v", ds)
	}
	for _, d := range ds {
		_ = h.app.Store.TouchDevice(ctx, d.ID, past)
	}
	h.do("GET", "/api/bots", nil, 200, nil)
}
