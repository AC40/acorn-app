package store

import (
	"context"
	"errors"
	"testing"

	"acorn/internal/domain"
)

func newRequest(t *testing.T, s *Store, id string, state domain.ApprovalState) domain.ApprovalRequest {
	t.Helper()
	r := domain.ApprovalRequest{ID: id, BotID: "b", ThreadID: "t", Title: "Run ls", Kind: "execute",
		Risk: domain.RiskMedium, State: state, CreatedAt: domain.Now()}
	if err := s.CreateApprovalRequest(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

// A rule without conditions matches every request, so an allow rule must not
// lose its conditions when they cannot be read.
func TestDamagedRuleIsAnError(t *testing.T) {
	ctx := context.Background()
	for _, match := range []string{`{"kind":"fet`, ``} {
		s := openTest(t)
		r := domain.ApprovalRule{ID: "r1", Match: domain.RuleMatch{Kind: "fetch"}, Action: domain.ActionAllow, CreatedAt: domain.Now()}
		if err := s.CreateRule(ctx, r); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE approval_rules SET match = ?`, match); err != nil {
			t.Fatal(err)
		}
		if l, err := s.Rules(ctx); err == nil {
			t.Fatalf("match %q was read as %+v", match, l)
		}
		if _, err := s.Rule(ctx, "r1"); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("match %q: %v", match, err)
		}
	}
}

func TestApprovalRequestResolveOnce(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := domain.Now()
	r := newRequest(t, s, "a1", domain.ApprovalPending)
	r.State = domain.ApprovalAllowed
	r.DecidedAt = &now
	if err := s.ResolveApprovalRequest(ctx, r, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveApprovalRequest(ctx, r, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second resolve: %v", err)
	}
	got, err := s.ApprovalRequest(ctx, r.ID)
	if err != nil || got.State != domain.ApprovalAllowed || got.Options == nil || got.ExpiresAt != nil {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestExpireStaleApprovalsEndsAllThatWait(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	for range 1001 {
		newRequest(t, s, domain.NewID(), domain.ApprovalPending)
	}
	newRequest(t, s, "answered", domain.ApprovalDenied)
	at := domain.Now()
	stale, err := s.ExpireStaleApprovals(ctx, at)
	if err != nil || len(stale) != 1001 || stale[0].State != domain.ApprovalCancelled || !stale[0].DecidedAt.Equal(at) {
		t.Fatalf("%d %v", len(stale), err)
	}
	if left, err := s.ApprovalRequests(ctx, domain.ApprovalPending, 10); err != nil || len(left) != 0 {
		t.Fatalf("%d still wait, %v", len(left), err)
	}
	if r, err := s.ApprovalRequest(ctx, "answered"); err != nil || r.State != domain.ApprovalDenied {
		t.Fatalf("%+v %v", r, err)
	}
}

// Cards that an older Acorn stored have their details in another order or
// with fields this one does not know. They can be answered all the same, and
// only once.
func TestCardsOfAnOlderAcornCanChangeOnce(t *testing.T) {
	ctx := context.Background()
	at := domain.Now()
	by := domain.DecidedByReviewer
	for name, c := range map[string]struct {
		state domain.ApprovalState
		do    func(s *Store) (domain.ApprovalRequest, error)
		ok    func(r domain.ApprovalRequest) bool
		wrong domain.ApprovalState // a state in which it is refused
		again bool
	}{
		"overrule": {domain.ApprovalDenied, func(s *Store) (domain.ApprovalRequest, error) { return s.Overrule(ctx, "a", "Mac", at) },
			func(r domain.ApprovalRequest) bool {
				return r.State == domain.ApprovalAllowed && r.OverruledBy == "Mac"
			}, domain.ApprovalPending, false},
		"ask again": {domain.ApprovalExpired, func(s *Store) (domain.ApprovalRequest, error) { return s.MarkAskedAgain(ctx, "a", at) },
			func(r domain.ApprovalRequest) bool { return r.AskedAgainAt != nil && r.AskedAgainAt.Equal(at) }, domain.ApprovalPending, false},
		"review": {domain.ApprovalPending, func(s *Store) (domain.ApprovalRequest, error) {
			return s.SetReview(ctx, "a", domain.ApprovalReview{Decision: "deny", Reason: "Odd."})
		}, func(r domain.ApprovalRequest) bool { return r.Review != nil && r.Review.Reason == "Odd." }, domain.ApprovalDenied, true},
	} {
		s := openTest(t)
		newRequest(t, s, "a", c.state)
		if _, err := s.db.ExecContext(ctx, `UPDATE approval_requests SET decided_by = ?, details = '{"gone":1, "summary":"Lists files"}'`, by); err != nil {
			t.Fatal(err)
		}
		if _, err := c.do(s); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r, err := s.ApprovalRequest(ctx, "a"); err != nil || !c.ok(r) || r.Summary != "Lists files" {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
		if _, err := c.do(s); !c.again && !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s a second time: %v", name, err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE approval_requests SET state = ?, details = '{}'`, c.wrong); err != nil {
			t.Fatal(err)
		}
		if _, err := c.do(s); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s of a card that is %s: %v", name, c.wrong, err)
		}
	}
}
