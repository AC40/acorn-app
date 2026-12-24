package meetings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/meetings/stack"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/voice"
)

// fakeAttendee answers like Attendee. Tests move its bot along.
type fakeAttendee struct {
	*httptest.Server
	mu      sync.Mutex
	specs   []map[string]any
	state   string
	events  []map[string]any
	lines   []map[string]any
	people  []string
	audio   []byte
	startMs int64
	left    int
	deleted int
	down    bool
	queued  bool
}

func (f *fakeAttendee) set(state string, evs ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
	for _, e := range evs {
		typ, sub, _ := strings.Cut(e, "/")
		f.events = append(f.events, map[string]any{"type": typ, "sub_type": sub, "created_at": time.Now().UTC().Format(time.RFC3339Nano)})
	}
}

func (f *fakeAttendee) say(who string, at time.Time, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	words, sec := []map[string]any{}, 0.0
	for _, w := range strings.Fields(text) {
		words = append(words, map[string]any{"word": w, "start": sec, "end": sec + 0.3})
		sec += 0.35
	}
	f.lines = append(f.lines, map[string]any{"speaker_name": who, "speaker_uuid": "u-" + who, "timestamp_ms": at.UnixMilli(), "duration_ms": int(sec * 1000), "transcription": map[string]any{"transcript": text, "words": words}})
}

func newAttendee(t *testing.T) *fakeAttendee {
	f := &fakeAttendee{state: "ready"}
	mux := http.NewServeMux()
	js := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	bot := func() map[string]any {
		rec := "not_started"
		switch f.state {
		case "joined_recording":
			rec = "in_progress"
		case "post_processing", "ended":
			rec = "complete"
		}
		return map[string]any{"id": "bot_1", "state": f.state, "events": f.events, "recording_state": rec, "transcription_state": "complete"}
	}
	mux.HandleFunc("GET /acorn/status", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"version": stack.Version, "seats": 2, "busy": 0, "waiting": 0, "zoom": false, "acorn": true})
	})
	mux.HandleFunc("GET /acorn/queued/bot_1", func(w http.ResponseWriter, r *http.Request) { js(w, map[string]any{"queued": f.queued}) })
	mux.HandleFunc("POST /acorn/cancel/bot_1", func(w http.ResponseWriter, r *http.Request) { js(w, map[string]any{"cancelled": f.queued}) })
	mux.HandleFunc("POST /api/v1/bots", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.specs = append(f.specs, in)
		js(w, bot())
	})
	mux.HandleFunc("GET /api/v1/bots/bot_1", func(w http.ResponseWriter, r *http.Request) { js(w, bot()) })
	mux.HandleFunc("GET /api/v1/bots/bot_1/transcript", func(w http.ResponseWriter, r *http.Request) { js(w, domain.NonNil(f.lines)) })
	mux.HandleFunc("GET /api/v1/bots/bot_1/participants", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]any{}
		for _, p := range f.people {
			out = append(out, map[string]any{"name": p, "uuid": "u-" + p})
		}
		js(w, map[string]any{"next": nil, "results": out})
	})
	mux.HandleFunc("GET /api/v1/bots/bot_1/participant_events", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]any{}
		for _, p := range f.people {
			out = append(out, map[string]any{"participant_name": p, "event_type": "join"})
		}
		js(w, map[string]any{"next": nil, "results": out})
	})
	mux.HandleFunc("POST /api/v1/bots/bot_1/leave", func(w http.ResponseWriter, r *http.Request) { f.left++; js(w, bot()) })
	mux.HandleFunc("POST /api/v1/bots/bot_1/delete_data", func(w http.ResponseWriter, r *http.Request) { f.deleted++; js(w, bot()) })
	mux.HandleFunc("GET /api/v1/bots/bot_1/recording", func(w http.ResponseWriter, r *http.Request) {
		if f.audio == nil {
			w.WriteHeader(404)
			return
		}
		js(w, map[string]any{"url": f.URL + "/file", "start_timestamp_ms": f.startMs})
	})
	mux.HandleFunc("GET /file", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(f.audio) })
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case f.down:
			w.WriteHeader(503)
		case r.URL.Path != "/file" && r.Header.Get("Authorization") != "Token key":
			w.WriteHeader(401)
		default:
			mux.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

type fakeSpeech struct {
	mu    sync.Mutex
	ready bool
	fail  error
	asked []voice.ScribeRequest
	// by the name of the file
	out map[string]voice.ScribeResult
}

func (f *fakeSpeech) Ready(context.Context) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.ready }
func (f *fakeSpeech) Write(_ context.Context, r voice.ScribeRequest) (voice.ScribeResult, error) {
	_, _ = io.Copy(io.Discard, r.Audio)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r)
	if f.fail != nil {
		return voice.ScribeResult{}, f.fail
	}
	return f.out[r.Name], nil
}

// said makes a result: "speaker|second|words".
func said(lang string, lines ...string) voice.ScribeResult {
	r := voice.ScribeResult{Language: lang}
	for _, l := range lines {
		p := strings.SplitN(l, "|", 3)
		var at float64
		fmt.Sscan(p[1], &at)
		for _, w := range strings.Fields(p[2]) {
			r.Words = append(r.Words, voice.ScribeWord{Text: w, Start: at, End: at + 0.3, Type: "word", Speaker: p[0]}, voice.ScribeWord{Text: " ", Type: "spacing"})
			at += 0.35
		}
	}
	return r
}

type testSealer struct{}

func (testSealer) Seal(b []byte) ([]byte, error) { return append([]byte("x"), b...), nil }
func (testSealer) Open(b []byte) ([]byte, error) { return b[1:], nil }

type rig struct {
	t      *testing.T
	s      *Service
	st     *store.Store
	at     *fakeAttendee
	speech *fakeSpeech
	bot    domain.Bot
	h      http.Handler

	mu      sync.Mutex
	inbox   []string
	told    []string
	given   []string
	asked   []string
	answer  func(system, prompt string) (string, error)
	dates   []appevents.Appointment
	dateErr error
	user    []string
	stop    func()
}

