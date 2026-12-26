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

// Waiting for a person. The bot's call blocks here. Three things can end it:
// an answer, the end of the waiting time, or the caller going away.
//
// The caller can go away while the turn still runs: agents give up on a
// slow tool call after some minutes, also with progress messages (D33), and
// a shell command has a time limit of its own. The card then stays open
// ("detached"). If the bot makes the same call again, it waits on the same
// card. If the user answers first, the bot is told in a message, and a yes
// is kept as a grant: the next call with exactly the same input goes
// through once, within grantTime.

// ErrBadWait is returned for a waiting time that is not one of WaitChoices.
var ErrBadWait = errors.New("a card can wait 30 minutes, 2, 8 or 24 hours, or until it is answered")

// SettingWait is the settings key for how long a card waits, in seconds.
const SettingWait = "approval_wait_seconds"

// WaitChoices are the waiting times a user can set; 0 = until answered.
var WaitChoices = []int64{1800, 7200, 28800, 86400, 0}

// How often finishWaiter tries, and the pause in between.
const (
	finishTries = 5
	finishPause = time.Second
)

// grantTime is how long a late yes can be used.
const grantTime = 30 * time.Minute

type waiter struct {
	id, key, turnID string
	req             domain.ApprovalRequest
	expires         time.Time // zero = no limit
	ch              chan Decision
	// back is closed when a call waits on the card again; nil while the
	// first call waits (then no goroutine of waitDetached runs).
	back chan struct{}
}

type grant struct {
	d               Decision
	botID, threadID string
	until           time.Time
}

// Settings returns the user's approval settings.
func (s *Service) Settings(ctx context.Context) domain.ApprovalSettings {
	return domain.ApprovalSettings{WaitSeconds: int64(s.waitTime(ctx) / time.Second), EndChoices: EndChoices()}
}

// SetSettings stores the user's approval settings. Cards that wait already
// keep their time.
func (s *Service) SetSettings(ctx context.Context, in domain.ApprovalSettings) error {
	if !slices.Contains(WaitChoices, in.WaitSeconds) {
		return ErrBadWait
	}
	return s.store.SetSetting(ctx, SettingWait, strconv.FormatInt(in.WaitSeconds, 10))
}

// waitTime is how long a card waits; 0 = until it is answered.
func (s *Service) waitTime(ctx context.Context) time.Duration {
	v, err := s.store.Setting(ctx, SettingWait)
	if err == nil && v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && slices.Contains(WaitChoices, n) {
			return time.Duration(n) * time.Second
		}
	}
	return s.DefaultTimeout
}

// describe fills in what the card says about the request.
func (s *Service) describe(ctx context.Context, ar *domain.ApprovalRequest, req Request) {
	ar.Reason, ar.Because, ar.Changes = CleanReason(req.Reason), req.Because, req.Changes
	ar.Questions, ar.SecretRequest, ar.Editable = req.Questions, req.SecretRequest, req.Editable
	ar.Review, ar.Outside = req.Review, req.Outside
	if req.Kind == KindQuestion || req.Kind == KindSecretRequest {
		return
	}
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
	// The standard choice is the one an old client makes; it is first, and
	// the others follow from narrow to wide.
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

// requestKey names a call by what it does: two calls with the same key are
// the same action of the same bot. Words that only explain the call are left
// out, because a bot writes them anew each time. What stands in the files that a
// command starts belongs to it: another script is another action.
// The preview counts as it stands on the card, because a late yes is made from
// the stored request.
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
		input, _ = json.Marshal(v) // sorted keys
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

// reattach finds the open card of the same call and takes it over.
func (s *Service) reattach(key string) *waiter {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.waiters {
		if w.key == key && w.back != nil {
			close(w.back)
			w.back = nil
			return w
		}
	}
	return nil
}

func (s *Service) forget(id string) {
	s.mu.Lock()
	delete(s.waiters, id)
	s.mu.Unlock()
}

// deliver hands a decision to whoever waits on the card.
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

// expiry returns a channel that fires when the card ends (nil = never).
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
		if w.turnID == "" || !s.Engine.TurnAlive(w.turnID) {
			return s.finishWaiter(w, domain.ApprovalCancelled)
		}
		back := make(chan struct{})
		s.mu.Lock()
		w.back = back
		s.mu.Unlock()
		go s.waitDetached(w, back)
		return Decision{Allowed: false, Outcome: OutcomeCancelled, RequestID: w.id}
	}
}

// waitDetached waits on a card whose call went away, until it ends or a
// call waits on it again (back is closed).
func (s *Service) waitDetached(w *waiter, back <-chan struct{}) {
	expired, stop := w.expiry()
	defer stop()
	select {
	case <-back:
	case <-expired:
		select {
		case <-back: // the new call watches the time itself
			return
		default:
		}
		// finishWaiter returns the answer of a person who was as fast.
		s.late(w, s.finishWaiter(w, domain.ApprovalExpired))
	case d := <-w.ch:
		s.mu.Lock()
		select {
		case <-back:
			w.ch <- d // the new call takes it
			s.mu.Unlock()
			return
		default:
		}
		delete(s.waiters, w.id)
		s.mu.Unlock()
		s.late(w, d)
	}
}

// late gives a bot the answer to a call that no longer waits.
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

// finishWaiter ends a request on timeout or cancel. If a person decided at
// the same moment, their decision wins: it is on its way to w.ch.
func (s *Service) finishWaiter(w *waiter, state domain.ApprovalState) Decision {
	defer s.forget(w.id)
	for try := 1; ; try++ {
		_, err := s.resolve(context.Background(), w.id, state, "", Decision{}, nil)
		if err != nil && !errors.Is(err, ErrNotPending) {
			// The card is still open in the apps, so somebody has to wait for it.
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

// --- answers to questions ---

// questionAnswer turns what a client sent into the answer of a question:
// the text kept on the request and, when the card has Questions, the answer
// to each of them.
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
			answer = "" // only files
		}
		return answer, nil, nil
	}
	answers := in.Answers
	if len(answers) == 0 {
		// An old client, or Telegram: one option, or free text for all.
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

// AnswersText writes answers for people and for the bot.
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
