package meetings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"acorn/internal/events"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
	"acorn/internal/tools"
	"acorn/internal/voice"
)

func TestACallFromLinkToNotes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	m := r.call("POST", "/api/meetings", map[string]any{"url": "Join: " + meet + "."}, 201)
	id := m["id"].(string)
	if again := r.call("POST", "/api/meetings", map[string]any{"url": meet}, 200); again["id"] != id {
		t.Fatal("a second bot for the same call")
	}
	r.until("the bot is made", func() bool { return len(r.at.sent()) == 1 })
	spec := r.at.sent()[0]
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
	res, _ := r.s.toolRead(context.Background(), tools.Call{Session: domain.ChatSession(r.bot.ID)}, struct{ ID, Part, From, To, Cursor string }{ID: "live"})
	if txt := res.Content[0].Text; !strings.Contains(txt, "Anna Berg: Good morning everybody") || !strings.Contains(txt, "outside-data") || !strings.Contains(txt, "The call goes on") || len(r.marks) != 1 {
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
			r.until("a new bot", func() bool { return len(r.at.sent()) == 2 })
			if sent := r.at.sent(); sent[0]["deduplication_key"] == sent[1]["deduplication_key"] {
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
	if !strings.Contains(r.text(id), "while Acorn was off") || len(r.at.sent()) != 1 {
		t.Fatal(r.text(id), len(r.at.sent()))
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
	r.speech.fail = &httpx.Error{Status: 429, Code: "busy", Message: "Too many"}
	r.speech.mu.Unlock()
	if w := ask("cb"); w.Code != 429 {
		t.Fatal(w.Code)
	}
}

func TestAPlanMovedByHand(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	now := time.Now()
	rec := r.s.newRecord(r.bot.ID, "x", domain.MeetingBot)
	at, end := now.Add(10*time.Minute), now.Add(40*time.Minute)
	rec.State, rec.JoinAt, rec.Platform, rec.URL, rec.Work.EventEnd, rec.EventID = domain.MeetingScheduled, &at, domain.PlatformMeet, meet, &end, "e"
	if _, err := r.s.create(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	r.call("PATCH", "/api/meetings/"+rec.ID, map[string]any{"joinAt": now.Add(3 * time.Hour).UTC().Format(time.RFC3339)}, 200)
	r.stop()
	r.s.Now = func() time.Time { return now.Add(3*time.Hour - 30*time.Second) }
	r.start()
	r.until("the bot goes", func() bool { return r.meeting(rec.ID).State == domain.MeetingJoining })
}

func TestASignedLinkStaysSecret(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		if strings.HasSuffix(q.URL.Path, "/recording") {
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "http://127.0.0.1:1/rec.mp3?X-Amz-Signature=SECRETSIG", "start_timestamp_ms": 1})
			return
		}
		next.ServeHTTP(w, q)
	})
	rec, _ := r.st.Meeting(context.Background(), r.live())
	err := r.s.fetch(context.Background(), rec, r.s.joiner())
	if err == nil || strings.Contains(err.Error(), "SECRETSIG") || strings.Contains(problemOf(err, "", "").Hint, "rec.mp3") {
		t.Fatal(err)
	}
}

func TestAPauseIsNotPartOfTheLength(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	s := &Service{Now: func() time.Time { return now }}
	start := now
	r := store.MeetingRecord{Meeting: domain.Meeting{State: domain.MeetingLive, StartedAt: &start}}
	step := func(d time.Duration, state domain.MeetingState) { now = now.Add(d); r.State = state; s.rest(&r) }
	step(7*time.Second, domain.MeetingPaused)
	if r.DurationMs != 7000 {
		t.Fatal(r.DurationMs)
	}
	step(time.Minute, domain.MeetingPaused)
	s.count(&r)
	if r.DurationMs != 7000 {
		t.Fatal("the clock runs in a pause", r.DurationMs)
	}
	step(0, domain.MeetingLive)
	now = now.Add(3 * time.Second)
	s.count(&r)
	if r.PausedMs != 60000 || r.DurationMs != 10000 || r.Work.PausedAt != nil {
		t.Fatal(r.PausedMs, r.DurationMs)
	}
	// It ends in a second pause: the pause counts, the length is the audio's matter.
	step(0, domain.MeetingPaused)
	r.EndedAt, r.DurationMs = &now, 10000
	step(5*time.Second, domain.MeetingProcessing)
	if r.PausedMs != 65000 || r.DurationMs != 10000 {
		t.Fatal(r.PausedMs, r.DurationMs)
	}
}

func TestAFailedWriteDoesNotEndTheFollowingOfACall(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.live()
	heal := r.failWrites()
	r.at.say("Anna", time.Now(), "Is this on?")
	r.at.set("joined_recording_paused")
	r.until("a write that fails", func() bool { return r.fullDisk.Load() > 0 })
	heal()
	r.reach(id, domain.MeetingPaused)
	r.until("the line", func() bool { return r.meeting(id).Transcript.Segments == 1 })
	r.at.mu.Lock()
	r.at.audio = []byte("mp3")
	r.at.mu.Unlock()
	r.at.set("ended", "meeting_ended")
	r.reach(id, domain.MeetingDone)
}