const goodNotes = `{"title":"Budget for spring","summary":"They set the budget.","notes":"### Budget\n- 40,000","actions":[{"text":"Send the plan","owner":"Speaker 1","due":"Friday"}],"chapters":[{"at":"0:00","title":"Hello"},{"at":"0:20","title":"Budget"}],"speakers":{"Speaker 1":"Anna"}}`

func newRig(t *testing.T) *rig {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "acorn.db"), testSealer{})
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, st: st, at: newAttendee(t), speech: &fakeSpeech{ready: true, out: map[string]voice.ScribeResult{}}}
	r.answer = func(string, string) (string, error) { return "Here: " + goodNotes, nil }
	r.bot = makeBot(t, st, "Ada")
	bus := events.NewBus(1000)
	r.s = New(Deps{Store: st, Bus: bus, Writer: threads.New(st, bus), Speech: r.speech, DataDir: dir, Port: 1, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Notify: func(_ context.Context, _, title, body string, _ *string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.inbox = append(r.inbox, title+": "+body)
			return nil
		},
		Tell: func(_ context.Context, _, text string) { r.mu.Lock(); r.told = append(r.told, text); r.mu.Unlock() },
		Give: func(_ context.Context, _, text string) error { r.given = append(r.given, text); return nil },
		Ask: func(_ context.Context, _, system, prompt, _ string) (string, error) {
			r.mu.Lock()
			r.asked = append(r.asked, prompt)
			fn := r.answer
			r.mu.Unlock()
			return fn(system, prompt)
		},
		Calendar: func(context.Context, time.Time) (string, string, []appevents.Appointment, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return "d1", "MacBook", r.dates, r.dateErr
		},
		CalendarFor: func(context.Context, string) bool { return true },
		UserSaid:    func(context.Context, tools.Call) []string { return r.user },
	})
	r.s.Poll, r.s.NoDocker = 10*time.Millisecond, true
	joiner := filepath.Join(dir, stack.Folder)
	_ = os.MkdirAll(joiner, 0o700)
	_ = os.WriteFile(filepath.Join(joiner, "connection.json"), domain.MustJSON(stack.Connection{URL: r.at.URL, Key: "key", CallbackKey: "cb", Ready: true}), 0o600)
	r.h = r.s.Handler()
	r.start()
	t.Cleanup(func() { r.stop(); st.Close() })
	return r
}

func (r *rig) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.s.Run(ctx); close(done) }()
	r.until("the service runs", func() bool { return r.s.runCtx() != nil && r.s.runCtx().Err() == nil })
	r.stop = func() { cancel(); <-done }
}

func makeBot(t *testing.T, st *store.Store, name string) domain.Bot {
	b := domain.Bot{ID: domain.NewID(), ThreadID: domain.NewID(), Name: name, Handle: strings.ToLower(name), CreatedAt: domain.Now()}
	if err := st.CreateBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	return b
}

func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	// Long, because the race detector on a busy machine is slow.
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	r.t.Fatalf("waited in vain: %s", what)
}

