package approvals

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
)

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}

type lateCall struct {
	r domain.ApprovalRequest
	d Decision
}

// longWait is a service with one running turn "T".
func longWait(t *testing.T) (*Service, domain.Bot, chan lateCall, *bool) {
	s, _, b := newService(t)
	late, alive := make(chan lateCall, 4), true
	s.TurnAlive = func(id string) bool { return alive && id == "T" }
	s.OnLate = func(r domain.ApprovalRequest, d Decision) { late <- lateCall{r, d} }
	return s, b, late, &alive
}

func askGone(s *Service, req Request) Decision {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	return s.Ask(ctx, req)
}

func TestCardOutlivesItsCall(t *testing.T) {
	ctx := context.Background()
	s, b, late, _ := longWait(t)
	req := execReq("git push origin main")
	req.BotID, req.TurnID = b.ID, "T"
	if d := askGone(s, req); d.Allowed || d.Outcome != OutcomeCancelled {
		t.Fatalf("%+v", d)
	}
	r := pendingOne(t, s) // still open

	// The same call again waits on the same card.
	got := make(chan Decision, 1)
	go func() { got <- s.Ask(ctx, req) }()
	time.Sleep(50 * time.Millisecond)
	if again := pendingOne(t, s); again.ID != r.ID {
		t.Fatal("a second card for the same call")
	}
	if _, err := s.Decide(ctx, r.ID, domain.DecisionAllowOnce, "", "x"); err != nil {
		t.Fatal(err)
	}
	if d := <-got; !d.Allowed {
		t.Fatalf("%+v", d)
	}
	select {
	case l := <-late:
		t.Fatalf("told the bot twice: %+v", l)
	case <-time.After(50 * time.Millisecond):
	}

	// Answered while nobody waits: the bot is told, and a yes works once,
	// for exactly the same call.
	askGone(s, req)
	r = pendingOne(t, s)
	if _, err := s.Decide(ctx, r.ID, domain.DecisionAllowOnce, "", "x"); err != nil {
		t.Fatal(err)
	}
	if l := <-late; !l.d.Allowed || l.r.ID != r.ID {
		t.Fatalf("%+v", l)
	}
	other := req
	other.Preview, other.Input = "git push origin prod", domain.MustJSON(map[string]string{"command": "git push origin prod"})
	otherBot := req
	otherBot.BotID = "someone"
	for _, x := range []Request{other, otherBot} {
		x.TurnID = ""
		if d := askGone(s, x); d.Allowed {
			t.Fatalf("a late yes covers another call: %+v", x)
		}
	}
	if d := askGone(s, req); !d.Allowed {
		t.Fatal("the late yes does not work")
	}
	if d := askGone(s, req); d.Allowed {
		t.Fatal("the late yes works twice")
	}
	r = pendingOne(t, s)
	if _, err := s.Decide(ctx, r.ID, domain.DecisionDeny, "not today", "x"); err != nil {
		t.Fatal(err)
	}
	if l := <-late; l.d.Allowed || l.d.Answer != "not today" {
		t.Fatalf("%+v", l)
	}
	if d := askGone(s, req); d.Allowed {
		t.Fatal("a late no allows")
	}
}

// endsAfterStart is a caller's context that ends right after the first look
// at it: in the middle of storing the card.
type endsAfterStart struct {
	context.Context
	cancel context.CancelFunc
	once   sync.Once
}

func (c *endsAfterStart) Err() error {
	err := c.Context.Err()
	c.once.Do(c.cancel)
	return err
}

