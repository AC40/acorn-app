package meetings

import (
	"net/http/httptest"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestTheLanguageOfOneMeetingGoesBeforeTheSetting(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.call("PATCH", "/api/meetings/settings", map[string]any{"language": "en"}, 200)
	r.speech.mu.Lock()
	r.speech.out["mix.wav"] = said("deu", "speaker_0|0|Hallo")
	r.speech.mu.Unlock()
	for i, c := range []struct {
		choice any
		want   string
	}{{nil, "en"}, {"de", "de"}, {"", ""}} {
		id := r.call("POST", "/api/meetings/recordings", map[string]any{"source": "room", "title": "Talk", "clientId": "client-lang-" + string(rune('a'+i))}, 201)["id"].(string)
		if c.choice != nil {
			r.call("PATCH", "/api/meetings/"+id, map[string]any{"language": c.choice}, 200)
		}
		req := httptest.NewRequest("PUT", "/api/meetings/"+id+"/audio/mix?offset=0&total=3", strings.NewReader("wav"))
		req.Header.Set("Content-Type", "audio/x-wav")
		r.h.ServeHTTP(httptest.NewRecorder(), req)
		r.call("POST", "/api/meetings/"+id+"/finish", map[string]any{"parts": map[string]int{"mix": 3}}, 200)
		r.reach(id, domain.MeetingDone)
		r.speech.mu.Lock()
		got := r.speech.asked[len(r.speech.asked)-1].Language
		r.speech.mu.Unlock()
		if got != c.want {
			t.Fatalf("choice %v: asked for %q, want %q", c.choice, got, c.want)
		}
	}
}

func TestAnUnknownLanguageIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.call("POST", "/api/meetings/recordings", map[string]any{"source": "room", "clientId": "client-lang-x"}, 201)["id"].(string)
	r.call("PATCH", "/api/meetings/"+id, map[string]any{"language": "klingon"}, 400)
}
