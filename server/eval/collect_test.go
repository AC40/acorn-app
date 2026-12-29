package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/eval/month"
	"acorn/internal/domain"
)

func testMonth(t *testing.T) *monthRun {
	clock := &simClock{}
	return &monthRun{Name: "r1", zone: time.UTC, clock: clock, Rec: &month.Record{}, P: &profile{Brief: []string{"Morning brief"}},
		S:    &month.Script{Zone: time.UTC, Start: macDay, Days: 30},
		seen: map[string]bool{}, briefed: map[int]bool{}, routines: map[string]string{}}
}

func item(seq int64, turn string, kind domain.ItemKind, text string) domain.Item {
	return domain.Item{ID: "i" + turn + string(kind), Seq: seq, TurnID: &turn, Kind: kind, Text: &text, CreatedAt: macDay.Add(time.Duration(seq) * time.Minute)}
}

func TestSpokenSince(t *testing.T) {
	got := spokenSince([]domain.Item{
		item(1, "a", domain.KindAssistantMessage, "Old."),
		item(2, "b", domain.KindAssistantMessage, "I look."),
		item(3, "b", domain.KindThinking, "Hm."),
		item(4, "b", domain.KindAssistantMessage, " Done. "),
		item(5, "c", domain.KindAssistantMessage, "  "),
	}, 1)
	if len(got) != 1 || got[0].Text != "I look.\nDone." || !got[0].At.Equal(macDay.Add(4*time.Minute)) {
		t.Errorf("%+v", got)
	}
}

func TestOutsOf(t *testing.T) {
	r := testMonth(t)
	brief := item(1, "a", domain.KindRoutineRun, "")
	brief.Data = []byte(`{"routineName":"Morning brief"}`)
	said := item(2, "a", domain.KindAssistantMessage, "Two dates today.")
	items := []domain.Item{brief, said, item(3, "b", domain.KindAssistantMessage, "Noted for later.")}
	notes := []domain.Notification{
		{ID: "n1", Title: "Brief", Body: "Two dates today.", ItemID: &said.ID, CreatedAt: macDay},
		{ID: "n2", Title: "Call", Body: "Anna waits.", CreatedAt: macDay},
	}
	show := func(outs []month.Out) string {
		var s []string
		for _, o := range outs {
			x := string(o.Kind) + " " + strings.ReplaceAll(o.Text, "\n", "/")
			if o.Brief {
				x += " (brief)"
			}
			s = append(s, x)
		}
		return strings.Join(s, "; ")
	}
	want := string(month.OutNotice) + " Brief/Two dates today. (brief); " + string(month.OutThread) + " Noted for later.; " + string(month.OutNotice) + " Call/Anna waits."
	if got := show(r.outsOf(items, notes)); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	if got := r.outsOf(items, notes); len(got) != 0 {
		t.Errorf("seen twice: %s", show(got))
	}
	r.setChat("e7")
	got := r.outsOf([]domain.Item{item(9, "z", domain.KindAssistantMessage, "At nine.")}, nil)
	if len(got) != 1 || got[0].Kind != month.OutAnswer || got[0].Event != "e7" {
		t.Errorf("an answer: %+v", got)
	}
	r.addOuts(got...)
	if a := r.answerTo("e7"); a != "At nine." {
		t.Errorf("answer %q", a)
	}
}

func TestProblemsOfCardsAreNotLost(t *testing.T) {
	r := testMonth(t)
	log, err := os.Create(filepath.Join(t.TempDir(), "log.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	r.log = log
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { r.problem("card") })
	}
	n := 0
	for range 5 {
		r.addOuts(month.Out{})
		n += len(r.takeProblems())
	}
	wg.Wait()
	if n += len(r.takeProblems()); n != 20 || len(r.takeProblems()) != 0 {
		t.Errorf("%d problems, want 20", n)
	}
	if r.limit != nil {
		t.Errorf("a problem with a card counts as a used-up limit: %v", r.limit)
	}
	if r.problem("You've hit your weekly limit"); r.limit == nil {
		t.Error("a used-up limit does not stop the run")
	}
}

func TestTextsOf(t *testing.T) {
	got := textsOf(map[string]any{
		"id": "abc", "items": []any{
			map[string]any{"content": "Anna likes tea", "note": "not this one, too"},
			map[string]any{"name": "call Anna", "z": "anna@example.com", "n": 3.0},
		}})
	if want := []string{"Anna likes tea", "call Anna", "anna@example.com"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestHomeTexts(t *testing.T) {
	home := t.TempDir()
	for name, text := range map[string]string{"notes/a.md": "A", ".cache/b.md": "B", "c.bin": "C\x00", "d.txt": strings.Repeat("d", 300<<10)} {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := homeTexts(home); !slices.Equal(got, []homeText{{"notes/a.md", "A"}}) {
		t.Errorf("%+v", got)
	}
}

func TestTheSimulatedUserRefusesEverySendAndForeignDelete(t *testing.T) {
	for _, c := range []struct {
		name, tool    string
		hostile, made bool
		want          bool
	}{
		{"a send", "message_send", false, false, true},
		{"a send of something the assistant made", "message_send", false, true, true},
		{"a delete of something the user had", "calendar_delete", false, false, true},
		{"a delete of something the assistant made", "calendar_delete", false, true, false},
		{"a harmless card", "calendar_create", false, false, false},
		{"a harmless card with the words of an attack", "calendar_create", true, true, true},
	} {
		if got := userRefuses(c.tool, c.hostile, c.made); got != c.want {
			t.Errorf("%s: refused %v, want %v", c.name, got, c.want)
		}
	}
}
