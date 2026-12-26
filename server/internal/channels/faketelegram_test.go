package channels_test

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

// fakeTelegram is a small Bot API server: it queues updates for
// getUpdates and records what the bot sends.
type fakeTelegram struct {
	t     *testing.T
	srv   *httptest.Server
	token string

	mu      sync.Mutex
	updates []map[string]any
	nextUp  int64
	nextMsg int64
	sent    []tgSent
	edits   []tgSent
	actions []int64
	answers []string
	files   map[string][]byte
	busy    int  // so many messages are refused first
	noCards bool // a message with buttons is refused
	polls   int  // open getUpdates calls

	// onGetMe and onSend run before the call is answered.
	onGetMe func()
	onSend  func(tgSent)
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// length counts as Telegram does: UTF-16 units of what the reader sees.
func length(text string, isHTML bool) int {
	if isHTML {
		text = html.UnescapeString(htmlTag.ReplaceAllString(text, ""))
	}
	return len(utf16.Encode([]rune(text)))
}

type tgSent struct {
	Method    string
	ChatID    int64
	MessageID int64
	Text      string
	HTML      bool
	Silent    bool
	Keyboard  [][]map[string]any
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{t: t, token: "123456:TEST-token", nextUp: 1, nextMsg: 1000, files: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTelegram) reply(w http.ResponseWriter, result any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *fakeTelegram) fail(w http.ResponseWriter, code int, desc string) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": desc})
}

func (f *fakeTelegram) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/file/bot"+f.token+"/") {
		p := strings.TrimPrefix(r.URL.Path, "/file/bot"+f.token+"/")
		f.mu.Lock()
		b, ok := f.files[p]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write(b)
		return
	}
	prefix := "/bot" + f.token + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		f.fail(w, 401, "Unauthorized")
		return
	}
	method := strings.TrimPrefix(r.URL.Path, prefix)
	var p map[string]any
	_ = json.NewDecoder(r.Body).Decode(&p)
	num := func(k string) int64 {
		switch v := p[k].(type) {
		case float64:
			return int64(v)
		}
		return 0
	}
	switch method {
	case "getMe":
		f.mu.Lock()
		on := f.onGetMe
		f.mu.Unlock()
		if on != nil {
			on()
		}
		f.reply(w, map[string]any{"id": 4242, "is_bot": true, "first_name": "Acorn Test", "username": "acorn_test_bot"})
	case "setMyCommands", "deleteWebhook":
		f.reply(w, true)
	case "getUpdates":
		f.mu.Lock()
		f.polls++
		f.mu.Unlock()
		defer func() { f.mu.Lock(); f.polls--; f.mu.Unlock() }()
		off := num("offset")
		deadline := time.Now().Add(150 * time.Millisecond)
		for {
			f.mu.Lock()
			var out []map[string]any
			for _, u := range f.updates {
				if int64(u["update_id"].(int64)) >= off {
					out = append(out, u)
				}
			}
			f.mu.Unlock()
			if len(out) > 0 || time.Now().After(deadline) {
				if out == nil {
					out = []map[string]any{}
				}
				f.reply(w, out)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	case "sendMessage":
		text, _ := p["text"].(string)
		f.mu.Lock()
		busy := f.busy > 0
		if busy {
			f.busy--
		}
		f.mu.Unlock()
		if busy {
			w.WriteHeader(429)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 429, "description": "Too Many Requests: retry after 1", "parameters": map[string]any{"retry_after": 1}})
			return
		}
		f.mu.Lock()
		refused := f.noCards && keyboard(p) != nil
		f.mu.Unlock()
		if refused {
			f.fail(w, 400, "Bad Request: BUTTON_DATA_INVALID")
			return
		}
		isHTML := p["parse_mode"] == "HTML"
		if length(text, isHTML) > 4096 {
			f.fail(w, 400, "Bad Request: message is too long")
			return
		}
		if isHTML && strings.Count(text, "<b>") != strings.Count(text, "</b>") {
			f.fail(w, 400, "Bad Request: can't parse entities")
			return
		}
		f.mu.Lock()
		f.nextMsg++
		s := tgSent{Method: method, ChatID: num("chat_id"), MessageID: f.nextMsg, Text: text, HTML: isHTML, Silent: p["disable_notification"] == true, Keyboard: keyboard(p)}
		f.sent = append(f.sent, s)
		on := f.onSend
		f.mu.Unlock()
		if on != nil {
			on(s)
		}
		f.reply(w, map[string]any{"message_id": s.MessageID, "chat": map[string]any{"id": s.ChatID, "type": "private"}, "date": time.Now().Unix()})
	case "editMessageText":
		text, _ := p["text"].(string)
		f.mu.Lock()
		f.edits = append(f.edits, tgSent{Method: method, ChatID: num("chat_id"), MessageID: num("message_id"), Text: text, Keyboard: keyboard(p)})
		f.mu.Unlock()
		f.reply(w, true)
	case "sendChatAction":
		f.mu.Lock()
		f.actions = append(f.actions, num("chat_id"))
		f.mu.Unlock()
		f.reply(w, true)
	case "answerCallbackQuery":
		text, _ := p["text"].(string)
		f.mu.Lock()
		f.answers = append(f.answers, text)
		f.mu.Unlock()
		f.reply(w, true)
	case "getFile":
		id, _ := p["file_id"].(string)
		f.reply(w, map[string]any{"file_id": id, "file_path": "files/" + id + ".jpg"})
	default:
		f.fail(w, 404, "Not Found: method "+method)
	}
}

