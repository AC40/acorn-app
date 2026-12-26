package meetings

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/meetings/stack"
	"acorn/internal/outside"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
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

// sent are the orders for bots so far.
func (f *fakeAttendee) sent() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.specs)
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
		case "joined_recording_paused":
			rec = "paused"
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
	// during runs while a recording is being written down
	during func()
}

func (f *fakeSpeech) Ready(context.Context) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.ready }

func (f *fakeSpeech) Write(_ context.Context, r voice.ScribeRequest) (voice.ScribeResult, error) {
	_, _ = io.Copy(io.Discard, r.Audio)
	f.mu.Lock()
	during := f.during
	f.mu.Unlock()
	if during != nil {
		during()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r)
	if f.fail != nil {
		return voice.ScribeResult{}, f.fail
	}
	return f.out[r.Name], nil
}

func (f *fakeSpeech) requests() []voice.ScribeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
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

// testSealer cannot open anything while broken is set, as after a restore
// with another key.
type testSealer struct{ broken atomic.Bool }

func (*testSealer) Seal(b []byte) ([]byte, error) { return append([]byte("x"), b...), nil }

func (k *testSealer) Open(b []byte) ([]byte, error) {
	if k.broken.Load() {
		return nil, errors.New("another key")
	}
	return b[1:], nil
}

type rig struct {
	t      *testing.T
	s      *Service
	st     *store.Store
	at     *fakeAttendee
	speech *fakeSpeech
	key    *testSealer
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
	// accounts are the dates in the calendar accounts, by id.
	accounts    map[string][]appevents.Appointment
	accountsErr error
	user        []string
	readers     []string // the bots that see what a tool brings, besides the caller
	// requests are the questions to the user, allow is the answer to all.
	requests []approvals.Request
	marks    []outside.Source
	allow    bool
	stop     func()
	fullDisk logged
}

const goodNotes = `{"title":"Budget for spring","summary":"They set the budget.","notes":"### Budget\n- 40,000","actions":[{"text":"Send the plan","owner":"Speaker 1","due":"Friday"}],"chapters":[{"at":"0:00","title":"Hello"},{"at":"0:20","title":"Budget"}],"speakers":{"Speaker 1":"Anna"}}`

func newRig(t *testing.T) *rig {
	ctx := context.Background()
	dir := t.TempDir()
	key := &testSealer{}
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(dir, "acorn.db")), key)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, st: st, key: key, at: newAttendee(t), speech: &fakeSpeech{ready: true, out: map[string]voice.ScribeResult{}}}
	r.answer = func(string, string) (string, error) { return "Here: " + goodNotes, nil }
	r.bot = makeBot(t, st, "Ada")
	bus := events.NewBus(1000)
	r.s = New(Deps{Store: st, Bus: bus, Writer: threads.New(st, bus), Speech: r.speech, DataDir: dir, Port: 1, Log: slog.New(slog.NewTextHandler(&r.fullDisk, nil)),
		Notify: func(_ context.Context, _, title, body string, _ *string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.inbox = append(r.inbox, title+": "+body)
			return nil
		},
		Give: func(_ context.Context, _, text string) error { r.given = append(r.given, text); return nil },
		Calendar: func(context.Context, time.Time) (string, string, []appevents.Appointment, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return "d1", "MacBook", r.dates, r.dateErr
		},
		CalendarFor: func(context.Context, string) bool { return true },
		Accounts: func(context.Context) (out []apple.Account, err error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			for id := range r.accounts {
				out = append(out, apple.Account{ID: id, Name: "Fastmail"})
			}
			return out, r.accountsErr
		},
		OfAccount: func(_ context.Context, id string, _ time.Time) ([]appevents.Appointment, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.accounts[id], nil
		},
		Approvals: r,
		Engine:    r,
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

// AskBare and the next four are what the engine does for the service. The calls
// of these tests name their turn themselves.
func (r *rig) AskBare(_ context.Context, _, system, prompt string, _ runtime.UseSource) (string, error) {
	r.mu.Lock()
	r.asked = append(r.asked, prompt)
	fn := r.answer
	r.mu.Unlock()
	return fn(system, prompt)
}

func (r *rig) TellLater(_ context.Context, _, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.told = append(r.told, text)
}

func (r *rig) TurnOf(_ context.Context, call tools.Call) string { return call.TurnID }

func (r *rig) TurnInfo(context.Context, string, string, string) approvals.TurnInfo {
	return approvals.TurnInfo{UserSaid: r.user}
}

func (r *rig) Readers(_ context.Context, call tools.Call) ([]string, error) {
	return append([]string{call.BotID}, r.readers...), nil
}

func (r *rig) MarkOutside(_ context.Context, src outside.Source) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.marks = append(r.marks, src)
}

// Check answers the questions that go to the user.
func (r *rig) Check(_ context.Context, req approvals.Request) approvals.Decision {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, req)
	return approvals.Decision{Allowed: r.allow}
}

