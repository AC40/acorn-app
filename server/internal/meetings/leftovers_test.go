package meetings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/meetings/stack"
	"acorn/internal/tools"
)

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

func (r *rig) down(on bool) { r.at.mu.Lock(); r.at.down = on; r.at.mu.Unlock() }

func (r *rig) left() int    { r.at.mu.Lock(); defer r.at.mu.Unlock(); return r.at.left }
func (r *rig) deleted() int { r.at.mu.Lock(); defer r.at.mu.Unlock(); return r.at.deleted }

func (r *rig) nothingLeft() {
	r.t.Helper()
	r.until("nothing is left at the joiner", func() bool { return len(leftoversOf(context.Background(), r.st)) == 0 })
}

func TestACancelWhileTheBotIsBeingMade(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"leave", "delete"} {
		r := newRig(t)
		got, goOn := make(chan struct{}), make(chan struct{})
		front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
			if q.Method == "POST" && q.URL.Path == "/api/v1/bots" {
				close(got)
				<-goOn
			}
			next.ServeHTTP(w, q)
		})
		id := r.join()
		<-got
		if how == "leave" {
			if m := r.call("POST", "/api/meetings/"+id+"/leave", nil, 200); m["state"] != "cancelled" {
				t.Fatal(m)
			}
		} else {
			r.call("DELETE", "/api/meetings/"+id, nil, 204)
		}
		close(goOn)
		r.until("the bot is told to leave", func() bool { return r.left() > 0 })
		r.at.set("ended", "left_meeting")
		r.until("its data is deleted", func() bool { return r.deleted() > 0 })
	}
}