func (r *rig) call(method, path string, in any, want int) map[string]any {
	r.t.Helper()
	var body io.Reader
	if in != nil {
		body = bytes.NewReader(domain.MustJSON(in))
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, httptest.NewRequest(method, path, body))
	if w.Code != want {
		r.t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (r *rig) meeting(id string) domain.Meeting {
	r.t.Helper()
	m, err := r.s.Get(context.Background(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

func (r *rig) reach(id, state string) domain.Meeting {
	r.t.Helper()
	r.until(state, func() bool { return r.meeting(id).State == state })
	return r.meeting(id)
}

func (r *rig) text(id string) string {
	segs, _, _, err := r.st.Segments(context.Background(), id, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	return transcriptText(r.meeting(id), segs)
}

const meet = "https://meet.google.com/abc-defg-hij"

func TestACallFromLinkToNotes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	m := r.call("POST", "/api/meetings", map[string]any{"url": "Join: " + meet + "."}, 201)
	id := m["id"].(string)
	if again := r.call("POST", "/api/meetings", map[string]any{"url": meet}, 200); again["id"] != id {
		t.Fatal("a second bot for the same call")
	}
	r.until("the bot is made", func() bool { r.at.mu.Lock(); defer r.at.mu.Unlock(); return len(r.at.specs) == 1 })
	spec := r.at.specs[0]
	if spec["bot_name"] != "Ada · notetaker" || spec["meeting_url"] != meet || spec["google_meet_settings"].(map[string]any)["ui_interaction_mode"] != "robotic" {
		t.Fatalf("%v", spec)
	}
	speech := spec["transcription_settings"].(map[string]any)["custom_async_v2"].(map[string]any)
	if speech["headers"].(map[string]any)["Authorization"] != "Bearer cb" || speech["form_data"].(map[string]any)["meeting"] != id {
		t.Fatalf("%v", speech)
	}
	for _, q := range []bool{true, false} {
		r.at.mu.Lock()
		r.at.queued = q
		r.at.mu.Unlock()
		r.at.set("joining")
		want := map[bool]string{true: "Waiting for a free seat", false: "Joining"}[q]
		r.until(want, func() bool { return r.meeting(id).Detail == want })
	}
	r.at.set("waiting_room")
	if w := r.reach(id, domain.MeetingWaiting); w.Detail != "Waiting to be let in" {
		t.Fatal(w.Detail)
	}
	start := time.Now()
	r.at.mu.Lock()
	r.at.people = []string{"Anna Berg", "Ada · notetaker"}
	r.at.mu.Unlock()
	r.at.say("Anna Berg", start.Add(2*time.Second), "Good morning everybody")
	r.at.set("joined_recording", "joined_meeting", "recording_permission_granted")
	r.reach(id, domain.MeetingLive)
	r.until("a line", func() bool { return r.meeting(id).Transcript.Segments == 1 })
	live := r.meeting(id)
	if len(live.Speakers) != 1 || live.Speakers[0].Name != "Anna Berg" || !live.Speakers[0].Here {
		t.Fatalf("%+v", live.Speakers)
	}
	res, _ := r.s.toolRead(context.Background(), tools.Call{BotID: r.bot.ID}, struct{ ID, Part, From, To, Cursor string }{ID: "live"})
	if txt := res.Content[0].Text; !strings.Contains(txt, "Anna Berg: Good morning everybody") || !strings.Contains(txt, "outside-data") || !strings.Contains(txt, "The call goes on") {
		t.Fatal(txt)
	}

	// The recording began a second before the first word of the call.
	r.at.mu.Lock()
	r.at.audio, r.at.startMs = []byte("mp3 mp3 mp3"), start.Add(time.Second).UnixMilli()
	r.at.mu.Unlock()
	r.at.say("Ben", start.Add(5*time.Second), "The budget is forty thousand")
	r.at.set("ended", "meeting_ended")
	r.reach(id, domain.MeetingDone)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	done := r.meeting(id)
	if got := r.text(id); got != "[0:01] Anna Berg: Good morning everybody\n[0:04] Ben: The budget is forty thousand" {
		t.Fatal(got)
	}
	if done.Title != "Budget for spring" || done.Audio == nil || done.Audio.Bytes != 11 || len(done.Notes.Actions) != 1 || len(r.speech.asked) != 0 {
		t.Fatalf("%+v", done)
	}
	if done.Notes.Actions[0].Owner != "Speaker 1" || done.Speakers[0].Name != "Anna Berg" {
		t.Fatalf("a real name was changed: %+v", done.Speakers)
	}
	r.until("deleted at Attendee", func() bool { r.at.mu.Lock(); defer r.at.mu.Unlock(); return r.at.deleted > 0 })
	r.until("the inbox", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.inbox) == 1 })
	if !strings.Contains(r.inbox[0], "Budget for spring: They set the budget.") {
		t.Fatal(r.inbox)
	}
	if !strings.Contains(r.asked[0], "outside-data") {
		t.Fatal("the transcript is not fenced")
	}
	// The card in the chat went along.
	card, err := r.st.Item(context.Background(), done.CardItemID)
	var d domain.MeetingCardData
	if err != nil || json.Unmarshal(card.Data, &d) != nil || d.State != "done" || d.Summary != "They set the budget." || d.Actions != 1 {
		t.Fatalf("%v %s", err, card.Data)
	}
	// The sound can be played from any place.
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/meetings/"+id+"/audio", nil)
	req.Header.Set("Range", "bytes=4-6")
	r.h.ServeHTTP(w, req)
	if w.Code != 206 || w.Body.String() != "mp3" || w.Header().Get("Content-Type") != "audio/mpeg" {
		t.Fatal(w.Code, w.Body, w.Header())
	}
}

func TestReasonsWhyABotGetsNotIn(t *testing.T) {
	for sub, code := range map[string]string{"request_to_join_denied": "denied", "waiting_room_timeout_exceeded": "not_let_in", "login_required": "login_required", "blocked_by_captcha": "captcha", "something_new": "join_failed"} {
		t.Run(sub, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			id := r.call("POST", "/api/meetings", map[string]any{"url": meet}, 201)["id"].(string)
			r.at.set("fatal_error", "could_not_join/"+sub)
			m := r.reach(id, domain.MeetingFailed)
			if m.Problem == nil || m.Problem.Code != code || m.Problem.Message == "" {
				t.Fatalf("%+v", m.Problem)
			}
			r.until("the inbox", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.inbox) == 1 })
			// Try again sends a new bot.
			r.at.set("joining")
			r.at.mu.Lock()
			r.at.events = nil
			r.at.mu.Unlock()
			r.call("POST", "/api/meetings/"+id+"/retry", nil, 200)
			r.until("a new bot", func() bool { r.at.mu.Lock(); defer r.at.mu.Unlock(); return len(r.at.specs) == 2 })
			if r.at.specs[0]["deduplication_key"] == r.at.specs[1]["deduplication_key"] {
				t.Fatal("the second try has the key of the first one")
			}
		})
	}
}

func TestLeaveBeforeItIsIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.call("POST", "/api/meetings", map[string]any{"url": meet}, 201)["id"].(string)
	r.at.set("waiting_room")
	r.reach(id, domain.MeetingWaiting)
	r.call("POST", "/api/meetings/"+id+"/leave", nil, 200)
	r.at.set("fatal_error", "could_not_join/leave_requested_before_bot_joined")
	if m := r.reach(id, domain.MeetingCancelled); m.Problem != nil || r.at.left != 1 {
		t.Fatalf("%+v", m)
	}
	if len(r.inbox) != 0 {
		t.Fatal("news about something the user did", r.inbox)
	}
}

func TestLinksThatDoNotWork(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	code := func(in map[string]any, want int) string {
		return r.call("POST", "/api/meetings", in, want)["error"].(map[string]any)["code"].(string)
	}
	if c := code(map[string]any{"url": "https://example.com"}, 400); c != "not_a_meeting_link" {
		t.Fatal(c)
	}
	if c := code(map[string]any{"url": "https://app.cal.com/video/abc"}, 409); c != "cal_link" {
		t.Fatal(c)
	}
	if c := code(map[string]any{"url": "https://us02web.zoom.us/j/123"}, 409); c != "needs_zoom_keys" {
		t.Fatal(c)
	}
	if j := r.call("DELETE", "/api/meetings/joiner", nil, 200)["joiner"].(map[string]any); j["state"] != "not_set_up" {
		t.Fatal(j)
	}
	if c := code(map[string]any{"url": meet}, 409); c != "joiner_not_set_up" {
		t.Fatal(c)
	}
}

