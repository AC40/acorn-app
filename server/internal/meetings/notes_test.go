package meetings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/voice"
)

func TestNotesThatFailAndAreWrittenAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.answer = func(string, string) (string, error) { return "I cannot", nil }
	id := r.recorded("client-0003", said("eng", "speaker_0|0|One two three"))
	r.until("failed notes", func() bool { return r.meeting(id).Notes.State == domain.PartFailed })
	if len(r.asked) != 2 || r.meeting(id).State != domain.MeetingDone {
		t.Fatal(len(r.asked))
	}
	r.mu.Lock()
	r.answer = func(_, p string) (string, error) {
		if !strings.Contains(p, "as a poem") {
			return "", errors.New("the wish is missing")
		}
		return goodNotes, nil
	}
	r.mu.Unlock()
	r.call("POST", "/api/meetings/"+id+"/notes", map[string]any{"instructions": "as a poem"}, 202)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	a := r.meeting(id).Notes.Actions[0].ID
	r.call("PATCH", "/api/meetings/"+id+"/actions/"+a, map[string]any{"done": true}, 200)
	at := *r.meeting(id).Notes.UpdatedAt
	const again = "They set the budget again."
	r.mu.Lock()
	r.answer = func(string, string) (string, error) {
		return strings.Replace(goodNotes, "They set the budget.", again, 1), nil
	}
	r.mu.Unlock()
	r.call("POST", "/api/meetings/"+id+"/notes", map[string]any{"instructions": "as a poem"}, 202)
	r.until("new notes", func() bool {
		m := r.meeting(id)
		return m.Notes.State == domain.PartReady && m.Notes.Summary == again
	})
	if now := *r.meeting(id).Notes.UpdatedAt; now.Before(at) {
		t.Fatalf("the new notes of %s look older than those of %s", now, at)
	}
	if got := r.meeting(id).Notes.Actions[0]; !got.Done || got.ID != a {
		t.Fatalf("the action is another one: %+v", got)
	}
}

func TestLongCallsAreReadInParts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.answer = func(system, prompt string) (string, error) {
		if strings.Contains(system, "one part of the transcript") {
			return "- bullet", nil
		}
		return goodNotes, nil
	}
	res := voice.ScribeResult{Language: "eng"}
	for i := range 60000 {
		res.Words = append(res.Words, voice.ScribeWord{Text: "wordword.", Start: float64(i) / 4, End: float64(i)/4 + .2, Type: "word", Speaker: fmt.Sprintf("speaker_%d", i/50%2)})
	}
	id := r.recorded("client-0006", res)
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	if len(r.asked) < 4 || strings.Contains(r.asked[len(r.asked)-1], "wordword") {
		t.Fatal(len(r.asked))
	}
}