func TestALostAnswerSendsNoSecondBot(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	keys := map[string]bool{}
	asked := 0
	front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		switch {
		case q.Method == "POST" && q.URL.Path == "/api/v1/bots":
			var in map[string]any
			_ = json.NewDecoder(q.Body).Decode(&in)
			k := in["deduplication_key"].(string)
			asked++
			if !keys[k] {
				keys[k] = true
				w.WriteHeader(502) // it is made, but the answer gets lost
				return
			}
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"non_field_errors":["Deduplication key already in use. A bot in a non-terminal state with this deduplication key already exists."]}`))
		case q.Method == "GET" && q.URL.Path == "/api/v1/bots":
			if !keys[q.URL.Query().Get("deduplication_key")] {
				t.Error("asked for another key")
			}
			_, _ = w.Write([]byte(`{"next":null,"results":[{"id":"bot_1","state":"joining"}]}`))
		default:
			next.ServeHTTP(w, q)
		}
	})
	id := r.live()
	if rec, _ := r.st.Meeting(context.Background(), id); rec.Work.JoinerID != "bot_1" || len(keys) != 1 || asked != 2 {
		t.Fatalf("%+v keys=%v asked=%d", rec.Work, keys, asked)
	}
}

func TestTryAgainWhileTheCallGoesOn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.join()
	r.at.say("Anna", time.Now().Add(time.Second), "We are still talking")
	r.at.set("joined_recording", "joined_meeting")
	r.reach(id, domain.MeetingLive)
	r.until("a line", func() bool { return r.meeting(id).Transcript.Segments > 0 })
	base := time.Now()
	r.down(true)
	r.stop()
	r.s.Now = func() time.Time { return base.Add(31 * time.Minute) }
	r.start()
	r.reach(id, domain.MeetingFailed)
	r.down(false)
	r.stop()
	r.s.Now = func() time.Time { return base.Add(53 * time.Minute) }
	r.start()
	if err := r.s.Disconnect(context.Background()); err == nil {
		t.Fatal("the joiner was given up with the only copy of a recording")
	}
	r.call("POST", "/api/meetings/"+id+"/retry", nil, 200)
	r.reach(id, domain.MeetingLive)
	if r.deleted() != 0 {
		t.Fatal("the data of a running call was deleted")
	}
	r.at.mu.Lock()
	r.at.audio = []byte("mp3 mp3")
	r.at.mu.Unlock()
	r.at.set("ended", "meeting_ended")
	if m := r.reach(id, domain.MeetingDone); m.Audio == nil || m.Problem != nil {
		t.Fatalf("%+v", m)
	}
	r.nothingLeft()
}

func TestACallWithoutARecordingSaysSo(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.join()
	r.at.say("Anna", time.Now().Add(time.Second), "Hello")
	r.at.set("joined_recording", "joined_meeting")
	r.reach(id, domain.MeetingLive)
	r.until("a line", func() bool { return r.meeting(id).Transcript.Segments > 0 })
	r.at.set("ended", "meeting_ended")
	if m := r.reach(id, domain.MeetingDone); m.Problem == nil || m.Problem.Code != "no_audio" {
		t.Fatalf("%+v", m)
	}
}

func TestADeletedCallIsLeftAndCanComeBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.live()
	r.down(true)
	r.call("DELETE", "/api/meetings/"+id, nil, 204)
	if len(leftoversOf(context.Background(), r.st)) != 1 || !r.s.busy(context.Background()) {
		t.Fatal("the bot is forgotten")
	}
	r.stop() // a restart does not lose it
	r.down(false)
	r.start()
	r.until("the bot is told to leave", func() bool { return r.left() > 0 })
	r.at.mu.Lock()
	r.at.audio = []byte("sound")
	r.at.mu.Unlock()
	r.at.say("Anna", time.Now(), "The last word")
	r.at.set("ended", "left_meeting")
	r.nothingLeft()
	if r.deleted() == 0 {
		t.Fatal("not deleted at the joiner")
	}
	if _, err := r.s.Get(context.Background(), id); err == nil {
		t.Fatal("it is not deleted here")
	}
	if err := r.st.Unmark(context.Background(), domain.DeletedMeeting, id); err != nil {
		t.Fatal(err)
	}
	r.s.Restored(context.Background(), id)
	m := r.reach(id, domain.MeetingDone)
	if m.Audio == nil || !strings.Contains(r.text(id), "The last word") {
		t.Fatalf("%+v", m)
	}
}

func TestADeletedCallThatComesBackAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.live()
	r.call("DELETE", "/api/meetings/"+id, nil, 204)
	if err := r.st.Unmark(context.Background(), domain.DeletedMeeting, id); err != nil {
		t.Fatal(err)
	}
	r.s.Restored(context.Background(), id)
	r.at.mu.Lock()
	r.at.audio = []byte("sound")
	r.at.mu.Unlock()
	r.at.set("ended", "left_meeting")
	if m := r.reach(id, domain.MeetingDone); m.Audio == nil {
		t.Fatalf("%+v", m)
	}
	r.nothingLeft()
}

func TestOnlyTheUsersOwnLinkNeedsNoQuestion(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for said, want := range map[string]bool{"summarise this web page please": false, "join abc-defg-hij": true, "go to " + meet: true} {
		r.user = []string{said}
		for _, u := range []string{meet, meet + "/", meet + "?a=/"} {
			l, ok := FindLink(u)
			got := r.s.userGave(context.Background(), tools.Call{BotID: r.bot.ID}, l)
			if !ok || got != want && !(said == "go to "+meet && u != meet) {
				t.Errorf("%q, %s: %v", said, u, got)
			}
		}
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

func TestALineWithABreakInIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	rec := r.s.newRecord(r.bot.ID, "x", domain.MeetingMac)
	rec.State = domain.MeetingDone
	rec.Speakers = []domain.MeetingSpeaker{{ID: "s1", Name: "A"}}
	if _, err := r.s.create(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.PutSegments(context.Background(), rec.ID, []domain.MeetingSegment{
		{Key: "a", SpeakerID: "s1", StartMs: 0, EndMs: 1, Text: strings.Repeat("word ", 9000) + "\nsecond line", Final: true},
		{Key: "b", SpeakerID: "s1", StartMs: 90_000, EndMs: 90_001, Text: "later", Final: true}}, false); err != nil {
		t.Fatal(err)
	}
	res, err := r.s.toolRead(context.Background(), tools.Call{BotID: r.bot.ID}, struct{ ID, Part, From, To, Cursor string }{ID: rec.ID, Part: "transcript"})
	if err != nil || !strings.Contains(res.Content[0].Text, "next: 1:30") {
		t.Fatal(err, res)
	}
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

func TestOldWorkGoesOnAfterARestart(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stop()
	ctx := context.Background()
	rec := r.s.newRecord(r.bot.ID, "old", domain.MeetingMac)
	rec.State, rec.Notes.State = domain.MeetingDone, domain.PartWriting
	rec.CreatedAt = time.Now().Add(-1000 * time.Hour)
	if err := r.st.CreateMeeting(ctx, rec); err != nil {
		t.Fatal(err)
	}
	for range 60 {
		x := r.s.newRecord(r.bot.ID, "new", domain.MeetingMac)
		x.State = domain.MeetingDone
		if err := r.st.CreateMeeting(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	r.start()
	r.until("the notes", func() bool { return r.meeting(rec.ID).Notes.State == domain.PartReady })
}

func TestInUse(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	rec := r.s.newRecord(r.bot.ID, "x", domain.MeetingBot)
	at := time.Now()
	rec.State, rec.StartedAt, rec.EndedAt, rec.Work.JoinerID, rec.Problem = domain.MeetingFailed, &at, &at, "bot_1", problem("no_audio", "x", "", true)
	if err := r.st.CreateMeeting(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if calls, unsaved, err := InUse(ctx, r.st); calls != 0 || unsaved != 1 || err != nil {
		t.Fatal(calls, unsaved, err)
	}
	if err := r.s.Disconnect(ctx); err == nil {
		t.Fatal("the only copy of a recording was removed")
	}
	// Deleted by the user, and gone at the joiner: nothing is in the way.
	r.at.set("ended", "meeting_ended")
	r.call("DELETE", "/api/meetings/"+rec.ID, nil, 204)
	r.nothingLeft()
	if err := r.s.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
}
