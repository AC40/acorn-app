package meetings

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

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
	if r.leftovers() != 1 || !r.s.busy(context.Background()) {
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
