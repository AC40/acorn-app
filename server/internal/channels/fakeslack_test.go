package channels_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeSlack is a small Slack: the Web API methods Acorn uses, Socket Mode and
// the file store. It behaves as docs.slack.dev says.
type fakeSlack struct {
	t        *testing.T
	srv      *httptest.Server
	botToken string
	appToken string

	mu      sync.Mutex
	seq     int
	tickets map[string]string // ticket → the app it is for
	conn    map[string]*websocket.Conn
	conns   int
	others  int // programs that hold a connection to the app, too
	acks    []string
	sent    []slackSent
	edits   []slackSent
	eyes    map[string]int    // message → 1 while the eyes are on it
	history []map[string]any  // every message of a person, oldest first
	page    int               // how many messages a call for the history gives at most
	files   map[string][]byte // path → content to download
	uploads map[string][]byte // file id → bytes
	shared  []slackSent
	limited int // answer the next posts with 429
	refuse  map[string]string
	fails   map[string]int // so many calls of a method end with a fault first

	// onPost runs before chat.postMessage is answered: the message is there,
	// and Acorn does not know it yet.
	onPost func(slackSent)
}

// The tokens of a second app in the workspace. Its direct messages are
// channels of their own ("D1-A2").
const (
	secondBotToken = "xoxb-second-bot"
	secondAppToken = "xapp-second-app"
)

type slackSent struct {
	Channel, Thread, TS, Text string
	Blocks                    []map[string]any
	Raw                       string // the blocks as JSON
	Files                     []string
}