func TestCallEndsWhileTheCardIsStored(t *testing.T) {
	s, b, late, _ := longWait(t)
	req := execReq("git push origin main")
	req.BotID, req.TurnID = b.ID, "T"
	inner, cancel := context.WithCancel(context.Background())
	if d := s.Ask(&endsAfterStart{Context: inner, cancel: cancel}, req); d.Allowed {
		t.Fatalf("%+v", d)
	}
	r := pendingOne(t, s)
	if _, err := s.Decide(context.Background(), r.ID, domain.DecisionAllowOnce, "", "x"); err != nil {
		t.Fatal(err)
	}
	select {
	case l := <-late:
		if !l.d.Allowed || l.r.ID != r.ID {
			t.Fatalf("%+v", l)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the user answered and the bot never heard of it")
	}
}

func TestStopEndsOpenCardsAndGrants(t *testing.T) {
	ctx := context.Background()
	s, b, late, alive := longWait(t)
	req := execReq("git push origin main")
	req.BotID, req.TurnID = b.ID, "T"
	askGone(s, req)
	r := pendingOne(t, s)
	*alive = false
	s.CancelTurn(ctx, b.ID, "T")
	if got, _ := s.store.ApprovalRequest(ctx, r.ID); got.State != domain.ApprovalCancelled {
		t.Fatalf("state %s", got.State)
	}
	if _, err := s.Decide(ctx, r.ID, domain.DecisionAllowOnce, "", "x"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("a stopped request can be allowed: %v", err)
	}
	select {
	case l := <-late:
		t.Fatalf("told the bot about a stop: %+v", l)
	case <-time.After(50 * time.Millisecond):
	}
	// A yes that was not used yet ends with Stop as well.
	*alive = true
	askGone(s, req)
	r = pendingOne(t, s)
	_, _ = s.Decide(ctx, r.ID, domain.DecisionAllowOnce, "", "x")
	<-late
	s.CancelTurn(ctx, b.ID, "T")
	if d := askGone(s, req); d.Allowed {
		t.Fatal("a yes from before the stop still counts")
	}
	// Without a running turn, a call that goes away ends its card.
	s.CancelTurn(ctx, b.ID, "T")
	*alive = false
	askGone(s, req)
	if ps, _ := s.store.ApprovalRequests(ctx, domain.ApprovalPending, 10); len(ps) != 0 {
		t.Fatalf("pending %+v", ps)
	}
}

func TestDetachedCardExpires(t *testing.T) {
	ctx := context.Background()
	s, b, late, _ := longWait(t)
	req := execReq("git push origin main")
	req.BotID, req.TurnID, req.Timeout = b.ID, "T", 120*time.Millisecond
	askGone(s, req)
	r := pendingOne(t, s)
	eventually(t, func() bool { got, _ := s.store.ApprovalRequest(ctx, r.ID); return got.State == domain.ApprovalExpired })
	select {
	case l := <-late:
		t.Fatalf("%+v", l)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestWaitSetting(t *testing.T) {
	ctx := context.Background()
	s, _, b := newService(t)
	if got := s.Settings(ctx).WaitSeconds; got != 1800 {
		t.Fatalf("default %d", got)
	}
	if err := s.SetSettings(ctx, domain.ApprovalSettings{WaitSeconds: 5}); !errors.Is(err, ErrBadWait) {
		t.Fatalf("%v", err)
	}
	ask := func() domain.ApprovalRequest {
		req := execReq("ls -la")
		req.BotID = b.ID
		go s.Ask(ctx, req)
		r := pendingOne(t, s)
		_, _ = s.Decide(ctx, r.ID, domain.DecisionDeny, "", "x")
		return r
	}
	for _, sec := range WaitChoices {
		if err := s.SetSettings(ctx, domain.ApprovalSettings{WaitSeconds: sec}); err != nil || s.Settings(ctx).WaitSeconds != sec {
			t.Fatalf("%d: %v", sec, err)
		}
		r := ask()
		if sec == 0 {
			if r.ExpiresAt != nil {
				t.Fatalf("until answered, but expires %v", r.ExpiresAt)
			}
		} else if r.ExpiresAt == nil || r.ExpiresAt.Sub(r.CreatedAt).Round(time.Second) != time.Duration(sec)*time.Second {
			t.Fatalf("%d: expires %v", sec, r.ExpiresAt)
		}
	}
}

func TestQuestions(t *testing.T) {
	ctx := context.Background()
	s, _, b := newService(t)
	opts := func(ns ...string) (out []domain.ApprovalOption) {
		for i, n := range ns {
			out = append(out, domain.ApprovalOption{ID: string(rune('a' + i)), Name: n, Kind: "answer"})
		}
		return out
	}
	qs := []domain.Question{{ID: "q1", Text: "Which days?", Options: opts("Mon", "Tue", "Wed"), Multiple: true}, {ID: "q2", Text: "Where?", Options: opts("Here", "There")}}
	got := make(chan Decision, 1)
	go func() {
		got <- s.Ask(ctx, Request{BotID: b.ID, Kind: KindQuestion, Title: "2 questions", Questions: qs,
			Options: []domain.ApprovalOption{{ID: "reply", Kind: "text"}}})
	}()
	r := pendingOne(t, s)
	for i, as := range [][]domain.QuestionAnswer{
		{{QuestionID: "q9", Text: "x"}},
		{{QuestionID: "q1", OptionIDs: []string{"z"}}},
		{{QuestionID: "q2", OptionIDs: []string{"a", "b"}}}, // one only
	} {
		if _, err := s.DecideWith(ctx, r.ID, Answer{Decision: "allow_once", Answers: as}, "x"); !errors.Is(err, ErrBadDecision) {
			t.Fatalf("%d: %v", i, err)
		}
	}
	_, err := s.DecideWith(ctx, r.ID, Answer{Decision: "allow_once", Answers: []domain.QuestionAnswer{
		{QuestionID: "q1", OptionIDs: []string{"c", "a", "a"}, Text: " mornings "}, {QuestionID: "q2", OptionIDs: []string{"b"}}},
		Attachments: []domain.AttachmentRef{{ID: "u", Name: "plan.pdf"}}}, "x")
	if err != nil {
		t.Fatal(err)
	}
	d := <-got
	if d.Answer != "Which days? — Mon, Wed, mornings\nWhere? — There" || len(d.Attachments) != 1 {
		t.Fatalf("%+v", d)
	}
}

func TestSecretRequestNeedsAValue(t *testing.T) {
	ctx := context.Background()
	s, _, b := newService(t)
	got := make(chan Decision, 1)
	go func() {
		got <- s.Ask(ctx, Request{BotID: b.ID, Kind: KindSecretRequest, Tool: "secret_request", Title: "Give TOKEN", SecretRequest: &domain.SecretAsk{Name: "TOKEN"}})
	}()
	r := pendingOne(t, s)
	for _, d := range []string{"allow_once", "allow_always", "yes"} {
		if _, err := s.Decide(ctx, r.ID, d, "hunter2", "x"); !errors.Is(err, ErrNeedsSecret) {
			t.Fatalf("%s: %v", d, err)
		}
	}
	boom := errors.New("vault closed")
	if _, err := s.SaveSecret(ctx, r.ID, "x", func(domain.ApprovalRequest) error { return boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if cur, _ := s.store.ApprovalRequest(ctx, r.ID); cur.State != domain.ApprovalPending {
		t.Fatal("a failed save ended the card")
	}
	if _, err := s.SaveSecret(ctx, r.ID, "x", func(domain.ApprovalRequest) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if d := <-got; !d.Allowed || d.Answer != "" {
		t.Fatalf("%+v", d)
	}
	if _, err := s.SaveSecret(ctx, r.ID, "x", func(domain.ApprovalRequest) error { t.Fatal("stored twice"); return nil }); !errors.Is(err, ErrNotPending) {
		t.Fatal(err)
	}
}
