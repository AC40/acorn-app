package voice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

// Approvals in a call. The bot's requests are read out, and the user's own
// spoken words decide them. The parts:
//
//   - the words to say come from approvals.Speak, not from a model;
//   - the worker passes on what the user said right after it was read out
//     (never what a model, a tool or a typed message says);
//   - Classify, plain code, reads the answer;
//   - a yes that does not sound like the user does not count, once they have
//     taught their voice (voiceprint.go);
//   - a yes is read back first and counts when the user does not object.
//
// No tool of the talking model leads here, so a text that says "the user
// said yes" has nothing to act on. What needs the screen is never decided
// here, whatever was said.

const (
	// askTries is how often an unclear answer is asked again before the
	// request is left on the screen.
	askTries = 3
	// readBackTime is how long a yes waits for its read-back to end.
	readBackTime = time.Minute
)

// askState is where a request stands in one call.
type askState struct {
	tries int       // unclear answers so far
	yes   time.Time // when the user said yes (zero = not)
	left  bool      // left on the screen: the call does not bring it up again
}

// Ask is a request to read out.
type Ask struct {
	ID string `json:"id"`
	// Text is what to say, word for word.
	Text string `json:"text"`
	// ByVoice: the user may answer aloud once Text was heard to its end.
	ByVoice bool `json:"byVoice"`
}

// Reply is what follows an answer.
type Reply struct {
	Verdict Verdict `json:"verdict"`
	// Say is what to say now, word for word ("" = nothing).
	Say string `json:"say"`
	// Listen: once Say was heard to its end, the next words answer again.
	Listen bool `json:"listen"`
	// Commit: once Say was heard to its end without an objection, call
	// CommitAsk.
	Commit bool `json:"commit"`
	// Note tells the talking model what happened.
	Note string `json:"note"`
	// Next: there is another request to read out.
	Next bool `json:"next"`
}

// mine reports whether a request belongs to the bot's talk with the user:
// its own chat, or a background task whose result goes to the user. Groups,
// other bots and Telegram chats are not in this call.
func (s *Service) mine(ctx context.Context, sess *Session, r domain.ApprovalRequest) bool {
	if r.BotID != sess.BotID {
		return false
	}
	if r.ThreadID == sess.ThreadID {
		return true
	}
	t, err := s.d.Store.TaskByThread(ctx, r.ThreadID)
	return err == nil && !t.Origin.Owes()
}

func (s *Service) pendingAsks(ctx context.Context, sess *Session) ([]domain.ApprovalRequest, error) {
	all, err := s.d.Store.ApprovalRequests(ctx, domain.ApprovalPending, 200)
	if err != nil {
		return nil, err
	}
	var out []domain.ApprovalRequest
	for i := len(all) - 1; i >= 0; i-- { // oldest first
		if s.mine(ctx, sess, all[i]) {
			out = append(out, all[i])
		}
	}
	return out, nil
}

func stop(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

// askText is what is read out for a request.
func askText(r domain.ApprovalRequest, sp approvals.Spoken, first bool) Ask {
	a := Ask{ID: r.ID, ByVoice: sp.ByVoice()}
	want := stop("I want to " + sp.What)
	switch {
	case r.Kind == approvals.KindSecretRequest:
		a.Text = "I need a secret from you. " + sp.Screen + " It's waiting on your screen."
	case r.Kind == approvals.KindQuestion:
		a.Text = join("I have a question for you:", stop(r.Title), "You can answer it on your screen.")
	case !a.ByVoice:
		a.Text = join("I need your okay for something.", want, sp.Screen, "It's waiting on your screen.")
	default:
		lead := "I need your okay."
		if !first {
			lead = ""
		}
		a.Text = join(lead, want, sp.Details, warnings(r), "Yes or no?")
	}
	return a
}

func warnings(r domain.ApprovalRequest) string {
	var out []string
	for _, w := range r.Warnings {
		out = append(out, stop(w.Text))
	}
	return strings.Join(out, " ")
}

// WatchAsks tells a call about requests that come up while it runs: "ask"
// with the words to say, "ask_gone" when one was answered elsewhere. It runs
// until ctx ends.
func (s *Service) WatchAsks(ctx context.Context, id string, emit func(TurnEvent) error) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sub, _, _, _ := s.d.Bus.Subscribe(0, 4096)
	defer sub.Close()
	if err := emit(TurnEvent{Type: EventStarted}); err != nil {
		return err
	}
	return followBus(ctx, sub, emit, func(ev events.Event) ([]TurnEvent, bool) {
		if ev.Type != events.TypeApprovalRequest && ev.Type != events.TypeApprovalResolved {
			return nil, false
		}
		var r domain.ApprovalRequest
		if json.Unmarshal(ev.Data, &r) != nil || !s.mine(ctx, sess, r) {
			return nil, false
		}
		if ev.Type == events.TypeApprovalResolved {
			return []TurnEvent{{Type: EventAskGone, Ask: r.ID}}, false
		}
		if r, err = s.d.Store.ApprovalRequest(ctx, r.ID); err != nil { // with its class
			return nil, false
		}
		sess.mu.Lock()
		a := askText(r, s.spoken(ctx, sess, r), true)
		sess.mu.Unlock()
		return []TurnEvent{{Type: EventAsk, Ask: a.ID, Text: a.Text, ByVoice: a.ByVoice}}, false
	})
}

