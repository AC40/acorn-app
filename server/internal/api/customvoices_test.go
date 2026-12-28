package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"acorn/internal/voice"
)

func TestCustomVoiceFromThePublicLibrary(t *testing.T) {
	t.Parallel()
	const schorsch = "eokb0hhuVX3JuAiUKucB"
	var searched []string
	eleven := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/voices":
			_, _ = w.Write([]byte(`{"voices":[{"voice_id":"JBFqnCBsd6RMkjVDRZzb","name":"George","category":"premade"},{"voice_id":"mmmmmmmmmmmmmmmmmmmm","name":"Mine","category":"cloned"}]}`))
		case "/v1/shared-voices":
			searched = append(searched, r.URL.Query().Get("search"))
			if r.URL.Query().Get("search") != schorsch {
				_, _ = w.Write([]byte(`{"voices":[],"has_more":false}`))
				return
			}
			_, _ = w.Write([]byte(`{"voices":[
				{"public_owner_id":"694e","voice_id":"zzzzzzzzzzzzzzzzzzzz","name":"Another Schorsch","language":"de"},
				{"public_owner_id":"694e","voice_id":"` + schorsch + `","name":"Schorsch - Interesting and Kind","category":"professional",
				 "accent":"standard","gender":"male","age":"middle_aged","descriptive":"calm","language":"de","use_case":"conversational",
				 "description":"A kind voice.","preview_url":"https://storage.example/schorsch.mp3","free_users_allowed":true}],"has_more":false}`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer eleven.Close()

	h := newHarness(t, nil)
	h.withVoice(eleven.URL)
	h.do("PUT", "/api/providers/elevenlabs", map[string]any{"apiKey": "made-up-voice-key"}, 200, nil)
	add := func(pasted string, want int, out any) {
		t.Helper()
		h.do("POST", "/api/voice/custom-voices", map[string]any{"voice": pasted}, want, out)
	}
	names := func() []string {
		t.Helper()
		var list []voice.Voice
		h.do("GET", "/api/voice/voices", nil, 200, &list)
		var out []string
		for _, v := range list {
			out = append(out, v.Name+" "+v.Category)
		}
		return out
	}

	var e apiErr
	add("a voice I like", 400, &e)
	if e.Error.Code != "invalid_input" || len(searched) != 0 {
		t.Fatalf("no ID in the text: %+v, searched %v", e, searched)
	}
	add("https://elevenlabs.io/app/voice-library?voiceId=nnnnnnnnnnnnnnnnnnnn", 404, &e)
	if e.Error.Code != "voice_unknown" {
		t.Fatalf("a voice that the library does not have: %+v", e)
	}

	var own voice.Voice
	add("mmmmmmmmmmmmmmmmmmmm", 200, &own)
	if own.Name != "Mine" || own.Category != "cloned" {
		t.Fatalf("a voice of the account: %+v", own)
	}

	for _, pasted := range []string{
		"https://json2video.com/ai-voices/elevenlabs/voices/" + schorsch + "/",
		"  " + schorsch + "\n",
		"https://elevenlabs.io/app/voice-library?voiceId=" + schorsch,
	} {
		var got voice.Voice
		add(pasted, 200, &got)
		if got.ID != schorsch || got.Name != "Schorsch - Interesting and Kind" || got.Category != voice.CategoryLibrary ||
			got.PreviewURL == nil || *got.PreviewURL != "https://storage.example/schorsch.mp3" ||
			got.Labels["language"] != "de" || got.Labels["gender"] != "male" || got.Labels["descriptive"] != "calm" {
			t.Fatalf("%q gave %+v", pasted, got)
		}
	}
	if len(searched) != 2 {
		t.Fatalf("a voice that is in the list already must not be looked up again: %v", searched)
	}
	if got := names(); len(got) != 3 || got[0] != "Mine cloned" || got[1] != "Schorsch - Interesting and Kind library" || got[2] != "George premade" {
		t.Fatalf("the list with the custom voice: %v", got)
	}

	h.do("PATCH", "/api/voice/settings", map[string]any{"voiceId": schorsch, "voiceName": "Schorsch - Interesting and Kind"}, 200, nil)
	h.do("DELETE", "/api/voice/custom-voices/mmmmmmmmmmmmmmmmmmmm", nil, 404, nil)
	h.do("DELETE", "/api/voice/custom-voices/"+schorsch, nil, 204, nil)
	h.do("DELETE", "/api/voice/custom-voices/"+schorsch, nil, 404, nil)
	if got := names(); len(got) != 2 {
		t.Fatalf("the list after the removal: %v", got)
	}
	var info struct{ Settings voice.Settings }
	h.do("GET", "/api/voice", nil, 200, &info)
	if info.Settings.VoiceID != schorsch {
		t.Fatalf("the chosen voice stays chosen after the removal: %+v", info.Settings)
	}
}
