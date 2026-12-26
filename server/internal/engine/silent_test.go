package engine

import (
	"strings"
	"testing"
	"time"
)

func TestSentinelFilter(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		pieces []string
		want   string
		seen   bool
	}{
		{"whole", []string{"NOTHING_TO_REPORT"}, "", true},
		{"split", []string{"NOTH", "ING_TO_", "REPORT"}, "", true},
		{"by letter", strings.Split("NOTHING_TO_REPORT", ""), "", true},
		{"quoted", []string{"`NOTHING_", "TO_REPORT`."}, "``.", true},
		{"with text", []string{"Disk is fine. ", "NOTHING_TO", "_REPORT"}, "Disk is fine. ", true},
		{"text after", []string{"NOTHING_TO_REPORT", "\n\nAll at 41%."}, "\n\nAll at 41%.", true},
		{"plain text", []string{"Disk is at 97%. ", "Free some space."}, "Disk is at 97%. Free some space.", false},
		{"looks like it", []string{"NOTHING", " to worry about"}, "NOTHING to worry about", false},
		{"prefix at the end", []string{"The answer is NOTHING_TO"}, "The answer is NOTHING_TO", false},
	}
	for _, c := range cases {
		f := &sentinelFilter{}
		var shown strings.Builder
		for _, p := range c.pieces {
			out := f.Write(p)
			if strings.Contains(out, "NOTHING_TO_REPORT") {
				t.Errorf("%s: the sentinel was shown", c.name)
			}
			// What streams before the end must never be the start of the sentinel.
			if s := strings.TrimSpace(shown.String() + out); len(s) >= 4 && strings.HasPrefix("NOTHING_TO_REPORT", s) && c.seen {
				t.Errorf("%s: a part of the sentinel streamed: %q", c.name, s)
			}
			shown.WriteString(out)
		}
		shown.WriteString(f.Flush())
		if shown.String() != c.want || f.seen != c.seen {
			t.Errorf("%s: got %q seen=%v, want %q seen=%v", c.name, shown.String(), f.seen, c.want, c.seen)
		}
	}
}

func TestHasContent(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{"": false, " \n": false, "``.": false, "**": false, "ok": true, "97%": true, "é": true} {
		if hasContent(s) != want {
			t.Errorf("hasContent(%q) = %v", s, !want)
		}
	}
}

func TestDenialFollowUpNamesActionAndNote(t *testing.T) {
	t.Parallel()
	got := denialFollowUp([]denialNote{{title: "rm -rf cache", note: "Move them to archive instead."}})
	for _, want := range []string{"rm -rf cache", "Move them to archive instead.", "Do not run the denied action"} {
		if !strings.Contains(got, want) {
			t.Errorf("follow-up lacks %q: %s", want, got)
		}
	}
}

func TestRoutineHeader(t *testing.T) {
	t.Parallel()
	for notify, want := range map[string]string{
		"on_findings": "reply with exactly NOTHING_TO_REPORT and no other text",
		"always":      "sends your final message to the user as a notification",
		"never":       "gets no notification",
	} {
		h := routineHeader("Disk check", notify, "Friday 2026-12-18 08:00 Europe/Berlin", "schedule", mustTime("2026-12-18T08:00:00+01:00"))
		for _, w := range []string{want, `routine "Disk check"`, "due 08:00", "do not ask questions", "Friday 2026-12-18 08:00 Europe/Berlin"} {
			if !strings.Contains(h, w) {
				t.Errorf("%s header lacks %q: %s", notify, w, h)
			}
		}
		if notify != "on_findings" && strings.Contains(h, "NOTHING_TO_REPORT") {
			t.Errorf("%s header names the sentinel", notify)
		}
	}
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}
