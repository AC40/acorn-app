package meetings

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

func TestToolsKeepToTheirBot(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.recorded("client-0005", said("eng", "speaker_0|0|A secret plan"))
	other := makeBot(t, r.st, "Bea")

	if txt, bad := r.tool(other.ID, "meeting_read", map[string]any{"id": id}); !bad || strings.Contains(txt, "secret") {
		t.Fatal(txt)
	}
	if txt, _ := r.tool(other.ID, "meeting_search", map[string]any{"query": "secret"}); strings.Contains(txt, "plan") {
		t.Fatal(txt)
	}
	if txt, _ := r.tool(other.ID, "meeting_list", map[string]any{"state": "past"}); strings.Contains(txt, id) {
		t.Fatal(txt)
	}
	if txt, bad := r.tool(r.bot.ID, "meeting_read", map[string]any{"id": "last", "part": "transcript"}); bad || !strings.Contains(txt, "A secret plan") {
		t.Fatal(txt)
	}
	r.readers = []string{other.ID}
	for name, args := range map[string]map[string]any{"meeting_read": {"id": "last"}, "meeting_list": {}, "meeting_search": {"query": "secret"}} {
		if txt, bad := r.tool(r.bot.ID, name, args); !bad || !strings.Contains(txt, "reads along") {
			t.Fatal(name, txt)
		}
	}
	r.call("PATCH", "/api/meetings/settings", map[string]any{"allBotsRead": true}, 200)
	if txt, bad := r.tool(other.ID, "meeting_read", map[string]any{"id": id, "part": "transcript"}); bad || !strings.Contains(txt, "A secret plan") {
		t.Fatal(txt)
	}
	if txt, bad := r.tool(r.bot.ID, "meeting_notes_save", map[string]any{"id": id, "title": "Plan", "speakers": map[string]string{"Anna": "Clara"}}); bad {
		t.Fatal(txt)
	}
	if m := r.meeting(id); m.Title != "Plan" {
		t.Fatal(m.Title)
	}
	r.user = []string{"please join abc-defg-hij"}
	if txt, bad := r.tool(r.bot.ID, "meeting_join", map[string]any{"url": meet}); bad || !strings.Contains(txt, "On its way") {
		t.Fatal(txt)
	}
}

// tool runs a tool as a bot does.
func (r *rig) tool(bot, name string, args any) (string, bool) {
	r.t.Helper()
	ts, err := r.s.ToolsFor(context.Background(), bot)
	if err != nil {
		r.t.Fatal(err)
	}
	i := slices.IndexFunc(ts, func(x tools.Tool) bool { return x.Name == name })
	res, err := ts[i].Handler(context.Background(), tools.Call{Session: domain.ChatSession(bot), Args: domain.MustJSON(args)})
	if err != nil {
		r.t.Fatal(err)
	}
	return res.Content[0].Text, res.IsError
}

func TestOnlyTheUsersOwnLinkNeedsNoQuestion(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, c := range []struct {
		said, url string
		want      bool
	}{
		{"summarise this web page please", meet, false},
		{"join abc-defg-hij", meet, true},
		{"join abc-defg-hij", meet + "?authuser=1", true},
		{"join abc-defg-hik", meet, false},
		{"go to " + meet, meet, true},
		{"go to " + meet + "?a=1&amp;b=2", meet + "?a=1&b=2", true},
		{"go to " + meet, meet + "?a=/", true}, // the same call
		{"go to https://zoom.us/j/1", "https://zoom.us/j/1?pwd=x", false},
		{"go to https://zoom.us/j/12", "https://zoom.us/j/1", false},
	} {
		r.user = []string{c.said}
		l, ok := FindLink(c.url)
		if got := r.s.userGave(context.Background(), tools.Call{Session: domain.ChatSession(r.bot.ID)}, l); !ok || got != c.want {
			t.Errorf("%q, %s: %v", c.said, c.url, got)
		}
	}
}

func TestALinkFromElsewhereAsksTheUser(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user = []string{"what is in my mail?"}
	if txt, bad := r.tool(r.bot.ID, "meeting_join", map[string]any{"url": meet}); !bad || r.open() != 0 {
		t.Fatal(txt)
	}
	if len(r.requests) != 1 || r.requests[0].Preview != meet {
		t.Fatalf("%+v", r.requests)
	}
	r.allow = true
	if txt, bad := r.tool(r.bot.ID, "meeting_join", map[string]any{"url": meet}); bad || r.open() != 1 {
		t.Fatal(txt)
	}
}

func TestALineWithABreakInIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	rec := r.s.newRecord(r.bot.ID, "x", domain.MeetingMac)
	rec.State = domain.MeetingDone
	rec.Speakers = []domain.MeetingSpeaker{{ID: "s1", Name: "A"}}
	if _, err := r.s.create(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.PutSegments(context.Background(), rec.ID, []domain.MeetingSegment{
		{Key: "a", SpeakerID: "s1", StartMs: 0, EndMs: 1, Text: strings.Repeat("word ", 9000) + "\nsecond line", Final: true},
		{Key: "b", SpeakerID: "s1", StartMs: 90_000, EndMs: 90_001, Text: "later", Final: true}}, false); err != nil {
		t.Fatal(err)
	}
	res, err := r.s.toolRead(context.Background(), tools.Call{Session: domain.ChatSession(r.bot.ID)}, struct{ ID, Part, From, To, Cursor string }{ID: rec.ID, Part: "transcript"})
	if err != nil || !strings.Contains(res.Content[0].Text, "next: 1:30") {
		t.Fatal(err, res)
	}
}

func TestABotHearsWhetherThereIsATranscript(t *testing.T) {
	t.Parallel()
	m := domain.Meeting{State: domain.MeetingDone, Transcript: domain.MeetingTranscript{State: domain.PartFailed, Problem: &domain.Problem{Message: "No key."}}}
	if got := transcriptWords(m); got != "There is no transcript: No key." {
		t.Fatal(got)
	}
	m.Transcript.Segments = 3
	if got := transcriptWords(m); !strings.Contains(got, "is there") {
		t.Fatal(got)
	}
}

// The limit counts only calls of the state that was asked for.
func TestAListOfOneStateIsFull(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	over := r.recorded("client-0006", said("eng", "speaker_0|0|Hello"))
	at := time.Now().Add(time.Hour)
	if err := r.st.CreateMeeting(context.Background(), store.MeetingRecord{Meeting: domain.Meeting{ID: "waits", BotID: r.bot.ID,
		State: domain.MeetingScheduled, JoinAt: &at, CreatedAt: at, UpdatedAt: at}}); err != nil {
		t.Fatal(err)
	}
	for state, id := range map[string]string{"past": over, "live": "waits"} {
		if txt, bad := r.tool(r.bot.ID, "meeting_list", map[string]any{"state": state, "limit": 1}); bad || !strings.Contains(txt, id) {
			t.Errorf("%s: %s", state, txt)
		}
	}
}
