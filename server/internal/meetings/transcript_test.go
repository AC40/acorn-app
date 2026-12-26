package meetings

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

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
	if _, ok := r.at.sent()[0]["transcription_settings"].(map[string]any)["meeting_closed_captions"]; !ok {
		t.Fatal(r.at.sent()[0])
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

	// A line that the user has put right is still there after a new transcript,
	// also when that one cuts the lines at other places.
	segs, _, _, _ := r.st.Segments(context.Background(), id, 0)
	r.call("PATCH", "/api/meetings/"+id+"/segments/"+segs[0].ID, map[string]any{"text": "Hello, Everybody!"}, 200)
	r.speech.mu.Lock()
	r.speech.out["mix.mp3"] = said("deu", "speaker_1|1.1|Hello everybody", "speaker_0|8|Hi dear Anna")
	r.speech.mu.Unlock()
	r.call("POST", "/api/meetings/"+id+"/transcribe", nil, 202)
	r.until("the new transcript", func() bool { return strings.Contains(r.text(id), "dear") })
	if got := r.text(id); got != "[0:01] Anna: Hello, Everybody!\n[0:08] Ben: Hi dear Anna" {
		t.Fatal(got)
	}
}

func TestWhenElevenLabsFails(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.speech.fail = &httpx.Error{Status: 402, Code: "voice_no_credits", Message: "Your ElevenLabs credits are used up.", Hint: "Add some."}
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

func TestWhatTheUserSaysWhileTheTranscriptIsWrittenStays(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0101", said("eng", "speaker_0|0|Good morning to you", "speaker_1|5|Good morning too"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	sp := r.meeting(id).Speakers
	r.speech.mu.Lock()
	r.speech.during = func() {
		r.call("PATCH", "/api/meetings/"+id+"/speakers/"+sp[1].ID, map[string]any{"name": "Clara", "isMe": true}, 200)
	}
	r.speech.mu.Unlock()
	r.call("POST", "/api/meetings/"+id+"/transcribe", nil, 202)
	r.until("a second transcript", func() bool {
		return len(r.speech.requests()) == 2 && r.meeting(id).Transcript.State == domain.PartFinal
	})
	m := r.meeting(id)
	if len(m.Speakers) != 2 || m.Speakers[1].Name != "Clara" || !m.Speakers[1].IsMe || r.text(id) != "[0:00] Anna: Good morning to you\n[0:05] Clara: Good morning too" {
		t.Fatalf("%+v\n%s", m.Speakers, r.text(id))
	}
}

// frame is the head of an mp3 frame and zeros up to n bytes.
func frame(n int, head ...byte) []byte { return append(head, make([]byte, n-len(head))...) }

func TestTheLengthOfAnMP3(t *testing.T) {
	t.Parallel()
	xing := frame(4000, 0xff, 0xfb, 0x90, 0x00) // 128 kbit/s, 44.1 kHz, stereo
	copy(xing[36:], "Xing\x00\x00\x00\x01\x00\x00\x03\xe8")
	tagged := append([]byte("ID3\x04\x00\x00\x00\x00\x01\x00"), make([]byte, 128)...)
	for name, c := range map[string]struct {
		data []byte
		want int64
	}{
		"constant rate":     {frame(16000, 0xff, 0xfb, 0x90, 0x00), 1000},
		"a tag before it":   {append(tagged, frame(16000, 0xff, 0xfb, 0x90, 0x00)...), 1000},
		"frames are given":  {xing, 1000 * 1152 * 1000 / 44100},
		"MPEG-2, 64 kbit/s": {frame(16000, 0xff, 0xf3, 0x80, 0x00), 2000},
		"no mp3":            {[]byte("mp3 mp3 mp3"), 0},
		"no sound at all":   {make([]byte, 9000), 0},
	} {
		path := filepath.Join(t.TempDir(), "a.mp3")
		if err := os.WriteFile(path, c.data, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := mp3Duration(path); got != c.want {
			t.Errorf("%s: %d ms, want %d", name, got, c.want)
		}
	}
}

func TestTheLanguageOfCaptions(t *testing.T) {
	t.Parallel()
	for _, c := range [][3]string{
		{domain.PlatformMeet, "de", "de-DE"}, {domain.PlatformTeams, "de", "de-de"}, {domain.PlatformMeet, "no", "nb-NO"},
		{domain.PlatformMeet, "da", ""}, {domain.PlatformTeams, "da", "da-dk"}, {domain.PlatformTeams, "ar", "ar-ae"}, {domain.PlatformMeet, "xx", ""}, {domain.PlatformMeet, "", ""},
	} {
		if got := captionLanguage(c[0], c[1]); got != c[2] {
			t.Errorf("%s in %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