func newFakeSlack(t *testing.T) *fakeSlack {
	f := &fakeSlack{t: t, botToken: "xoxb-test-bot", appToken: "xapp-test-app", tickets: map[string]string{}, conn: map[string]*websocket.Conn{}, page: 100, eyes: map[string]int{},
		files: map[string][]byte{}, uploads: map[string][]byte{}, refuse: map[string]string{}, fails: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// ts is the next message timestamp.
func (f *fakeSlack) ts() string {
	f.seq++
	return fmt.Sprintf("%d.%06d", time.Now().Unix(), f.seq)
}

func (f *fakeSlack) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/socket/"):
		f.socket(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/files/"):
		f.mu.Lock()
		b, ok := f.files[r.URL.Path]
		f.mu.Unlock()
		if !ok || r.Header.Get("Authorization") != "Bearer "+f.botToken {
			http.Redirect(w, r, "/sign-in", http.StatusFound)
			return
		}
		_, _ = w.Write(b)
		return
	case strings.HasPrefix(r.URL.Path, "/upload/"):
		b, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "" {
			f.t.Error("the token went to the upload address")
		}
		f.mu.Lock()
		f.uploads[strings.TrimPrefix(r.URL.Path, "/upload/")] = b
		f.mu.Unlock()
		return
	case !strings.HasPrefix(r.URL.Path, "/api/"):
		w.WriteHeader(404)
		return
	}
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	_ = r.ParseForm()
	p := r.PostForm
	ok := func(v map[string]any) {
		v["ok"] = true
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(code string) { _ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": code}) }
	apps := map[string]string{f.botToken: "A1", secondBotToken: "A2"}
	if method == "apps.connections.open" {
		apps = map[string]string{f.appToken: "A1", secondAppToken: "A2"}
	}
	app := apps[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if app == "" {
		fail("invalid_auth")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if code := f.refuse[method]; code != "" {
		fail(code)
		return
	}
	if f.fails[method] > 0 {
		f.fails[method]--
		fail("internal_error")
		return
	}
	if ch := p.Get("channel"); ch != "" && strings.HasSuffix(ch, "-A2") != (app == "A2") {
		fail("channel_not_found")
		return
	}
	message := func() (slackSent, bool) {
		m := slackSent{Channel: p.Get("channel"), Thread: p.Get("thread_ts"), Text: p.Get("text"), Raw: p.Get("blocks")}
		if m.Raw != "" {
			if err := json.Unmarshal([]byte(m.Raw), &m.Blocks); err != nil {
				fail("invalid_blocks_format")
				return m, false
			}
		}
		md := 0
		for _, b := range m.Blocks {
			if b["type"] == "markdown" {
				md += len([]rune(b["text"].(string)))
			}
			if b["type"] == "rich_text" && strings.Contains(m.Raw, `"text":""`) {
				fail("invalid_blocks")
				return m, false
			}
		}
		if md > 12000 {
			fail("msg_blocks_too_long")
			return m, false
		}
		return m, true
	}
	switch method {
	case "auth.test":
		ok(map[string]any{"url": "https://acme.slack.com/", "team": "Acme", "user": "pal", "team_id": "T1", "user_id": "UBOT" + app, "bot_id": "B1"})
	case "apps.connections.open":
		f.seq++
		ticket := fmt.Sprint(f.seq)
		f.tickets[ticket] = app
		ok(map[string]any{"url": "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/socket/" + ticket})
	case "chat.postMessage":
		if f.limited > 0 {
			f.limited--
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		if m, good := message(); good {
			m.TS = f.ts()
			f.sent = append(f.sent, m)
			if on := f.onPost; on != nil {
				f.mu.Unlock()
				on(m)
				f.mu.Lock()
			}
			ok(map[string]any{"channel": m.Channel, "ts": m.TS})
		}
	case "chat.update":
		if m, good := message(); good {
			m.TS = p.Get("ts")
			f.edits = append(f.edits, m)
			ok(map[string]any{"channel": m.Channel, "ts": m.TS})
		}
	case "reactions.add", "reactions.remove":
		if p.Get("name") != "eyes" {
			fail("invalid_name")
			return
		}
		if method == "reactions.add" {
			f.eyes[p.Get("timestamp")]++
		} else {
			if f.eyes[p.Get("timestamp")] == 0 {
				fail("no_reaction")
				return
			}
			f.eyes[p.Get("timestamp")]--
		}
		ok(map[string]any{})
	case "conversations.history", "conversations.replies":
		out := f.stored(p.Get("channel"), p.Get("ts"))
		if method == "conversations.history" {
			slices.Reverse(out) // the newest first
		}
		out = slices.DeleteFunc(out, func(m map[string]any) bool { return m["ts"].(string) <= p.Get("oldest") })
		at, _ := strconv.Atoi(p.Get("cursor"))
		end, next := min(at+f.page, len(out)), ""
		if end < len(out) {
			next = strconv.Itoa(end)
		}
		ok(map[string]any{"messages": out[at:end], "has_more": next != "", "response_metadata": map[string]any{"next_cursor": next}})
	case "files.getUploadURLExternal":
		f.seq++
		id := fmt.Sprintf("F%d", f.seq)
		ok(map[string]any{"upload_url": f.srv.URL + "/upload/" + id, "file_id": id})
	case "files.completeUploadExternal":
		var files []struct{ ID, Title string }
		if json.Unmarshal([]byte(p.Get("files")), &files) != nil {
			fail("invalid_arguments")
			return
		}
		m := slackSent{Channel: p.Get("channel_id"), Thread: p.Get("thread_ts"), Text: p.Get("initial_comment")}
		for _, x := range files {
			m.Files = append(m.Files, x.Title+"="+string(f.uploads[x.ID]))
		}
		f.shared = append(f.shared, m)
		ok(map[string]any{"files": files})
	default:
		fail("unknown_method")
	}
}

// socket is one Socket Mode connection: a ticket works once.
func (f *fakeSlack) socket(w http.ResponseWriter, r *http.Request) {
	ticket := strings.TrimPrefix(r.URL.Path, "/socket/")
	f.mu.Lock()
	app, others := f.tickets[ticket], f.others
	delete(f.tickets, ticket)
	f.mu.Unlock()
	if app == "" {
		w.WriteHeader(403)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	hello := fmt.Sprintf(`{"type":"hello","num_connections":%d,"connection_info":{"app_id":%q},"debug_info":{"approximate_connection_time":3600}}`, others+1, app)
	if conn.Write(r.Context(), websocket.MessageText, []byte(hello)) != nil {
		return
	}
	f.mu.Lock()
	f.conn[app] = conn
	f.conns++
	f.mu.Unlock()
	for {
		_, b, err := conn.Read(r.Context())
		if err != nil {
			break
		}
		var a struct {
			ID string `json:"envelope_id"`
		}
		_ = json.Unmarshal(b, &a)
		f.mu.Lock()
		f.acks = append(f.acks, a.ID)
		f.mu.Unlock()
	}
	f.mu.Lock()
	if f.conn[app] == conn {
		delete(f.conn, app)
	}
	f.mu.Unlock()
}

func (f *fakeSlack) connections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conns
}

// stored are the messages of a direct message as Slack hands them over later:
// links have got a preview. thread "" are those outside of threads, else the
// first message of a thread and what was written there.
func (f *fakeSlack) stored(channel, thread string) (out []map[string]any) {
	for _, m := range f.history {
		in, _ := m["thread_ts"].(string)
		first := in == "" || in == m["ts"]
		if m["channel"] != channel || thread == "" && !first || thread != "" && in != thread && m["ts"] != thread {
			continue
		}
		c := maps.Clone(m)
		delete(c, "channel")
		delete(c, "channel_type")
		if text, _ := c["text"].(string); strings.Contains(text, "<http") {
			c["attachments"] = []any{map[string]any{"from_url": text, "service_name": "Example", "title": "A page", "text": "What the page says", "fallback": "A page"}}
		}
		for _, r := range f.history {
			if r["channel"] == channel && r["thread_ts"] == m["ts"] && r["ts"] != m["ts"] {
				c["thread_ts"], c["latest_reply"] = m["ts"], r["ts"]
			}
		}
		out = append(out, c)
	}
	return out
}

// frame sends a raw frame, once a connection is there.
func (f *fakeSlack) frame(v map[string]any) { f.t.Helper(); f.frameTo("A1", v) }

func (f *fakeSlack) frameTo(app string, v map[string]any) {
	f.t.Helper()
	b, _ := json.Marshal(v)
	waitFor(f.t, "a connection to Slack", func() bool {
		f.mu.Lock()
		conn := f.conn[app]
		f.mu.Unlock()
		return conn != nil && conn.Write(context.Background(), websocket.MessageText, b) == nil
	})
}

func (f *fakeSlack) envelope(app, kind string, payload map[string]any) {
	f.t.Helper()
	f.mu.Lock()
	f.seq++
	id := fmt.Sprintf("env-%d", f.seq)
	f.mu.Unlock()
	polls := 0
	waitFor(f.t, "the acknowledgement", func() bool {
		if polls%25 == 0 { // Slack sends it again when a connection ended before the answer
			f.frameTo(app, map[string]any{"type": kind, "envelope_id": id, "accepts_response_payload": false, "payload": payload})
		}
		polls++
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Contains(f.acks, id)
	})
}

// event is a message event of a direct message, which is in the history from
// then on. The channel of user U1 is D1.
func (f *fakeSlack) event(user, text string, extra map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	ts := f.ts()
	m := map[string]any{"type": "message", "channel_type": "im", "channel": "D" + strings.TrimPrefix(user, "U"), "user": user, "text": text, "ts": ts, "event_ts": ts}
	for k, v := range extra {
		m[k] = v
	}
	f.history = append(f.history, m)
	return m
}

func (f *fakeSlack) deliver(event map[string]any) {
	f.t.Helper()
	app := "A1"
	if strings.HasSuffix(event["channel"].(string), "-A2") {
		app = "A2"
	}
	f.envelope(app, "events_api", map[string]any{"type": "event_callback", "team_id": "T1", "api_app_id": "A1", "event_id": "Ev", "event": event})
}

// message sends a direct message and returns its timestamp.
func (f *fakeSlack) message(user, text string, extra map[string]any) string {
	f.t.Helper()
	m := f.event(user, text, extra)
	f.deliver(m)
	return m["ts"].(string)
}

func (f *fakeSlack) press(user, messageTS, value string) {
	f.t.Helper()
	channel := "D" + strings.TrimPrefix(user, "U")
	f.envelope("A1", "interactive", map[string]any{"type": "block_actions", "user": map[string]any{"id": user}, "channel": map[string]any{"id": channel},
		"container": map[string]any{"type": "message", "message_ts": messageTS, "channel_id": channel}, "message": map[string]any{"ts": messageTS},
		"actions": []map[string]any{{"type": "button", "action_id": value, "value": value}}})
}

func (f *fakeSlack) sentTo(channel string) []slackSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []slackSent
	for _, s := range f.sent {
		if s.Channel == channel {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeSlack) editsOf() []slackSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]slackSent(nil), f.edits...)
}

func (f *fakeSlack) sharedFiles() []slackSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]slackSent(nil), f.shared...)
}

// set changes how Slack behaves.
func (f *fakeSlack) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// buttons returns the labels and values of a card.
func (s slackSent) buttons() (labels []string, values map[string]string) {
	values = map[string]string{}
	for _, b := range s.Blocks {
		if b["type"] != "actions" {
			continue
		}
		for _, e := range b["elements"].([]any) {
			el := e.(map[string]any)
			label := el["text"].(map[string]any)["text"].(string)
			labels = append(labels, label)
			values[label] = el["value"].(string)
		}
	}
	return labels, values
}