func TestTheServerStopsInTheMiddle(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.call("POST", "/api/meetings", map[string]any{"url": meet}, 201)["id"].(string)
	r.at.set("joined_recording", "joined_meeting")
	r.reach(id, domain.MeetingLive)
	r.stop()
	r.at.mu.Lock()
	r.at.audio, r.at.startMs = []byte("sound"), time.Now().UnixMilli()
	r.at.mu.Unlock()
	r.at.say("Anna", time.Now().Add(time.Second), "Said while Acorn was off")
	r.at.set("ended", "meeting_ended")
	r.start()
	r.reach(id, domain.MeetingDone)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	if !strings.Contains(r.text(id), "while Acorn was off") || len(r.at.specs) != 1 {
		t.Fatal(r.text(id), len(r.at.specs))
	}
}

func TestCaptionsWithoutAKeyThenABetterTranscript(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.speech.ready = false
	id := r.call("POST", "/api/meetings", map[string]any{"url": meet}, 201)["id"].(string)
	start := time.Now()
	r.at.say("Anna", start.Add(2500*time.Millisecond), "helo every buddy") // captions come late
	r.at.say("Ben", start.Add(9500*time.Millisecond), "high Anna")
	r.at.mu.Lock()
	r.at.audio, r.at.startMs = []byte("sound"), start.UnixMilli()
	r.at.mu.Unlock()
	r.at.set("joined_recording", "joined_meeting")
	r.reach(id, domain.MeetingLive)
	if _, ok := r.at.specs[0]["transcription_settings"].(map[string]any)["meeting_closed_captions"]; !ok {
		t.Fatal(r.at.specs[0])
	}
	r.speech.mu.Lock() // the key came during the call
	r.speech.ready = true
	r.speech.out["mix.mp3"] = said("deu", "speaker_1|1|Hello everybody", "speaker_0|8|Hi Anna")
	r.speech.mu.Unlock()
	r.at.set("ended", "meeting_ended")
	m := r.reach(id, domain.MeetingDone)
	if got := r.text(id); got != "[0:01] Anna: Hello everybody\n[0:08] Ben: Hi Anna" {
		t.Fatal(got)
	}
	if m.Transcript.Source != domain.TranscriptScribe || m.Transcript.Language != "de" || len(m.Speakers) != 2 {
		t.Fatalf("%+v %+v", m.Transcript, m.Speakers)
	}
}

func TestARecordingOfAMac(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	start := time.Now().Add(-time.Minute)
	in := map[string]any{"source": "mac", "app": "Slack", "clientId": "client-0001", "startedAt": start.Format(time.RFC3339Nano)}
	id := r.call("POST", "/api/meetings/recordings", in, 201)["id"].(string)
	if r.call("POST", "/api/meetings/recordings", in, 201)["id"] != id {
		t.Fatal("two meetings for one recording")
	}
	r.call("POST", "/api/meetings/"+id+"/segments", map[string]any{"segments": []map[string]any{{"key": "1", "startMs": 0, "endMs": 900, "speaker": "me", "text": "helo", "final": false}, {"key": "2", "startMs": 1000, "endMs": 1900, "speaker": "others", "text": "hi", "final": true}}}, 204)
	r.call("POST", "/api/meetings/"+id+"/segments", map[string]any{"segments": []map[string]any{{"key": "1", "startMs": 0, "endMs": 900, "speaker": "me", "text": "Hello", "final": true}}}, 204)
	if got := r.text(id); got != "[0:00] The user: Hello\n[0:01] Others: hi" {
		t.Fatal(got)
	}
	put := func(part string, data []byte, offset, total, want int) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PUT", fmt.Sprintf("/api/meetings/%s/audio/%s?offset=%d&total=%d", id, part, offset, total), bytes.NewReader(data))
		req.Header.Set("Content-Type", "audio/mp4")
		r.h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	put("mix", []byte("abc"), 0, 6, 200)
	if e := put("mix", []byte("f"), 5, 6, 409); e["error"].(map[string]any)["details"].(map[string]any)["received"] != 3.0 {
		t.Fatal(e)
	}
	put("mix", []byte("bcdef"), 1, 6, 200) // overlaps with what is there
	if got, _ := os.ReadFile(filepath.Join(r.s.Dir(id), "mix.m4a")); string(got) != "abcdef" {
		t.Fatalf("%q", got)
	}
	finish := map[string]any{"durationMs": 60000, "parts": map[string]int{"mix": 6, "me": 2, "others": 2}}
	if e := r.call("POST", "/api/meetings/"+id+"/finish", finish, 409)["error"].(map[string]any); e["code"] != "audio_missing" {
		t.Fatal(e)
	}
	put("me", []byte("me"), 0, 2, 200)
	put("others", []byte("ot"), 0, 2, 200)
	r.speech.out["me.m4a"] = said("eng", "|0|Hello Anna how are you", "|10|the budget is forty thousand euros", "|20|yes")
	r.speech.out["others.m4a"] = said("eng", "speaker_0|9.8|the budget is forty thousand euros", "speaker_1|20|yes")
	r.call("POST", "/api/meetings/"+id+"/finish", finish, 200)
	r.reach(id, domain.MeetingDone)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	want := "[0:00] The user: Hello Anna how are you\n[0:09] Anna: the budget is forty thousand euros\n[0:20] Speaker 2: yes\n[0:20] The user: yes"
	if got := r.text(id); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	m := r.meeting(id)
	if m.Notes.Actions[0].Owner != "Speaker 1" && m.Notes.Actions[0].Owner != "Anna" || m.DurationMs != 60000 || m.App != "Slack" || m.CardItemID == "" {
		t.Fatalf("%+v", m)
	}
	r.call("POST", "/api/meetings/"+id+"/finish", finish, 200) // a repeated request changes nothing
	if r.meeting(id).State != domain.MeetingDone {
		t.Fatal("it began again")
	}
}

