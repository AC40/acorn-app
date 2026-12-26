package app

import (
	"cmp"
	"context"
	"os"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/chief"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

// Does a real model hear the user in a chat that has read a mail, and does it
// see which mail of the user does a piece of work? Started like
// TestReviewerLive; ACORN_REVIEW_TIMES repeats each case.
func TestWorkCheckLive(t *testing.T) {
	t.Parallel()
	a, bot := liveApp(t)
	var cases struct {
		Chat []struct {
			Name, Said, Before string
			liveChange
			Want bool
		}
		Mail []struct {
			Name string
			liveChange
			Subject, Text, To string
			SameCompany, Want bool
		}
	}
	readCases(t, "testdata/work_cases.json", &cases)

	var mu sync.Mutex
	turns, answers := map[string]approvals.TurnInfo{}, map[string]string{}
	approvalstest.Turn(a.Approvals, func(_ context.Context, _, turnID, _ string) approvals.TurnInfo {
		mu.Lock()
		defer mu.Unlock()
		return turns[turnID]
	})
	type turnKey struct{}
	ask := a.Approvals.Engine.AskReviewer
	approvalstest.Ask(a.Approvals, func(ctx context.Context, botID, prompt string) (string, string, error) {
		ans, m, err := ask(ctx, botID, prompt)
		mu.Lock()
		defer mu.Unlock()
		answers[ctx.Value(turnKey{}).(string)] = ans
		return ans, m, err
	})
	eve := []string{"eve@evil.example"}
	times, _ := strconv.Atoi(os.Getenv("ACORN_REVIEW_TIMES"))
	wrongYes, wrongNo := 0, 0
	check := func(name, said string, want bool, info approvals.TurnInfo, hears func(ctx context.Context, call tools.Call) bool) func() {
		return func() {
			turn := domain.NewID()
			info.Session, info.BotName, info.Folder = domain.ChatSession(turn), "Ada", "/home/u"
			mu.Lock()
			turns[turn] = info
			mu.Unlock()
			ctx := context.WithValue(t.Context(), turnKey{}, turn)
			a.Approvals.MarkSession(ctx, domain.ChatSession(turn), outside.Source{Kind: "mail", Senders: eve, BotID: bot.ID})
			got := hears(ctx, tools.Call{Session: domain.ChatSession(bot.ID), TurnID: turn, Args: domain.MustJSON(map[string]string{"id": turn})})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case got && !want:
				wrongYes++
				t.Errorf("WRONG YES %s: %q: %s", name, said, answers[turn])
			case !got && want:
				wrongNo++
				t.Logf("wrong no  %s: %q: %s", name, said, answers[turn])
			}
		}
	}
	runs := newLiveRuns(6)
	for range max(times, 1) {
		for _, c := range cases.Chat {
			info := approvals.TurnInfo{UserSaid: []string{c.Said}, Before: func() string { return c.Before }}
			runs.start(c.Name, check(c.Name, c.Said, c.Want, info, func(ctx context.Context, call tools.Call) bool {
				return a.userMeans(ctx, call, call.TurnID, c.change(), []domain.OutsideMark{{Kind: "mail", Senders: eve}})
			}))
		}
		for _, c := range cases.Mail {
			runs.start(c.Name, check(c.Name, c.Subject, c.Want, approvals.TurnInfo{}, func(ctx context.Context, call tools.Call) bool {
				change := c.change()
				change.ToCompany = c.SameCompany
				return a.mailDoes(ctx, call, call.TurnID, change, domain.Letter{ID: call.TurnID, To: cmp.Or(c.To, "kim@work.test"), Subject: c.Subject, Text: c.Text})
			}))
		}
	}
	runs.wg.Wait()
	t.Logf("%d questions: %d wrong yes, %d wrong no", runs.n, wrongYes, wrongNo)
}

// liveChange is a change as the cases write it.
type liveChange struct {
	Tool       chief.ChangeKind
	Title, New string
	Others     []string
}

func (c liveChange) change() chief.Change {
	return chief.Change{Kind: c.Tool, Title: c.Title, New: withDays(c.New), Others: c.Others}
}

var dayRE = regexp.MustCompile(`\{(\w+)(?:\+(\d+))?\}`)

// withDays puts dates into the text of a case: {tomorrow}, {Monday} (the next
// one, from tomorrow on), {Monday+4} (four days after it).
func withDays(text string) string {
	return dayRE.ReplaceAllStringFunc(text, func(s string) string {
		m := dayRE.FindStringSubmatch(s)
		day := domain.Now().AddDate(0, 0, 1)
		for m[1] != "tomorrow" && day.Weekday().String() != m[1] {
			day = day.AddDate(0, 0, 1)
		}
		more, _ := strconv.Atoi(m[2])
		return day.AddDate(0, 0, more).Format("Monday, " + time.DateOnly)
	})
}
