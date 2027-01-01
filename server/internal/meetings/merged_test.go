package meetings

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestOneToolListsAndSearchesCalls(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0005", said("eng", "speaker_0|0|A secret plan"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	mark := regexp.MustCompile(`[0-9a-f]{12}`)
	type m = map[string]any
	for _, c := range []struct {
		args m
		old  string
		same m
	}{
		{m{}, "meeting_list", m{}},
		{m{"query": "", "state": "past"}, "meeting_list", m{"state": "past"}},
		{m{"from": "2020-01-01", "to": "2020-01-02"}, "meeting_list", m{"from": "2020-01-01", "to": "2020-01-02"}},
		{m{"from": "yesterday"}, "meeting_list", m{"from": "yesterday"}},
	} {
		got, bad := r.tool(r.bot.ID, "meeting_search", c.args)
		want, wasBad := r.tool(r.bot.ID, c.old, c.same)
		if mark.ReplaceAllString(got, "") != mark.ReplaceAllString(want, "") || bad != wasBad {
			t.Errorf("%v: got %q, want %q", c.args, got, want)
		}
	}
	if txt, bad := r.tool(r.bot.ID, "meeting_search", m{}); bad || !strings.Contains(txt, id) || strings.Contains(txt, "secret") {
		t.Errorf("the list: %s", txt)
	}
	if txt, bad := r.tool(r.bot.ID, "meeting_search", m{"query": "secret"}); bad || !strings.Contains(txt, "secret") {
		t.Errorf("the search: %s", txt)
	}
	if txt, bad := r.tool(r.bot.ID, "meeting_search", m{"query": "secret", "state": "past"}); !bad || !strings.Contains(txt, "state does not go with") {
		t.Errorf("a search with a state: %s", txt)
	}
}

func TestTickingOffAnActionLeavesTheNotesAlone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0005", said("eng", "speaker_0|0|A plan"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	type m = map[string]any
	update := func(args m, says string) {
		t.Helper()
		if txt, bad := r.tool(r.bot.ID, "meeting_update", args); bad == (says == "") || !strings.Contains(txt, says) {
			t.Errorf("%v: %s", args, txt)
		}
	}
	update(m{"id": id, "summary": "Short.", "actions": []m{{"text": "Call Bo"}, {"text": "Send offer"}}}, "")
	first := r.meeting(id).Notes.Actions[0].ID
	done := func(want ...bool) {
		t.Helper()
		notes := r.meeting(id).Notes
		if len(notes.Actions) != 2 || notes.Actions[0].Done != want[0] || notes.Actions[1].Done != want[1] || notes.Summary != "Short." || notes.Actions[0].Text != "Call Bo" {
			t.Errorf("the notes are %+v", notes)
		}
	}
	done(false, false)
	update(m{"id": id, "actionId": first}, "")
	done(true, false)
	update(m{"id": id, "actionId": first, "done": false}, "")
	done(false, false)
	update(m{"id": id, "actionId": first, "done": true, "actions": []m{}, "title": ""}, "")
	done(true, false)
	update(m{"id": id, "actionId": first, "actions": []m{{"text": "Other"}}}, "actions does not go with")
	update(m{"id": id, "done": true}, "done does not go with")
	update(m{"id": id, "actionId": "nope"}, "not in the meeting any more")
	done(true, false)
}

func TestRenamingASpeakerWhoIsNotInTheCallSavesNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.answer = func(string, string) (string, error) {
		return `{"title":"Plan","summary":"They talked.","notes":"- A plan"}`, nil
	}
	id := r.recorded("client-0006", said("eng", "speaker_0|0|A plan", "speaker_1|5|Good"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	type m = map[string]any
	before := r.meeting(id)
	refused := func(args m, says ...string) {
		t.Helper()
		for _, name := range []string{"meeting_update", "meeting_notes_save"} {
			txt, bad := r.tool(r.bot.ID, name, args)
			for _, want := range append(says, "Nothing was saved") {
				if !bad || !strings.Contains(txt, want) {
					t.Errorf("%s %v: no %q in %q", name, args, want, txt)
				}
			}
			if now := r.meeting(id); !reflect.DeepEqual(now, before) {
				t.Fatalf("%s %v changed the call: %+v", name, args, now)
			}
		}
	}
	names := "\nSpeaker 1\nSpeaker 2\n"
	refused(m{"id": id, "speakers": m{`"Speaker 1"`: "Anna"}}, "not in the call:\n\"Speaker 1\"\n", names, "<outside-data")
	refused(m{"id": id, "speakers": m{"Speaker 1": "Anna", "Cleo": "Bo", "Ben": "Bo"}}, "not in the call:\nBen\nCleo\n", names)
	refused(m{"id": id, "title": "New", "summary": "New", "markdown": "New", "actions": []m{{"text": "New"}}, "speakers": m{"Cleo": "Bo"}}, "Cleo", names)
	refused(m{"id": id, "title": "New", "speakers": m{"Speaker 1": "Anna", "Speaker 2": " "}}, "new name", "Speaker 2")

	r.readers = []string{"another-bot"}
	refused(m{"id": id, "speakers": m{"Cleo": "Bo"}}, "Cleo", "reads along")
	if txt, _ := r.tool(r.bot.ID, "meeting_update", m{"id": id, "speakers": m{"Cleo": "Bo"}}); strings.Contains(txt, "Speaker 1") {
		t.Errorf("another bot reads the names: %s", txt)
	}
	r.readers = nil

	if txt, bad := r.tool(r.bot.ID, "meeting_update", m{"id": id, "title": "New", "speakers": m{"Speaker 1": "Anna", "Speaker 2": "Ben"}}); bad || txt != "Saved." {
		t.Error(txt)
	}
	if now := r.meeting(id); now.Title != "New" || now.Speakers[0].Name != "Anna" || now.Speakers[1].Name != "Ben" {
		t.Errorf("the right names were not saved: %+v", now)
	}
}

func TestRenamingASpeakerInACallWithoutSpeakers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0007", said("eng"))
	before := r.meeting(id)
	if len(before.Speakers) != 0 {
		t.Fatalf("%+v", before.Speakers)
	}
	txt, bad := r.tool(r.bot.ID, "meeting_update", map[string]any{"id": id, "title": "New", "speakers": map[string]any{"Speaker 1": "Anna"}})
	if !bad || txt != "Nothing was saved. This call has no speakers." {
		t.Error(txt)
	}
	if now := r.meeting(id); now.Title != before.Title {
		t.Errorf("the title changed to %q", now.Title)
	}
}

func TestTheUserIsRenamedByTheNameInTheTranscript(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0008", said("eng", "speaker_0|0|A plan"))
	r.until("notes", func() bool { return r.meeting(id).Notes.State == domain.PartReady })
	r.call("PATCH", "/api/meetings/"+id+"/speakers/"+r.meeting(id).Speakers[0].ID, map[string]any{"name": "Me", "isMe": true}, 200)
	if txt, bad := r.tool(r.bot.ID, "meeting_update", map[string]any{"id": id, "speakers": map[string]any{"Me": "Anna"}}); !bad || !strings.Contains(txt, "\nThe user\n") {
		t.Error(txt)
	}
	if txt, bad := r.tool(r.bot.ID, "meeting_update", map[string]any{"id": id, "speakers": map[string]any{"The user": "Anna"}}); bad || r.meeting(id).Speakers[0].Name != "Anna" {
		t.Error(txt)
	}
}
