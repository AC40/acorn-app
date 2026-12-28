package meetings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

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
	put("mix", []byte("bcdef"), 1, 6, 200)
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
	if m.Notes.Actions[0].Owner != "Anna" || m.DurationMs != 60000 || m.App != "Slack" || m.CardItemID == "" {
		t.Fatalf("%+v", m)
	}
	r.call("POST", "/api/meetings/"+id+"/finish", finish, 200)
	if r.meeting(id).State != domain.MeetingDone {
		t.Fatal("it began again")
	}
}

func TestLinesOfADeviceAreCheckedFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.call("POST", "/api/meetings/recordings", map[string]any{"source": "mac", "clientId": "client-0103"}, 201)["id"].(string)
	good := map[string]any{"key": "1", "speaker": "me", "text": "Hello", "final": true}
	for _, bad := range []map[string]any{{"speaker": "me", "text": "no key"}, {"key": "2", "speaker": "mine", "text": "who?"}} {
		r.call("POST", "/api/meetings/"+id+"/segments", map[string]any{"segments": []any{good, bad}}, 400)
	}
	if m := r.meeting(id); len(m.Speakers) != 0 || m.Transcript.Segments != 0 {
		raw, _ := json.Marshal(m)
		t.Fatal(string(raw))
	}
}

func TestAStartRemovesPartialDownloadsAndKeepsFoldersWithoutAMeeting(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stop()
	audio, part := filepath.Join(r.s.Dir("restored"), "mix.mp3"), filepath.Join(r.s.Dir("restored"), "mix.part")
	if err := os.MkdirAll(r.s.Dir("restored"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{audio, part} {
		if err := os.WriteFile(f, []byte("sound"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.start()
	r.until("the partial download is gone", func() bool { _, err := os.Stat(part); return os.IsNotExist(err) })
	r.stop()
	if _, err := os.Stat(audio); err != nil {
		t.Fatal("the audio of an unknown meeting is gone:", err)
	}
}

func TestAStartKeepsTheDownloadThatItBegins(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.live()
	r.stop()
	kept := make(chan bool, 10)
	front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		if strings.HasSuffix(q.URL.Path, "/recording") {
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "http://" + q.Host + "/file", "start_timestamp_ms": time.Now().UnixMilli()})
			return
		}
		if q.URL.Path == "/file" {
			time.Sleep(300 * time.Millisecond)
			_, err := os.Stat(filepath.Join(r.s.Dir(id), "mix.part"))
			kept <- err == nil
		}
		next.ServeHTTP(w, q)
	})
	r.at.mu.Lock()
	r.at.audio = []byte("sound")
	r.at.mu.Unlock()
	r.at.set("ended", "meeting_ended")
	r.start()
	if !<-kept {
		t.Fatal("the start removed the file of a running download")
	}
	r.reach(id, domain.MeetingDone)
}
