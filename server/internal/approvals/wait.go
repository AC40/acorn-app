package approvals

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
)

var ErrBadWait = errors.New("a card can wait 30 minutes, 2, 8 or 24 hours, or until it is answered")

const SettingWait = "approval_wait_seconds"

var WaitChoices = []int64{1800, 7200, 28800, 86400, 0}

const (
	finishTries = 5
	finishPause = time.Second
)

const grantTime = 30 * time.Minute

type waiter struct {
	id, key    string
	turns      []string
	req        domain.ApprovalRequest
	expires    time.Time
	ch         chan Decision
	reattached chan struct{}
}

func (w *waiter) detachLocked() <-chan struct{} {
	w.reattached = make(chan struct{})
	return w.reattached
}

func (w *waiter) reattachLocked() bool {
	if w.reattached == nil {
		return false
	}
	close(w.reattached)
	w.reattached = nil
	return true
}

type grant struct {
	d               Decision
	botID, threadID string
	until           time.Time
}

func (s *Service) Settings(ctx context.Context) domain.ApprovalSettings {
	return domain.ApprovalSettings{WaitSeconds: int64(s.waitTime(ctx) / time.Second), EndChoices: EndChoices()}
}

func (s *Service) SetSettings(ctx context.Context, in domain.ApprovalSettings) error {
	if !slices.Contains(WaitChoices, in.WaitSeconds) {
		return ErrBadWait
	}
	return s.store.SetSetting(ctx, SettingWait, strconv.FormatInt(in.WaitSeconds, 10))
}

func (s *Service) waitTime(ctx context.Context) time.Duration {
	v, err := s.store.Setting(ctx, SettingWait)
	if err == nil && v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && slices.Contains(WaitChoices, n) {
			return time.Duration(n) * time.Second
		}
	}
	return s.DefaultTimeout
}

func (s *Service) describe(ctx context.Context, ar *domain.ApprovalRequest, req Request) {
	ar.Reason, ar.Because, ar.Changes = CleanReason(req.Reason), req.Because, req.Changes
	ar.Questions, ar.SecretRequest, ar.Editable = req.Questions, req.SecretRequest, req.Editable
	ar.Review, ar.Outside = req.Review, req.Outside
	if req.Kind == KindQuestion || req.Kind == KindSecretRequest {
		return
	}
	ar.ShownInFull = domain.Ptr(ShownInFull(req))
	ar.Summary, ar.Warnings = Summary(req), append(Warnings(req), req.Notes...)
	if !offers(*ar, domain.DecisionAllowAlways) {
		return
	}
	rules, err := s.rulesFor(ctx, requestOf(*ar))
	if err != nil {
		return
	}
	var choices []choice
	choices, ar.NoRule = allowChoices(*ar, rules)
	for _, c := range choices {
		if c.standard {
			ar.RuleChoices = append([]domain.RuleChoice{c.RuleChoice}, ar.RuleChoices...)
		} else {
			ar.RuleChoices = append(ar.RuleChoices, c.RuleChoice)
		}
	}
	if len(ar.RuleChoices) > 0 {
		ar.EndChoices = s.endChoicesOf(ctx, *ar)
	}
}