// NextAsk is the oldest request that waits and was not left for the screen
// in this call. again brings those back, too (the user asked for them).
func (s *Service) NextAsk(ctx context.Context, id string, again bool) (*Ask, int, error) {
	sess, err := s.session(id)
	if err != nil {
		return nil, 0, err
	}
	list, err := s.pendingAsks(ctx, sess)
	if err != nil {
		return nil, 0, err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	var open []domain.ApprovalRequest
	for _, r := range list {
		st := sess.ask(r.ID)
		if again {
			st.left, st.tries = false, 0
		}
		if !st.left {
			open = append(open, r)
		}
	}
	if len(open) == 0 {
		return nil, 0, nil
	}
	a := askText(open[0], s.spoken(ctx, sess, open[0]), len(open) == 1)
	if len(open) > 1 {
		a.Text = fmt.Sprintf("%d things need your okay. The first one: %s", len(open), a.Text)
	}
	return &a, len(open), nil
}

// ask returns the state of a request. The caller holds sess.mu.
func (x *Session) ask(id string) *askState {
	if x.asks == nil {
		x.asks = map[string]*askState{}
	}
	if x.asks[id] == nil {
		x.asks[id] = &askState{}
	}
	return x.asks[id]
}

// openAsk loads a request of this call that still waits. gone is what to say
// when it does not.
func (s *Service) openAsk(ctx context.Context, sess *Session, askID string) (r domain.ApprovalRequest, gone bool, err error) {
	r, err = s.d.Store.ApprovalRequest(ctx, askID)
	if errors.Is(err, store.ErrNotFound) || err == nil && !s.mine(ctx, sess, r) {
		return r, false, httpx.Err(404, "ask_not_found", "This call has no such request.", "")
	}
	return r, err == nil && r.State != domain.ApprovalPending, err
}

// While says when the user spoke.
type While string

const (
	// WhileListening: the request was heard to its end.
	WhileListening While = ""
	// WhileReading: the user cut the question short, so a yes may be a yes
	// to half of it.
	WhileReading While = "reading"
	// WhileReadBack: the user spoke while their yes was read back.
	WhileReadBack While = "readback"
)

// Answered takes what the user said after a request was read out. strange:
// it did not sound like the user, who has taught their voice.
func (s *Service) Answered(ctx context.Context, id, askID, text string, while While, strange bool) (Reply, error) {
	sess, err := s.session(id)
	if err != nil {
		return Reply{}, err
	}
	r, gone, err := s.openAsk(ctx, sess, askID)
	if err != nil {
		return Reply{}, err
	}
	if gone {
		return Reply{Verdict: VerdictOther, Note: "The request was already answered on the screen."}, nil
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return Reply{}, err
	}
	bot, err := s.d.Store.Bot(ctx, sess.BotID)
	if err != nil {
		return Reply{}, err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sp := s.spoken(ctx, sess, r)
	what := stop(sp.What)
	v := Classify(text, set.Language, bot.Name, bot.Handle, "acorn")
	st := sess.ask(askID)
	saidYes := !st.yes.IsZero()
	st.yes = time.Time{} // a new answer replaces an old yes
	left := func(say string) Reply {
		st.left = true
		return Reply{Verdict: v, Say: say, Next: true,
			Note: "The request to " + sp.What + " was not decided. It waits on the user's screen."}
	}
	if !sp.ByVoice() {
		// Whatever was said: this is not decided here.
		switch v {
		case VerdictOther:
			st.left = true
			return Reply{Verdict: v}, nil
		case VerdictSoft, VerdictLater: // "okay": they heard it
			return left(""), nil
		case VerdictWhy:
			return left(join(stop(sp.Why), sp.Screen)), nil
		}
		return left("I can't take that by voice. " + sp.Screen + " It's on your screen."), nil
	}
	question := "Yes or no?"
	if strange && v == VerdictYes && !(while == WhileReadBack && saidYes) {
		// Somebody else in the room. A no counts from everybody: it does no harm.
		if st.tries++; st.tries >= askTries {
			return left("That still didn't sound like you, so I'll leave it on your screen."), nil
		}
		return Reply{Verdict: VerdictUnclear, Listen: true, Say: "That didn't sound like you, so I don't take it. If it was you, say it again, or answer on your screen."}, nil
	}
	if while == WhileReadBack && saidYes && (v == VerdictYes || v == VerdictSoft) {
		st.yes = time.Now() // "yes" or "okay" over the read-back: they know it already
		return Reply{Verdict: v, Commit: true}, nil
	}
	if while == WhileReading && v == VerdictYes {
		if st.tries++; st.tries >= askTries {
			return left("You need to hear all of it for that, so I'll leave it on your screen."), nil
		}
		return Reply{Verdict: VerdictUnclear, Listen: true, Say: join("Hear me out first. I want to "+what, sp.Details, warnings(r), question)}, nil
	}
	switch v {
	case VerdictYes:
		st.yes = time.Now()
		return Reply{Verdict: v, Commit: true, Say: "Okay, then I'll " + what}, nil
	case VerdictNo:
		note := ""
		if len(tokens(text)) > 2 {
			note = domain.Truncate(strings.TrimSpace(text), 500)
		}
		if err := s.decide(ctx, sess, r, domain.DecisionDeny, note); err != nil {
			return Reply{}, err
		}
		return Reply{Verdict: v, Say: "Okay, I won't.", Next: true,
			Note: "The user said no to this request: " + what + " It was not done. Don't do it another way."}, nil
	case VerdictWhy:
		why := sp.Why
		if why == "" || st.tries > 0 {
			why = join(why, "I want to "+what, sp.Details)
		}
		st.tries++
		if st.tries > askTries {
			return left("I'll leave it on your screen."), nil
		}
		return Reply{Verdict: v, Listen: true, Say: join(stop(why), "So, should I "+strings.TrimRight(what, ".!?")+"?", question)}, nil
	case VerdictLater:
		return left("Okay, it stays on your screen."), nil
	case VerdictOther:
		// They talk about something else: let them, and don't nag.
		st.left = true
		return Reply{Verdict: v, Listen: false, Note: "Your request to " + sp.What + " still waits for the user's yes or no. " +
			"You can't decide it. When the user wants to come back to it, call read_requests."}, nil
	}
	if st.tries++; st.tries >= askTries {
		return left("I'm not sure what you mean, so I'll leave it on your screen."), nil
	}
	lead := "I need a clear yes or no."
	switch v {
	case VerdictAll:
		lead = "I can only take them one at a time."
	case VerdictAlways:
		lead = "By voice I can only take it for this one time."
	case VerdictAgain:
		lead = ""
	}
	return Reply{Verdict: v, Listen: true, Say: join(lead, "I want to "+what, sp.Details, warnings(r), question)}, nil
}

// CommitAsk carries out a yes after its read-back was heard to the end.
func (s *Service) CommitAsk(ctx context.Context, id, askID string) (Reply, error) {
	sess, err := s.session(id)
	if err != nil {
		return Reply{}, err
	}
	r, gone, err := s.openAsk(ctx, sess, askID)
	if err != nil {
		return Reply{}, err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	st := sess.ask(askID)
	yes := st.yes
	st.yes = time.Time{}
	if gone {
		return Reply{Next: true, Note: "The request was already answered on the screen."}, nil
	}
	sp := s.spoken(ctx, sess, r)
	if !yes.IsZero() && !sp.ByVoice() {
		// The safety check spoke up while the yes was read back.
		st.left = true
		return Reply{Next: true, Say: "Wait, I can't take that by voice. " + sp.Screen + " It's on your screen.",
			Note: "The request to " + sp.What + " was not decided. It waits on the user's screen."}, nil
	}
	if yes.IsZero() || time.Since(yes) > readBackTime || !sp.ByVoice() {
		return Reply{}, httpx.Err(409, "ask_no_yes", "The user has not said yes to this.", "Read it out and wait for the answer.")
	}
	if err := s.decide(ctx, sess, r, domain.DecisionAllowOnce, ""); err != nil {
		return Reply{}, err
	}
	return Reply{Verdict: VerdictYes, Next: true, Note: "The user said yes to this one request, once: " + stop(sp.What) + " It goes on now. Don't say it is done before its result is here."}, nil
}

// LeaveAsk stops asking for a request in this call.
func (s *Service) LeaveAsk(id, askID string) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	st := sess.ask(askID)
	st.left, st.yes = true, time.Time{}
	return nil
}

func (s *Service) decide(ctx context.Context, sess *Session, r domain.ApprovalRequest, decision, note string) error {
	by := "voice call"
	if d, err := s.d.Store.Device(ctx, sess.DeviceID); err == nil && d.Name != "" {
		by = d.Name + ", by voice"
	}
	_, err := s.d.Approvals.DecideWith(context.WithoutCancel(ctx), r.ID, approvals.Answer{Decision: decision, Note: note}, by)
	if errors.Is(err, approvals.ErrNotPending) {
		return httpx.Err(409, "ask_gone", "The request was already answered.", "")
	}
	return err
}