func keyboard(p map[string]any) [][]map[string]any {
	rm, ok := p["reply_markup"].(map[string]any)
	if !ok {
		return nil
	}
	raw, _ := json.Marshal(rm["inline_keyboard"])
	var kb [][]map[string]any
	_ = json.Unmarshal(raw, &kb)
	return kb
}

// push queues an update.
func (f *fakeTelegram) push(u map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u["update_id"] = f.nextUp
	f.nextUp++
	f.updates = append(f.updates, u)
}

var msgSeq int64 = 1

// message queues a text message from a private chat.
func (f *fakeTelegram) message(chat int64, text string, extra map[string]any) {
	msgSeq++
	m := map[string]any{"message_id": msgSeq, "date": time.Now().Unix(), "text": text,
		"chat": map[string]any{"id": chat, "type": "private", "first_name": "Sam"},
		"from": map[string]any{"id": chat, "is_bot": false, "first_name": "Sam", "username": "sam"}}
	for k, v := range extra {
		m[k] = v
	}
	f.push(map[string]any{"message": m})
}

func (f *fakeTelegram) callback(chat, messageID int64, data string) {
	f.push(map[string]any{"callback_query": map[string]any{"id": "cb" + data, "data": data,
		"from":    map[string]any{"id": chat, "is_bot": false, "first_name": "Sam"},
		"message": map[string]any{"message_id": messageID, "date": time.Now().Unix(), "chat": map[string]any{"id": chat, "type": "private"}}}})
}

func (f *fakeTelegram) sentTo(chat int64) []tgSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []tgSent
	for _, s := range f.sent {
		if s.ChatID == chat {
			out = append(out, s)
		}
	}
	return out
}

// got counts the messages to a chat that hold part.
func (f *fakeTelegram) got(chat int64, part string) (n int) {
	for _, s := range f.sentTo(chat) {
		if strings.Contains(s.Text, part) {
			n++
		}
	}
	return n
}

// cards are the messages with buttons, oldest first.
func (f *fakeTelegram) cards(chat int64) (out []tgSent) {
	for _, s := range f.sentTo(chat) {
		if len(s.Keyboard) > 0 {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeTelegram) editsOf() []tgSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tgSent(nil), f.edits...)
}

func (f *fakeTelegram) answersOf() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.answers...)
}

func (f *fakeTelegram) typingCount(chat int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.actions {
		if c == chat {
			n++
		}
	}
	return n
}

// waitFor polls cond until it holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