func TestATitleThatSaysNothingIsReplaced(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	record := func(client string, in map[string]any) string {
		in["source"], in["clientId"] = "mac", client
		return r.call("POST", "/api/meetings/recordings", in, 201)["id"].(string)
	}
	after := func(id string) string {
		rec, err := r.s.change(ctx, id, func(rec *store.MeetingRecord) error {
			r.s.takeNotes(rec, notesAnswer{Title: "Budget", Summary: "x"})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return rec.Title
	}
	if got := after(record("client-0200", map[string]any{"app": " Safari "})); got != "Budget" {
		t.Error(got)
	}
	if got := after(record("client-0201", map[string]any{"title": "Recording"})); got != "Recording" {
		t.Error("the user's own title is gone:", got)
	}
	id := record("client-0202", map[string]any{"app": "Safari"})
	r.call("PATCH", "/api/meetings/"+id, map[string]any{"title": "Call in Safari"}, 200)
	if got := after(id); got != "Call in Safari" {
		t.Error("the user's own title is gone:", got)
	}
	r.dates = []appevents.Appointment{r.date("a", "Weekly", -time.Minute, "Anna")}
	r.s.Refresh(ctx)
	if got := after(record("client-0203", map[string]any{"app": "Safari"})); got != "Weekly" {
		t.Error("the title of the calendar is gone:", got)
	}
}

func TestActionsOfTheUser(t *testing.T) {
	m := domain.Meeting{Speakers: []domain.MeetingSpeaker{{ID: "s1", Name: "Clara", IsMe: true}, {ID: "s2", Name: "Anna"}}}
	m.Notes.Actions = []domain.MeetingAction{{Owner: "The user"}, {Owner: "clara"}, {Owner: "Anna", Mine: true}, {Owner: ""}}
	markMine(&m)
	got := ""
	for _, a := range m.Notes.Actions {
		got += fmt.Sprintf("%s %v,", a.Owner, a.Mine)
	}
	if got != "Clara true,clara true,Anna false, false," {
		t.Error(got)
	}
	m = domain.Meeting{}
	m.Notes.Actions = []domain.MeetingAction{{Owner: "the user"}, {Owner: ""}}
	markMine(&m)
	if a := m.Notes.Actions; a[0].Owner != "Me" || !a[0].Mine || a[1].Mine {
		t.Error(a)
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

func TestTheNotesUseTheNamesTheyGive(t *testing.T) {
	t.Parallel()
	s := &Service{Now: time.Now}
	rec := store.MeetingRecord{Meeting: domain.Meeting{Speakers: []domain.MeetingSpeaker{
		{ID: "s1", Name: "Speaker 1", Label: "speaker_0", Kind: domain.SpeakerVoice}, {ID: "s2", Name: "Others", Label: "others", Kind: domain.SpeakerOthers}, {ID: "s3", Name: "Ben", Label: "Ben", Kind: domain.SpeakerPerson}}}}
	s.takeNotes(&rec, notesAnswer{Summary: "Speaker 1 leads. Others agree.", Notes: "- Speaker 1: yes", Actions: []draftAction{{Text: "Ask Speaker 1", Owner: "Others"}, {Text: "Send it", Owner: "Speaker 1"}},
		Speakers: map[string]string{"Speaker 1": "Anna", "Others": "Clara", "Ben": "Bob"}})
	n := rec.Notes
	if n.Summary != "Anna leads. Others agree." || n.Markdown != "- Anna: yes" || n.Actions[0].Text != "Ask Anna" || n.Actions[0].Owner != "Clara" || n.Actions[1].Owner != "Anna" || rec.Speakers[2].Name != "Ben" {
		t.Fatalf("%+v %+v", n, rec.Speakers)
	}
}

func TestActionsKeepTheirIDs(t *testing.T) {
	t.Parallel()
	old := []domain.MeetingAction{{ID: "a", Text: "Call Anna", Done: true, Given: true}, {ID: "b", Text: "Gone"}}
	got := mergeActions(old, []draftAction{{Text: " call anna ", Owner: "Ben\nBerg", Due: " Friday "}, {Text: "Call Anna"}, {Text: " "}})
	if len(got) != 2 || got[0].ID != "a" || !got[0].Done || !got[0].Given || got[0].Owner != "Ben Berg" || got[0].Due != "Friday" {
		t.Fatalf("%+v", got)
	}
	if got[1].ID == "a" || got[1].ID == "" || got[1].Done {
		t.Fatalf("two actions are one: %+v", got)
	}
	if many := mergeActions(nil, slices.Repeat([]draftAction{{Text: "x"}}, mostActions+5)); len(many) != mostActions {
		t.Fatal(len(many))
	}
}

func TestALongTextIsCutBetweenLines(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"short", []string{"short"}},
		{"aaaa\nbbbb\ncc", []string{"aaaa", "bbbb\ncc"}},
		{strings.Repeat("ä", 7), []string{"äää", "äää", "ä"}},
	} {
		if got := splitText(c.in, 7); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q", c.in, got)
		}
	}
}