func (r *rig) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.s.Run(ctx); close(done) }()
	r.until("the service runs", func() bool { return r.s.runCtx() != nil && r.s.runCtx().Err() == nil })
	r.stop = func() { cancel(); <-done }
}

// logged counts the lines of the log that name a full disk.
type logged struct{ atomic.Int64 }

func (l *logged) Write(line []byte) (int, error) {
	if bytes.Contains(line, []byte("the disk is full")) {
		l.Add(1)
	}
	return len(line), nil
}

// failWrites lets every write to a meeting fail, as on a full disk, until the
// returned function is called.
func (r *rig) failWrites() (heal func()) {
	r.t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(r.s.DataDir, "acorn.db")+"?_pragma=busy_timeout(20000)")
	if err != nil {
		r.t.Fatal(err)
	}
	run := func(q string) {
		if _, err := db.Exec(q); err != nil {
			r.t.Error(err)
		}
	}
	run(`CREATE TRIGGER full BEFORE UPDATE ON meetings BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`)
	run(`CREATE TRIGGER full_new BEFORE INSERT ON meetings BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`)
	return func() { run(`DROP TRIGGER full`); run(`DROP TRIGGER full_new`); db.Close() }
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

func (r *rig) reach(id string, state domain.MeetingState) domain.Meeting {
	r.t.Helper()
	r.until(string(state), func() bool { return r.meeting(id).State == state })
	return r.meeting(id)
}

func (r *rig) text(id string) string {
	segs, _, _, err := r.st.Segments(context.Background(), id, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	m := r.meeting(id)
	return plainTurns(turnsOf(segs, func(id string) string { return speakerName(m, id) }))
}

const meet = "https://meet.google.com/abc-defg-hij"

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

// front puts a proxy before the fake Attendee that a test can hook.
func front(t *testing.T, r *rig, hook func(w http.ResponseWriter, q *http.Request, next http.Handler)) {
	u, _ := url.Parse(r.at.URL)
	p := httputil.NewSingleHostReverseProxy(u)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { hook(w, q, p) }))
	t.Cleanup(srv.Close)
	f := filepath.Join(r.s.DataDir, stack.Folder, "connection.json")
	_ = os.WriteFile(f, domain.MustJSON(stack.Connection{URL: srv.URL, Key: "key", CallbackKey: "cb", Ready: true}), 0o600)
	_ = os.Chtimes(f, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
}

func (r *rig) join() string {
	return r.call("POST", "/api/meetings", map[string]any{"url": meet}, 201)["id"].(string)
}

func (r *rig) live() string {
	id := r.join()
	r.at.set("joined_recording", "joined_meeting")
	r.reach(id, domain.MeetingLive)
	return id
}

// open counts the meetings that are planned or run. Join makes one before it
// returns, so nothing has to be waited for.
func (r *rig) open() int {
	r.t.Helper()
	list, err := r.st.Meetings(context.Background(), store.MeetingFilter{Phase: store.OpenMeetings})
	if err != nil {
		r.t.Fatal(err)
	}
	return len(list)
}

func (r *rig) down(on bool) { r.at.mu.Lock(); r.at.down = on; r.at.mu.Unlock() }

func (r *rig) left() int { r.at.mu.Lock(); defer r.at.mu.Unlock(); return r.at.left }

func (r *rig) deleted() int { r.at.mu.Lock(); defer r.at.mu.Unlock(); return r.at.deleted }

func (r *rig) nothingLeft() {
	r.t.Helper()
	r.until("nothing is left at the joiner", func() bool { return r.leftovers() == 0 })
}

func (r *rig) leftovers() int {
	r.t.Helper()
	list, err := leftoversOf(context.Background(), r.st)
	if err != nil {
		r.t.Fatal(err)
	}
	return len(list)
}