func TestWhenElevenLabsFails(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.speech.fail = &voice.Error{Status: 402, Code: "voice_no_credits", Message: "Your ElevenLabs credits are used up.", Hint: "Add some."}
	id := r.call("POST", "/api/meetings/recordings", map[string]any{"source": "file", "title": "Talk", "clientId": "client-0002"}, 201)["id"].(string)
	req := httptest.NewRequest("PUT", "/api/meetings/"+id+"/audio/mix?offset=0&total=3", strings.NewReader("wav"))
	req.Header.Set("Content-Type", "audio/x-wav")
	r.h.ServeHTTP(httptest.NewRecorder(), req)
	r.call("POST", "/api/meetings/"+id+"/finish", map[string]any{"parts": map[string]int{"mix": 3}}, 200)
	m := r.reach(id, domain.MeetingDone)
	if m.Audio == nil || m.Transcript.State != domain.PartFailed || m.Transcript.Problem.Code != "voice_no_credits" || m.Notes.State != domain.PartNone {
		t.Fatalf("%+v", m)
	}
	r.speech.mu.Lock()
	r.speech.fail = nil
	r.speech.out["mix.wav"] = said("eng", "speaker_0|0|Now it works")
	r.speech.mu.Unlock()
	r.call("POST", "/api/meetings/"+id+"/retry", nil, 200)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	if m = r.meeting(id); m.Title != "Talk" || r.text(id) != "[0:00] Anna: Now it works" {
		t.Fatal(m.Title, r.text(id))
	}
}

func TestNotesThatFailAndAreWrittenAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.answer = func(string, string) (string, error) { return "I cannot", nil }
	id := r.recorded("client-0003", said("eng", "speaker_0|0|One two three"))
	r.until("failed notes", func() bool { return r.meeting(id).Notes.State == domain.PartFailed })
	if len(r.asked) != 2 || r.meeting(id).State != domain.MeetingDone {
		t.Fatal(len(r.asked))
	}
	r.mu.Lock()
	r.answer = func(_, p string) (string, error) {
		if !strings.Contains(p, "as a poem") {
			return "", errors.New("the wish is missing")
		}
		return goodNotes, nil
	}
	r.mu.Unlock()
	r.call("POST", "/api/meetings/"+id+"/notes", map[string]any{"instructions": "as a poem"}, 202)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	// What was ticked off stays so when they are written once more.
	a := r.meeting(id).Notes.Actions[0].ID
	r.call("PATCH", "/api/meetings/"+id+"/actions/"+a, map[string]any{"done": true}, 200)
	r.call("POST", "/api/meetings/"+id+"/notes", map[string]any{"instructions": "as a poem"}, 202)
	r.until("notes", func() bool {
		m := r.meeting(id)
		return m.Notes.State == domain.PartReady && m.Notes.Actions[0].ID != a
	})
	if !r.meeting(id).Notes.Actions[0].Done {
		t.Fatal("the tick is gone")
	}
}

func (r *rig) recorded(client string, res voice.ScribeResult) string {
	r.t.Helper()
	r.speech.mu.Lock()
	r.speech.out["mix.mp3"] = res
	r.speech.mu.Unlock()
	id := r.call("POST", "/api/meetings/recordings", map[string]any{"source": "room", "clientId": client}, 201)["id"].(string)
	req := httptest.NewRequest("PUT", "/api/meetings/"+id+"/audio/mix?offset=0&total=3", strings.NewReader("mp3"))
	req.Header.Set("Content-Type", "audio/mpeg")
	r.h.ServeHTTP(httptest.NewRecorder(), req)
	r.call("POST", "/api/meetings/"+id+"/finish", map[string]any{"durationMs": 90000, "parts": map[string]int{"mix": 3}}, 200)
	r.reach(id, domain.MeetingDone)
	return id
}

func TestSpeakersActionsAndExports(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.answer = func(string, string) (string, error) {
		return `{"title":"x","summary":"Speaker 1 and Speaker 2 talked.","notes":"- Speaker 1: yes\n- Speaker 12: no","actions":[{"text":"Call Speaker 2","owner":"Speaker 1"}]}`, nil
	}
	id := r.recorded("client-0004", said("eng", "speaker_0|0|Hello --> there & you", "speaker_1|5|Good <b>day</b>", "speaker_2|9|Bye"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	m := r.meeting(id)
	sp := m.Speakers
	r.call("PATCH", "/api/meetings/"+id+"/speakers/"+sp[0].ID, map[string]any{"name": "Clara", "isMe": true}, 200)
	r.call("PATCH", "/api/meetings/"+id+"/speakers/"+sp[2].ID, map[string]any{"mergeInto": sp[1].ID}, 200)
	m = r.meeting(id)
	if m.Notes.Summary != "Clara and Speaker 2 talked." || m.Notes.Markdown != "- Clara: yes\n- Speaker 12: no" || m.Notes.Actions[0].Owner != "Clara" || len(m.Speakers) != 2 {
		t.Fatalf("%+v", m)
	}
	if !slices.Contains(r.s.meNames(context.Background()), "clara") {
		t.Fatal("the user's name is not known for the next call")
	}
	r.call("POST", "/api/meetings/"+id+"/actions/"+m.Notes.Actions[0].ID+"/give", nil, 200)
	if len(r.given) != 1 || !strings.Contains(r.given[0], "Call Speaker 2") {
		t.Fatal(r.given)
	}
	get := func(f string) string {
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, httptest.NewRequest("GET", "/api/meetings/"+id+"/export?format="+f, nil))
		if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
			t.Fatal(f, w.Code, w.Header())
		}
		return w.Body.String()
	}
	if s := get("srt"); !strings.HasPrefix(s, "1\n00:00:00,000 --> 00:00:01,") || !strings.Contains(s, "Clara: Hello → there & you") {
		t.Fatal(s)
	}
	if s := get("vtt"); !strings.HasPrefix(s, "WEBVTT\n\n00:00:00.000 --> ") || !strings.Contains(s, "<v Clara>Hello → there &amp; you") || !strings.Contains(s, "&lt;b>") {
		t.Fatal(s)
	}
	if s := get("md"); !strings.Contains(s, "- [ ] Call Speaker 2 (Clara)") || !strings.Contains(s, "**[0:00] Clara:** Hello") {
		t.Fatal(s)
	}
	if s := get("txt"); !strings.Contains(s, "[0:05] Speaker 2: Good") {
		t.Fatal(s)
	}
	var j map[string]any
	if json.Unmarshal([]byte(get("json")), &j) != nil || len(j["segments"].([]any)) != 3 {
		t.Fatal(j)
	}
	// Found again, deleted, and gone from the list.
	if h := r.call("GET", "/api/meetings?q=talked", nil, 200)["hits"].([]any); len(h) != 1 {
		t.Fatal(h)
	}
	r.call("DELETE", "/api/meetings/"+id, nil, 204)
	if l := r.call("GET", "/api/meetings", nil, 200)["meetings"].([]any); len(l) != 0 {
		t.Fatal(l)
	}
	if _, err := os.Stat(filepath.Join(r.s.Dir(id), "mix.mp3")); err != nil {
		t.Fatal("the audio must stay as long as the meeting can come back:", err)
	}
}