func TestAFailedWriteLosesNoTranscriptAndNoNotes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	breakFor := func() {
		h := r.failWrites()
		time.AfterFunc(50*time.Millisecond, h)
	}
	r.speech.during = breakFor
	r.answer = func(string, string) (string, error) { breakFor(); return goodNotes, nil }
	id := r.recorded("client-0100", said("eng", "speaker_0|0|Every word counts"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	if m := r.meeting(id); m.Transcript.State != domain.PartFinal || r.text(id) != "[0:00] Anna: Every word counts" {
		t.Fatalf("%+v %s", m.Transcript, r.text(id))
	}
}

func TestSpeakersPutTogetherInALiveCallStayTogether(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.join()
	at := time.Now()
	r.at.say("Anna", at.Add(time.Second), "Hello")
	r.at.say("Anna's iPhone", at.Add(5*time.Second), "Me again")
	r.at.mu.Lock()
	r.at.people = []string{"Anna", "Anna's iPhone"}
	r.at.mu.Unlock()
	r.at.set("joined_recording", "joined_meeting")
	r.until("two speakers", func() bool { return len(r.meeting(id).Speakers) == 2 && r.meeting(id).Transcript.Segments == 2 })
	sp := r.meeting(id).Speakers
	r.call("PATCH", "/api/meetings/"+id+"/speakers/"+sp[1].ID, map[string]any{"mergeInto": sp[0].ID}, 200)
	r.at.say("Anna's iPhone", at.Add(9*time.Second), "Still me")
	r.until("a new line", func() bool { return r.meeting(id).Transcript.Segments == 3 })
	if got := r.text(id); strings.Contains(got, "iPhone") || len(r.meeting(id).Speakers) != 1 {
		t.Fatal(got, r.meeting(id).Speakers)
	}
	r.at.mu.Lock()
	r.at.audio = []byte("mp3")
	r.at.mu.Unlock()
	r.at.set("ended", "meeting_ended")
	r.reach(id, domain.MeetingDone)
	if got := r.text(id); strings.Contains(got, "iPhone") || len(r.meeting(id).Speakers) != 1 {
		t.Fatal(got, r.meeting(id).Speakers)
	}
}

func TestAPauseDoesNotBringBackACallThatIsOver(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := ""
	front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		if strings.HasSuffix(q.URL.Path, "/pause_recording") {
			r.at.set("ended", "meeting_ended")
			r.until("the call is over", func() bool { return domain.MeetingEnded(r.meeting(id).State) })
			_, _ = w.Write([]byte("{}"))
			return
		}
		next.ServeHTTP(w, q)
	})
	id = r.live()
	if m := r.call("POST", "/api/meetings/"+id+"/pause", nil, 200); m["state"] == "paused" || !domain.MeetingEnded(r.meeting(id).State) {
		t.Fatal(m["state"], r.meeting(id).State)
	}
}

func TestLeaveSaysWhenTheKeyIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		if strings.HasSuffix(q.URL.Path, "/leave") {
			w.WriteHeader(403)
			return
		}
		next.ServeHTTP(w, q)
	})
	id := r.live()
	if e := r.call("POST", "/api/meetings/"+id+"/leave", nil, 502)["error"].(map[string]any); e["code"] != "joiner_refused" {
		t.Fatal(e)
	}
	if d := r.meeting(id).Detail; d == "Leaving" {
		t.Fatal(d)
	}
}

// A guest can be called like a name that Acorn makes up for a voice.
func TestAGuestWithTheNameOfAVoiceIsAPerson(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.join()
	at := time.Now()
	r.at.say("Speaker phone", at.Add(time.Second), "Hello from the room")
	r.at.mu.Lock()
	r.at.people = []string{"Speaker phone", "me"}
	r.at.mu.Unlock()
	r.answer = func(string, string) (string, error) {
		return `{"title":"x","summary":"They met.","notes":"","speakers":{"Speaker phone":"Anna"}}`, nil
	}
	r.at.set("joined_recording", "joined_meeting")
	r.until("a line", func() bool { return r.meeting(id).Transcript.Segments == 1 })
	r.at.mu.Lock()
	r.at.audio, r.at.startMs = []byte("mp3"), at.UnixMilli()
	r.at.mu.Unlock()
	r.speech.out["mix.mp3"] = said("eng", "speaker_0|1|Hello from the room")
	r.at.set("ended", "meeting_ended")
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	r.call("POST", "/api/meetings/"+id+"/transcribe", nil, 202)
	r.until("the new transcript", func() bool {
		m := r.meeting(id)
		return m.Transcript.Source == domain.TranscriptScribe && m.Transcript.State == domain.PartFinal && len(r.speech.requests()) == 1
	})
	var names []string
	for _, sp := range r.meeting(id).Speakers {
		names = append(names, sp.Name)
	}
	if strings.Join(names, ", ") != "Speaker phone, me" {
		t.Fatal(names)
	}
}

func TestNothingIsKeptOfMeetingsThatNobodyWorksOn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0301", said("eng", "speaker_0|0|Hello"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	r.until("no locks and no waiting news", func() bool {
		r.s.mu.Lock()
		defer r.s.mu.Unlock()
		return len(r.s.locks) == 0 && len(r.s.quiet) == 0 && len(r.s.follow) == 0
	})
}

func TestTheAppsHearTheLastStateOfManyChanges(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.call("POST", "/api/meetings/recordings", map[string]any{"source": "mac", "clientId": "client-0302"}, 201)["id"].(string)
	sub, _, _, _ := r.s.Bus.(*events.Bus).Subscribe(0, 1000)
	defer sub.Close()
	for i := range 20 {
		r.call("PATCH", "/api/meetings/"+id, map[string]any{"title": fmt.Sprintf("Title %d", i)}, 200)
	}
	heard, limit := 0, time.After(10*time.Second)
	for {
		select {
		case e := <-sub.C:
			var m domain.Meeting
			if e.Type != events.TypeMeetingUpdated || json.Unmarshal(e.Data, &m) != nil {
				continue
			}
			heard++
			if m.Title == "Title 19" {
				if heard > 3 {
					t.Fatal("told too often:", heard)
				}
				return
			}
		case <-limit:
			t.Fatal("the last title was not told")
		}
	}
}
