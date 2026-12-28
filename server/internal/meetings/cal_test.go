package meetings

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
)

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

func calWeb(t *testing.T, r *rig, answer func(w http.ResponseWriter, q *http.Request) bool) {
	end := time.Now().Add(-20 * time.Minute).UTC()
	var web *httptest.Server
	web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if answer(w, q) {
			return
		}
		switch q.URL.Path {
		case "/v2/me":
			fmt.Fprint(w, `{"data":{}}`)
		case "/v2/bookings":
			fmt.Fprintf(w, `{"data":[{"uid":"b1","title":"Intro","status":"accepted","start":%q,"end":%q,"location":"https://app.cal.com/video/b1"}]}`, end.Add(-time.Hour).Format(time.RFC3339), end.Format(time.RFC3339))
		case "/v2/bookings/b1/recordings":
			fmt.Fprintf(w, `{"data":[{"id":"r1","status":"finished","duration":60,"downloadLink":%q}]}`, web.URL+"/file.mp4")
		case "/v2/bookings/b1/transcripts":
			fmt.Fprintf(w, `{"data":[%q]}`, web.URL+"/file.vtt")
		case "/file.mp4":
			fmt.Fprint(w, "not a real video")
		case "/file.vtt":
			fmt.Fprint(w, "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<v Anna>Hello</v>\n")
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(web.Close)
	r.call("PUT", "/api/meetings/cal", map[string]any{"apiKey": "k", "url": web.URL}, 200)
}

func (r *rig) onlyMeeting() string {
	r.t.Helper()
	id := ""
	r.until("a meeting", func() bool {
		if l := r.call("GET", "/api/meetings", nil, 200)["meetings"].([]any); len(l) == 1 {
			id = l[0].(map[string]any)["id"].(string)
		}
		return id != ""
	})
	return id
}

func TestTheTranscriptOfCalComWithoutAKey(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.speech.ready = false
	var broken atomic.Bool
	broken.Store(true)
	calWeb(t, r, func(w http.ResponseWriter, q *http.Request) bool {
		if broken.Load() && q.URL.Path == "/file.vtt" {
			w.WriteHeader(500)
			return true
		}
		return false
	})
	id := r.onlyMeeting()
	if m := r.reach(id, domain.MeetingDone); m.Transcript.Problem == nil || m.Transcript.Problem.Code != "cal_transcript" {
		t.Fatalf("the reason is another one: %+v", m.Transcript.Problem)
	}
	broken.Store(false)
	r.call("POST", "/api/meetings/"+id+"/retry", nil, 200)
	r.until("the transcript", func() bool { return r.meeting(id).Transcript.State == domain.PartFinal })
	if m := r.meeting(id); r.text(id) != "[0:01] Anna: Hello" || m.Transcript.Source != domain.TranscriptCal || m.Transcript.Problem != nil {
		t.Fatalf("%s %+v", r.text(id), m.Transcript)
	}
}

func TestACallOfCalComThatIsPurgedWhileItLoads(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	asked, goOn := make(chan struct{}), make(chan struct{})
	calWeb(t, r, func(_ http.ResponseWriter, q *http.Request) bool {
		if q.URL.Path == "/file.mp4" {
			close(asked)
			<-goOn
		}
		return false
	})
	<-asked
	id := r.onlyMeeting()
	if _, err := os.Stat(r.s.Dir(id)); err != nil {
		t.Fatal(err)
	}
	if err := r.st.DeleteMeeting(context.Background(), id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := r.st.PurgeMeetingRows(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	close(goOn)
	r.until("no audio of a meeting that is gone", func() bool {
		_, err := os.Stat(r.s.Dir(id))
		return os.IsNotExist(err)
	})
}

func TestCalComWaitsForTheFirstBot(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	if err := r.st.DeleteBot(ctx, r.bot.ID, time.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	calWeb(t, r, func(http.ResponseWriter, *http.Request) bool { return false })
	r.s.importCal(ctx)
	if seen, _ := r.st.Setting(ctx, keyCalSeen); seen != "" {
		t.Fatal("the calls count as seen:", seen)
	}
	makeBot(t, r.st, "Bea")
	r.s.importCal(ctx)
	r.onlyMeeting()
}

func TestTheSignedLinkOfATranscriptStaysSecret(t *testing.T) {
	t.Parallel()
	refuses := httptest.NewServer(http.NotFoundHandler())
	defer refuses.Close()
	for _, base := range []string{"http://127.0.0.1:1", refuses.URL, "http://bad host", ":"} {
		_, err := readSigned(t.Context(), base+"/call.vtt?X-Amz-Signature=SECRETSIG")
		if err == nil || strings.Contains(err.Error(), "SECRETSIG") || strings.Contains(err.Error(), "call.vtt") {
			t.Errorf("%s: %v", base, err)
		}
	}
}