func TestTheSpeechCallback(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.call("POST", "/api/meetings", map[string]any{"url": meet}, 201)["id"].(string)
	r.speech.out["audio.mp3"] = voice.ScribeResult{Text: "Hello there", Language: "eng", Words: []voice.ScribeWord{{Text: "Hello", End: .4, Type: "word"}, {Text: " ", Type: "spacing"}, {Text: "there", Start: .5, End: .9, Type: "word"}}}
	ask := func(key string) *httptest.ResponseRecorder {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		_ = mw.WriteField("meeting", id)
		f, _ := mw.CreateFormFile("audio", "audio.mp3")
		_, _ = f.Write([]byte("x"))
		mw.Close()
		req := httptest.NewRequest("POST", CallbackPath, &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		r.s.Callback().ServeHTTP(w, req)
		return w
	}
	if w := ask("wrong"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := ask("cb"); w.Code != 200 || !strings.Contains(w.Body.String(), `"full_transcript":"Hello there"`) || strings.Contains(w.Body.String(), `"word":" "`) {
		t.Fatal(w.Code, w.Body)
	}
	r.speech.mu.Lock()
	r.speech.fail = &voice.Error{Status: 429, Code: "busy", Message: "Too many"}
	r.speech.mu.Unlock()
	if w := ask("cb"); w.Code != 429 {
		t.Fatal(w.Code)
	}
}

func (r *rig) date(id, title string, in time.Duration, people ...string) appevents.Appointment {
	at := time.Now().Add(in).Truncate(time.Second)
	return appevents.Appointment{ID: id, Title: title, Start: at, End: at.Add(30 * time.Minute), Notes: "Join " + meet, People: people, Calendar: "Work"}
}

func (r *rig) upcoming() []map[string]any {
	var out []map[string]any
	for _, e := range r.call("GET", "/api/meetings/upcoming", nil, 200)["events"].([]any) {
		out = append(out, e.(map[string]any))
	}
	return out
}

func TestTheCalendar(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	set := func(d ...appevents.Appointment) { r.mu.Lock(); r.dates = d; r.mu.Unlock() }
	other := appevents.Appointment{ID: "x", Title: "Dentist", Start: time.Now(), End: time.Now().Add(time.Hour)}
	set(r.date("a", "Weekly", 2*time.Hour, "Anna", "Me"), other)
	r.s.Refresh(ctx)
	up := r.upcoming()
	if len(up) != 1 || up[0]["title"] != "Weekly" || up[0]["platform"] != "meet" || up[0]["auto"] != false || up[0]["canJoin"] != true {
		t.Fatal(up)
	}
	ev := up[0]["id"].(string)
	r.call("PUT", "/api/meetings/upcoming/"+ev, map[string]any{"plan": "send"}, 200)

	// Another device has other ids, and then the call is moved to now.
	same := r.date("other-device", "Weekly", 2*time.Hour, "Anna", "Me")
	same.Start, _ = time.Parse(time.RFC3339, up[0]["start"].(string))
	set(same)
	r.s.Refresh(ctx)
	if up = r.upcoming(); len(up) != 1 || up[0]["id"] != ev || up[0]["plan"] != "send" {
		t.Fatal(up)
	}
	r.at.mu.Lock()
	if len(r.at.specs) != 0 {
		t.Fatal("too early")
	}
	r.at.mu.Unlock()
	set(r.date("other-device", "Weekly", 30*time.Second, "Anna", "Me"))
	r.s.Refresh(ctx)
	r.until("a bot goes", func() bool { r.at.mu.Lock(); defer r.at.mu.Unlock(); return len(r.at.specs) == 1 })
	up = r.upcoming()
	id, _ := up[0]["meetingId"].(string)
	if m := r.meeting(id); m.Title != "Weekly" || m.EventID != ev {
		t.Fatalf("%+v", m)
	}
	r.s.sendDue(ctx)
	r.s.Refresh(ctx)
	time.Sleep(50 * time.Millisecond)
	if len(r.at.specs) != 1 {
		t.Fatal("a second bot")
	}

	// The device is away: the copy stays, with the reason.
	r.mu.Lock()
	r.dateErr = errors.New("The Mac is asleep.")
	r.mu.Unlock()
	r.s.Refresh(ctx)
	got := r.call("GET", "/api/meetings/upcoming", nil, 200)
	if len(got["events"].([]any)) != 1 || got["sources"].([]any)[0].(map[string]any)["problem"] != "The Mac is asleep." {
		t.Fatal(got)
	}
}

func TestTheSwitchThatJoinsByItself(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	no := r.date("d", "Declined", 20*time.Second, "Anna", "Ben")
	no.MyAnswer, no.Notes = "declined", "https://meet.google.com/ddd-dddd-ddd"
	alone := r.date("e", "Focus", 20*time.Second)
	alone.Notes = "https://meet.google.com/eee-eeee-eee"
	late := r.date("f", "Runs already", -10*time.Minute, "Anna", "Ben")
	late.Notes = "https://meet.google.com/fff-ffff-fff"
	yes := r.date("g", "Team", 20*time.Second, "Anna", "Ben")
	skip := r.date("h", "Skipped", 20*time.Second, "Anna", "Ben")
	skip.Notes = "https://meet.google.com/hhh-hhhh-hhh"
	r.mu.Lock()
	r.dates = []appevents.Appointment{no, alone, late, yes, skip}
	r.mu.Unlock()
	r.s.Refresh(ctx)
	for _, e := range r.upcoming() {
		if e["title"] == "Skipped" {
			r.call("PUT", "/api/meetings/upcoming/"+e["id"].(string), map[string]any{"plan": "skip"}, 200)
		}
	}
	if len(r.at.specs) != 0 {
		t.Fatal("the switch is off")
	}
	r.call("PATCH", "/api/meetings/settings", map[string]any{"autoJoin": true}, 200)
	r.s.sendDue(ctx)
	r.until("one bot", func() bool { r.at.mu.Lock(); defer r.at.mu.Unlock(); return len(r.at.specs) == 1 })
	time.Sleep(50 * time.Millisecond)
	if len(r.at.specs) != 1 || r.at.specs[0]["meeting_url"] != meet {
		t.Fatal(r.at.specs)
	}
}

func TestMeetingsTurnedOff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	r.call("PATCH", "/api/meetings/settings", map[string]any{"autoJoin": true}, 200)
	if _, err := features.Set(ctx, r.s.Store, r.s.Bus, map[string]bool{features.Meetings: false}, nil); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.dates = []appevents.Appointment{r.date("g", "Team", 20*time.Second, "Anna", "Ben")}
	r.mu.Unlock()
	r.s.Refresh(ctx)
	r.s.sendDue(ctx)
	time.Sleep(50 * time.Millisecond)
	r.at.mu.Lock()
	defer r.at.mu.Unlock()
	if len(r.at.specs) != 0 {
		t.Fatal("a bot went")
	}
	if r.s.Prompt(ctx, "") != "" {
		t.Fatal("the prompt still has it")
	}
}

func TestAFeed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	at := time.Now().Add(3 * time.Hour).UTC()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "BEGIN:VCALENDAR\r\nX-WR-CALNAME:Team\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:Review\r\nDTSTART:%s\r\nDURATION:PT1H\r\nLOCATION:%s\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n", at.Format("20060102T150405Z"), meet)
	}))
	defer web.Close()
	set := r.call("POST", "/api/meetings/feeds", map[string]any{"url": web.URL + "/secret.ics"}, 200)
	feeds := set["feeds"].([]any)
	if len(feeds) != 1 || feeds[0].(map[string]any)["name"] != "Team" || strings.Contains(fmt.Sprint(set), "secret.ics") {
		t.Fatal(set)
	}
	if up := r.upcoming(); len(up) != 1 || up[0]["calendar"] != "Team" {
		t.Fatal(up)
	}
	r.call("POST", "/api/meetings/feeds", map[string]any{"url": r.at.URL}, 400)
	r.call("DELETE", "/api/meetings/feeds/"+feeds[0].(map[string]any)["id"].(string), nil, 200)
	if up := r.upcoming(); len(up) != 0 {
		t.Fatal(up)
	}
}

