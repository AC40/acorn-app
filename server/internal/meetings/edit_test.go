package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
)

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

func TestABotThatIsGoneIsNamedAsTheReason(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0102", said("eng", "speaker_0|0|Hello you"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	for path, in := range map[string]map[string]any{
		"PATCH /api/meetings/" + id:           {"botId": "gone"},
		"POST /api/meetings/" + id + "/notes": {"botId": "gone"},
	} {
		var method, url string
		fmt.Sscan(path, &method, &url)
		if e := r.call(method, url, in, 404)["error"].(map[string]any); e["code"] != "bot_not_found" {
			t.Error(path, e)
		}
	}
	if e := r.call("PATCH", "/api/meetings/"+id+"/segments/gone", map[string]any{"text": "x"}, 404)["error"].(map[string]any); e["code"] != "line_not_found" {
		t.Error(e)
	}
}

func TestANameHasNoLineBreak(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0310", said("eng", "speaker_0|0|Hello"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	path := "/api/meetings/" + id + "/speakers/" + r.meeting(id).Speakers[0].ID
	r.call("PATCH", path, map[string]any{"name": "Dr: Berg\nMunich"}, 200)
	if got := r.text(id); got != "[0:00] Dr: Berg Munich: Hello" {
		t.Fatal(got)
	}
	_, _, md, err := r.s.Export(context.Background(), id, "md")
	if err != nil || !strings.Contains(string(md), "**[0:00] Dr: Berg Munich:** Hello") {
		t.Fatal(err, string(md))
	}
	r.call("PATCH", path, map[string]any{"name": "Anna", "mergeInto": "s9"}, 400)
	r.call("PATCH", path, map[string]any{"mergeInto": "s9"}, 404)
}

// Meetings that version 0.3.0 stored have speakers without a kind.
func TestSpeakersOfOlderMeetings(t *testing.T) {
	t.Parallel()
	for label, want := range map[string]string{"speaker_3": domain.SpeakerVoice, "me": domain.SpeakerMe, "others": domain.SpeakerOthers, "Anna": domain.SpeakerPerson} {
		if got := kindOf(domain.MeetingSpeaker{Label: label}); got != want {
			t.Errorf("%s: %s", label, got)
		}
	}
	rec := store.MeetingRecord{Meeting: domain.Meeting{Speakers: []domain.MeetingSpeaker{{ID: "s1", Name: "Clara", Label: "speaker_0"}}}}
	if sp := speakerFor(&rec, domain.SpeakerVoice, "speaker_0", nil); sp.ID != "s1" || len(rec.Speakers) != 1 {
		t.Fatalf("%+v", rec.Speakers)
	}
}

func TestSpeakersArePutTogetherInAChain(t *testing.T) {
	t.Parallel()
	rec := store.MeetingRecord{}
	for _, n := range []string{"Anna", "Anna 2", "Anna 3"} {
		speakerFor(&rec, domain.SpeakerPerson, n, nil)
	}
	merge(&rec, "s2", "s3")
	merge(&rec, "s3", "s1")
	for _, n := range []string{"Anna", "Anna 2", "Anna 3"} {
		if sp := speakerFor(&rec, domain.SpeakerPerson, n, nil); sp.ID != "s1" {
			t.Errorf("%s: %+v", n, sp)
		}
	}
	if len(rec.Speakers) != 1 {
		t.Fatalf("%+v", rec.Speakers)
	}
}