func requestKey(req Request) string {
	input := []byte(req.Input)
	var v any
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	if dec.Decode(&v) == nil {
		if m, ok := v.(map[string]any); ok && req.Kind == KindExecute && req.Server == "" {
			for _, k := range []string{"description", "justification", "reason", "timeout"} {
				delete(m, k)
			}
		}
		input, _ = json.Marshal(v)
	}
	h := sha256.New()
	for _, part := range []string{req.BotID, req.ThreadID, req.Kind, req.Server, req.Tool, Visible(req.Preview), string(input), req.ScriptsKey} {
		fmt.Fprintf(h, "%d:%s|", len(part), part)
	}
	if req.Kind == KindQuestion || (req.Preview == "" && len(req.Input) == 0) {
		fmt.Fprintf(h, "%s", req.Title)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) takeGrant(key string) (Decision, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.grants[key]
	delete(s.grants, key)
	return g.d, ok && time.Now().Before(g.until)
}

func (s *Service) reattach(key, turnID string) *waiter {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.waiters {
		if w.key == key && w.reattachLocked() {
			if !slices.Contains(w.turns, turnID) {
				w.turns = append(w.turns, turnID)
			}
			return w
		}
	}
	return nil
}

func (s *Service) waitedIn(id, turnID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.waiters[id]
	return w != nil && slices.Contains(w.turns, turnID)
}

func (s *Service) forget(id string) {
	s.mu.Lock()
	delete(s.waiters, id)
	s.mu.Unlock()
}

func (s *Service) deliver(id string, d Decision) {
	s.mu.Lock()
	w := s.waiters[id]
	s.mu.Unlock()
	if w != nil {
		select {
		case w.ch <- d:
		default:
		}
	}
}

func (w *waiter) expiry() (<-chan time.Time, func()) {
	if w.expires.IsZero() {
		return nil, func() {}
	}
	t := time.NewTimer(time.Until(w.expires))
	return t.C, func() { t.Stop() }
}

func (s *Service) wait(ctx context.Context, w *waiter) Decision {
	expired, stop := w.expiry()
	defer stop()
	select {
	case d := <-w.ch:
		s.forget(w.id)
		return d
	case <-expired:
		return s.finishWaiter(w, domain.ApprovalExpired)
	case <-ctx.Done():
		if !slices.ContainsFunc(w.turns, func(id string) bool { return id != "" && s.Engine.TurnAlive(id) }) {
			return s.finishWaiter(w, domain.ApprovalCancelled)
		}
		s.mu.Lock()
		reattached := w.detachLocked()
		s.mu.Unlock()
		go s.waitDetached(w, reattached)
		return Decision{Allowed: false, Outcome: OutcomeCancelled, RequestID: w.id}
	}
}

func (s *Service) waitDetached(w *waiter, reattached <-chan struct{}) {
	expired, stop := w.expiry()
	defer stop()
	select {
	case <-reattached:
	case <-expired:
		select {
		case <-reattached:
			return
		default:
		}
		s.late(w, s.finishWaiter(w, domain.ApprovalExpired))
	case d := <-w.ch:
		s.mu.Lock()
		select {
		case <-reattached:
			w.ch <- d
			s.mu.Unlock()
			return
		default:
		}
		delete(s.waiters, w.id)
		s.mu.Unlock()
		s.late(w, d)
	}
}

func (s *Service) late(w *waiter, d Decision) {
	if d.Outcome == OutcomeCancelled || d.Outcome == OutcomeExpired {
		return
	}
	if d.Allowed && w.req.Kind != KindQuestion && w.req.Kind != KindSecretRequest {
		s.mu.Lock()
		for k, g := range s.grants {
			if time.Now().After(g.until) {
				delete(s.grants, k)
			}
		}
		s.grants[w.key] = grant{d: d, botID: w.req.BotID, threadID: w.req.ThreadID, until: time.Now().Add(grantTime)}
		s.mu.Unlock()
	}
	s.Engine.LateDecision(w.req, d)
}

func (s *Service) finishWaiter(w *waiter, state domain.ApprovalState) Decision {
	defer s.forget(w.id)
	for try := 1; ; try++ {
		_, err := s.resolve(context.Background(), w.id, state, "", Decision{}, nil)
		if err != nil && !errors.Is(err, ErrNotPending) {
			s.log.Error("approvals: end a card", "try", try, "err", err)
		}
		if err == nil || try == finishTries {
			return Decision{Outcome: string(state), RequestID: w.id}
		}
		select {
		case d := <-w.ch:
			return d
		case <-time.After(finishPause):
		}
	}
}

func questionAnswer(r domain.ApprovalRequest, in Answer) (string, []domain.QuestionAnswer, error) {
	if len(r.Questions) == 0 {
		answer := in.Decision
		if in.Note != "" {
			answer = in.Note
			if in.Decision != "" && in.Decision != domain.DecisionAllowOnce {
				answer = in.Decision + ": " + in.Note
			}
		}
		if len(in.Attachments) > 0 && in.Note == "" && answer == domain.DecisionAllowOnce {
			answer = ""
		}
		return answer, nil, nil
	}
	answers := in.Answers
	if len(answers) == 0 {
		a := domain.QuestionAnswer{QuestionID: r.Questions[0].ID, Text: in.Note}
		if hasOption(r.Questions[0], in.Decision) {
			a.OptionIDs = []string{in.Decision}
		}
		if len(r.Questions) > 1 && len(a.OptionIDs) == 0 {
			return in.Note, nil, nil
		}
		answers = []domain.QuestionAnswer{a}
	}
	var clean []domain.QuestionAnswer
	for _, a := range answers {
		i := slices.IndexFunc(r.Questions, func(q domain.Question) bool { return q.ID == a.QuestionID })
		if i < 0 {
			return "", nil, ErrBadDecision
		}
		q := r.Questions[i]
		var ids []string
		for _, id := range a.OptionIDs {
			if !hasOption(q, id) {
				return "", nil, ErrBadDecision
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 1 && !q.Multiple {
			return "", nil, ErrBadDecision
		}
		a.OptionIDs, a.Text = ids, strings.TrimSpace(a.Text)
		if len(ids) > 0 || a.Text != "" {
			clean = append(clean, a)
		}
	}
	return AnswersText(r.Questions, clean), clean, nil
}

func hasOption(q domain.Question, id string) bool {
	return slices.ContainsFunc(q.Options, func(o domain.ApprovalOption) bool { return o.ID == id })
}

func AnswersText(qs []domain.Question, as []domain.QuestionAnswer) string {
	var lines []string
	for _, q := range qs {
		var parts []string
		for _, a := range as {
			if a.QuestionID != q.ID {
				continue
			}
			for _, o := range q.Options {
				if slices.Contains(a.OptionIDs, o.ID) {
					parts = append(parts, o.Name)
				}
			}
			if a.Text != "" {
				parts = append(parts, a.Text)
			}
		}
		text := strings.Join(parts, ", ")
		if len(qs) == 1 {
			return text
		}
		if text == "" {
			text = "(no answer)"
		}
		lines = append(lines, q.Text+" — "+text)
	}
	return strings.Join(lines, "\n")
}