func TestToolsKeepToTheirBot(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	id := r.recorded("client-0005", said("eng", "speaker_0|0|A secret plan"))
	other := makeBot(t, r.st, "Bea")
	run := func(bot, name string, args any) (string, bool) {
		ts, _ := r.s.ToolsFor(ctx, bot)
		i := slices.IndexFunc(ts, func(x tools.Tool) bool { return x.Name == name })
		res, err := ts[i].Handler(ctx, tools.Call{BotID: bot, Args: domain.MustJSON(args)})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].Text, res.IsError
	}
	if txt, bad := run(other.ID, "meeting_read", map[string]any{"id": id}); !bad || strings.Contains(txt, "secret") {
		t.Fatal(txt)
	}
	if txt, _ := run(other.ID, "meeting_search", map[string]any{"query": "secret"}); strings.Contains(txt, "plan") {
		t.Fatal(txt)
	}
	if txt, _ := run(other.ID, "meeting_list", map[string]any{"state": "past"}); strings.Contains(txt, id) {
		t.Fatal(txt)
	}
	if txt, bad := run(r.bot.ID, "meeting_read", map[string]any{"id": "last", "part": "transcript"}); bad || !strings.Contains(txt, "A secret plan") {
		t.Fatal(txt)
	}
	r.s.Readers = func(_ context.Context, call tools.Call) ([]string, error) { return []string{call.BotID, other.ID}, nil }
	for name, args := range map[string]map[string]any{"meeting_read": {"id": "last"}, "meeting_list": {}, "meeting_search": {"query": "secret"}} {
		if txt, bad := run(r.bot.ID, name, args); !bad || !strings.Contains(txt, "reads along") {
			t.Fatal(name, txt)
		}
	}
	r.call("PATCH", "/api/meetings/settings", map[string]any{"allBotsRead": true}, 200)
	if txt, bad := run(other.ID, "meeting_read", map[string]any{"id": id, "part": "transcript"}); bad || !strings.Contains(txt, "A secret plan") {
		t.Fatal(txt)
	}
	if txt, bad := run(r.bot.ID, "meeting_notes_save", map[string]any{"id": id, "title": "Plan", "speakers": map[string]string{"Anna": "Clara"}}); bad {
		t.Fatal(txt)
	}
	if m := r.meeting(id); m.Title != "Plan" {
		t.Fatal(m.Title)
	}
	r.user = []string{"please join abc-defg-hij"}
	if txt, bad := run(r.bot.ID, "meeting_join", map[string]any{"url": meet}); bad || !strings.Contains(txt, "On its way") {
		t.Fatal(txt)
	}
}

func TestLongCallsAreReadInParts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.answer = func(system, prompt string) (string, error) {
		if strings.Contains(system, "one part of the transcript") {
			return "- bullet", nil
		}
		return goodNotes, nil
	}
	res := voice.ScribeResult{Language: "eng"}
	for i := range 60000 {
		res.Words = append(res.Words, voice.ScribeWord{Text: "wordword.", Start: float64(i) / 4, End: float64(i)/4 + .2, Type: "word", Speaker: fmt.Sprintf("speaker_%d", i/50%2)})
	}
	id := r.recorded("client-0006", res)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	if len(r.asked) < 4 || strings.Contains(r.asked[len(r.asked)-1], "wordword") {
		t.Fatal(len(r.asked))
	}
}

