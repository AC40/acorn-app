package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/voice"
)

type fakeLearner struct {
	here bool // the model is on this machine
	next voice.Learned
}

func (f *fakeLearner) Model(_ context.Context, download bool) (string, error) {
	f.here = f.here || download
	if !f.here {
		return "", nil
	}
	return "/made-up/model.onnx", nil
}

func (f *fakeLearner) Learn(_ context.Context, _ string, sound []byte) (voice.Learned, error) {
	if string(sound) != "sound" {
		return voice.Learned{Error: "unreadable"}, nil
	}
	return f.next, nil
}

func (c *call) sendSound(want int, contains string) {
	c.t.Helper()
	req, _ := http.NewRequest("POST", c.srv.URL+"/api/voice/print", strings.NewReader("sound"))
	req.Header.Set("Authorization", "Bearer "+c.token)
	if got := string(c.send(req, want, nil)); !strings.Contains(got, contains) || strings.Contains(got, "0.25") {
		c.t.Fatalf("%s, want %q and no numbers of the voice", got, contains)
	}
}

func TestTheUserTeachesTheirVoice(t *testing.T) {
	learner := &fakeLearner{}
	c := newCall(t, nil)
	c.withVoiceOf(voice.Deps{Learner: learner})
	c.start()
	print := func() *voice.WorkerPrint {
		t.Helper()
		return c.config().VoicePrint
	}
	if print() != nil {
		t.Fatal("a call has a voice print that nobody made")
	}
	learner.next = voice.Learned{Error: "short", Seconds: 4}
	c.sendSound(422, "voice_print_short")
	learner.next = voice.Learned{Error: "mixed", Seconds: 18}
	c.sendSound(422, "voice_print_mixed")
	learner.next = voice.Learned{Print: []float32{0.25, 0.5}, Seconds: 18}
	c.sendSound(200, `"taught":true`)

	var info struct {
		VoicePrint map[string]any `json:"voicePrint"`
	}
	c.do("GET", "/api/voice", nil, 200, &info)
	if info.VoicePrint["taught"] != true || len(info.VoicePrint) != 2 {
		t.Fatalf("the app gets %v", info.VoicePrint)
	}
	if p := print(); p == nil || p.Model != "/made-up/model.onnx" || len(p.Print) != 2 {
		t.Fatalf("the worker gets %+v", p)
	}
	raw, err := c.app.Store.Setting(context.Background(), "voice_print")
	if err != nil || raw == "" || strings.Contains(raw, "0.25") {
		t.Fatalf("the voice print is not stored encrypted: %q, %v", raw, err)
	}
	// On another machine after a restore: the call goes on without it.
	learner.here = false
	if print() != nil {
		t.Fatal("a voice print without its model")
	}

	c.do("DELETE", "/api/voice/print", nil, 204, nil)
	if raw, _ := c.app.Store.Setting(context.Background(), "voice_print"); raw != "" || print() != nil {
		t.Fatalf("the voice print is still there: %q", raw)
	}
}

// A yes in a voice that is not the user's decides nothing; a no does.
func TestAYesInAStrangeVoice(t *testing.T) {
	c := newCall(t, nil)
	strange := func(id, text, while string) voice.Reply {
		t.Helper()
		var r voice.Reply
		c.worker("POST", "/asks/"+id+"/answer", map[string]any{"text": text, "while": while, "strange": true}, 200, &r)
		return r
	}
	r, _ := c.ask(issue("Broken link"))
	for _, want := range []bool{true, true, false} { // twice it asks again, then it leaves it
		out := strange(r.ID, "Yes, go ahead.", "")
		if out.Commit || out.Listen != want || !strings.Contains(out.Say, "sound like you") {
			t.Fatalf("%+v", out)
		}
	}
	c.worker("POST", "/asks/"+r.ID+"/commit", map[string]any{}, 409, nil)
	if got := c.state(r.ID); got.State != domain.ApprovalPending {
		t.Fatalf("a strange voice decided: %s", got.State)
	}
	// The user themself, then somebody else talks over the read-back.
	if out := c.say(r.ID, "Yes."); !out.Commit {
		t.Fatalf("the user's own yes: %+v", out)
	}
	if out := strange(r.ID, "Yes.", string(voice.WhileReadBack)); !out.Commit {
		t.Fatalf("a yes over the read-back of the user's yes: %+v", out)
	}
	if out := strange(r.ID, "No, stop.", string(voice.WhileReadBack)); out.Verdict != voice.VerdictNo {
		t.Fatalf("a no from another person: %+v", out)
	}
	if got := c.state(r.ID); got.State != domain.ApprovalDenied {
		t.Fatalf("state %s", got.State)
	}
}
