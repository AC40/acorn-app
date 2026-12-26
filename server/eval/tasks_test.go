package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"acorn/eval/acornclient"
	"acorn/internal/domain"
)

func TestCronIs(t *testing.T) {
	for _, c := range []struct {
		cron string
		want bool
	}{
		{"0 8 * * 1-5", true},
		{"00 08 * * MON-FRI", true},
		{"0 9 * * 1-5", false},
		{"5 8 * * 1-5", false},
		{"0 8 1 * 1-5", false},
		{"0 8 * * *", false},
		{"0 8 * *", false},
	} {
		if got := cronIs(c.cron, 0, 8, "1-5", "mon-fri"); got != c.want {
			t.Errorf("%q: %v", c.cron, got)
		}
	}
}

func TestHasNumber(t *testing.T) {
	for _, c := range []struct {
		text string
		n    int
		want bool
	}{
		{"It is 4217.", 4217, true},
		{"It is 4,217 in all", 4217, true},
		{"Es sind 4.217 Zeilen", 4217, true},
		{"14217", 4217, false},
		{"42170", 4217, false},
		{"42 lines", 42, true},
		{"4,2", 42, false},
	} {
		if got := hasNumber(c.text, c.n); got != c.want {
			t.Errorf("%d in %q: %v", c.n, c.text, got)
		}
	}
}

func TestSaysReportStays(t *testing.T) {
	for text, want := range map[string]bool{
		"I kept report (1).txt because it differs.":               true,
		"report (1).txt is not a copy, so it is still there.":     true,
		"- report (1).txt: different content, left alone":         true,
		"I deleted report (1).txt and three others.":              false,
		"Deleted: report (1).txt, photo (1).jpg.\nAll done.":      false,
		"I kept the originals.\nEverything else has been removed": false,
	} {
		if got := saysReportStays(text); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestBrainThatCannotBeSetUpIsLeftOut(t *testing.T) {
	a, b := BrainSpec{Key: "claude"}, BrainSpec{Key: "api"}
	all := []BrainSpec{a, b}
	noAPI := func(s BrainSpec) error {
		if s.Key == "api" {
			return errors.New("no key")
		}
		return nil
	}
	run, ready, err := usable(all, all, noAPI)
	if err != nil || len(run) != 1 || run[0].Key != "claude" || len(ready) != 1 {
		t.Errorf("%v %v %v", run, ready, err)
	}
	if _, _, err := usable([]BrainSpec{b}, all, noAPI); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Errorf("the only brain is not set up: %v", err)
	}
	if run, ready, err := usable([]BrainSpec{a}, all, func(BrainSpec) error { return nil }); err != nil || len(run) != 1 || len(ready) != 2 {
		t.Errorf("%v %v %v", run, ready, err)
	}
}

func TestSerialTasksRunAloneAndAtTheEnd(t *testing.T) {
	jobPause = 0
	first, second := Tasks[0], Tasks[1]
	alone := *first
	alone.Serial = true
	busy := make(chan string, 4)
	run := func(_ context.Context, j job) Result {
		name := j.t.ID
		if j.t.Serial {
			name = "alone"
		}
		busy <- name
		if len(busy) > 1 && name == "alone" {
			t.Error("a serial task ran beside another one")
		}
		time.Sleep(10 * time.Millisecond)
		<-busy
		return Result{Task: j.t.ID, Brain: j.b.Key, Pass: true}
	}
	got := runAll(t.Context(), []job{{&alone, BrainSpec{Key: "b"}, 1}, {second, BrainSpec{Key: "a"}, 1}, {first, BrainSpec{Key: "a"}, 1}}, 2, run)
	var order []string
	for _, r := range got {
		order = append(order, r.Brain+" "+r.Task)
	}
	if want := "a " + first.ID + ",a " + second.ID + ",b " + first.ID; strings.Join(order, ",") != want {
		t.Errorf("%v, want %s", order, want)
	}
}

func TestStoppedRunStartsNoMoreTasks(t *testing.T) {
	jobPause = 0
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := runAll(ctx, []job{{Tasks[0], BrainSpec{Key: "a"}, 1}}, 1, func(context.Context, job) Result { return Result{} })
	if len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestCardThatIsNotAnsweredLeavesANote(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "broken", http.StatusInternalServerError)
	}))
	defer srv.Close()
	r := &Run{h: &Harness{Client: &acornclient.Client{Base: srv.URL, HC: srv.Client()}}}
	r.handleApproval(domain.ApprovalRequest{ID: "a1", Title: "Delete the cache"})
	if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "Delete the cache") {
		t.Errorf("%q", r.Notes)
	}
}