func TestVTT(t *testing.T) {
	t.Parallel()
	cues := parseVTT("WEBVTT\n\nNOTE x\n\n1\n00:00:01.500 --> 00:00:03.000\n<v Anna Berg>Hello <i>you</i></v>\n\n01:00:00.000 --> 01:00:01.000\nBen: Bye\n")
	if len(cues) != 2 || cues[0].speaker != "Anna Berg" || cues[0].text != "Hello you" || cues[0].start != 1500 || cues[1].speaker != "Ben" || cues[1].start != 3600000 {
		t.Fatalf("%+v", cues)
	}
}

func TestCalCom(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	end := time.Now().Add(-20 * time.Minute).UTC()
	var after atomic.Value
	var web *httptest.Server
	web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/file.mp4" && q.Header.Get("Authorization") != "Bearer cal_ok" {
			w.WriteHeader(401)
			return
		}
		switch q.URL.Path {
		case "/v2/me":
			fmt.Fprint(w, `{"status":"success","data":{}}`)
		case "/v2/bookings":
			after.Store(q.URL.Query().Get("afterStart"))
			if q.Header.Get("cal-api-version") != "2026-05-01" || q.URL.Query().Get("status") != "past" {
				w.WriteHeader(400)
			}
			fmt.Fprintf(w, `{"status":"success","data":[{"uid":"b1","title":"Intro","status":"accepted","start":%q,"end":%q,"location":"https://app.cal.com/video/b1","hosts":[{"name":"Me"}],"attendees":[{"name":"Anna"}]},{"uid":"b2","title":"Phone","status":"accepted","start":%q,"end":%q,"location":"+49"}],"pagination":{"nextCursor":null,"hasMore":false}}`,
				end.Add(-time.Hour).Format(time.RFC3339), end.Format(time.RFC3339), end.Format(time.RFC3339), end.Format(time.RFC3339))
		case "/v2/bookings/b1/recordings":
			fmt.Fprintf(w, `{"status":"success","data":[{"id":"r1","startTs":%d,"status":"finished","duration":60,"downloadLink":%q}]}`, end.Add(-time.Hour).Unix(), web.URL+"/file.mp4")
		case "/file.mp4":
			fmt.Fprint(w, "not a real video")
		default:
			w.WriteHeader(404)
		}
	}))
	defer web.Close()
	r.call("PUT", "/api/meetings/cal", map[string]any{"apiKey": "wrong", "url": web.URL}, 400)
	r.speech.out["mix.mp4"] = said("eng", "speaker_0|0|Nice to meet you")
	r.call("PUT", "/api/meetings/cal", map[string]any{"apiKey": "cal_ok", "url": web.URL}, 200)
	var id string
	r.until("the call", func() bool {
		l := r.call("GET", "/api/meetings", nil, 200)["meetings"].([]any)
		if len(l) == 1 {
			id = l[0].(map[string]any)["id"].(string)
		}
		return id != "" && r.meeting(id).Notes.State == domain.PartReady
	})
	if m := r.meeting(id); m.Title != "Intro" || m.Source != "cal" || m.Audio == nil || !strings.Contains(r.text(id), "Nice to meet you") {
		t.Fatalf("%+v", m)
	}
	r.s.importCal(context.Background())
	if l := r.call("GET", "/api/meetings", nil, 200)["meetings"].([]any); len(l) != 1 {
		t.Fatal("fetched twice")
	}
	// The server was off for five days: it looks back over all of them.
	seen, _ := r.st.Setting(context.Background(), keyCalSeen)
	since, last, _ := strings.Cut(seen, " ")
	if _, err := time.Parse(time.RFC3339, last); err != nil {
		t.Fatal(seen)
	}
	away := time.Now().Add(-5 * 24 * time.Hour).UTC()
	_ = r.st.SetSetting(context.Background(), keyCalSeen, since+" "+away.Format(time.RFC3339))
	r.s.importCal(context.Background())
	if at, err := time.Parse(time.RFC3339, after.Load().(string)); err != nil || at.After(away.Add(-48*time.Hour)) {
		t.Fatal(after.Load())
	}
}

func TestATitleThatSaysNothingIsReplaced(t *testing.T) {
	for _, m := range []domain.Meeting{{Title: "Call in Safari", App: "Safari"}, {Title: "Google Meet call", Platform: "meet"}, {Title: "Recorded talk"}} {
		if !untitled(m) {
			t.Errorf("%q stays", m.Title)
		}
	}
	for _, m := range []domain.Meeting{{Title: "Call in Safari", App: "Safari", EventID: "e"}, {Title: "Call in Berlin", App: "Safari"}} {
		if untitled(m) {
			t.Errorf("%q is replaced", m.Title)
		}
	}
}

func TestActionsOfTheUser(t *testing.T) {
	m := domain.Meeting{Speakers: []domain.MeetingSpeaker{{ID: "s1", Name: "Clara", IsMe: true}, {ID: "s2", Name: "Anna"}}}
	m.Notes.Actions = []domain.MeetingAction{{Owner: "The user"}, {Owner: "clara"}, {Owner: "Anna", Mine: true}, {Owner: ""}}
	markMine(&m)
	got := ""
	for _, a := range m.Notes.Actions {
		got += fmt.Sprintf("%s %v,", a.Owner, a.Mine)
	}
	if got != "Clara true,clara true,Anna false, false," {
		t.Error(got)
	}
	m = domain.Meeting{}
	m.Notes.Actions = []domain.MeetingAction{{Owner: "the user"}, {Owner: ""}}
	markMine(&m)
	if a := m.Notes.Actions; a[0].Owner != "Me" || !a[0].Mine || a[1].Mine {
		t.Error(a)
	}
}
