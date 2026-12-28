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

const (
	askTries     = 3
	readBackTime = time.Minute
)

type askState struct {
	tries int
	yes   time.Time
	left  bool
}

type Ask struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	ByVoice bool   `json:"byVoice"`
}

type Reply struct {
	Verdict Verdict `json:"verdict"`
	Say     string  `json:"say"`
	Listen  bool    `json:"listen"`
	Commit  bool    `json:"commit"`
	Note    string  `json:"note"`
	Next    bool    `json:"next"`
}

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
	for i := len(all) - 1; i >= 0; i-- {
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
		if r, err = s.d.Store.ApprovalRequest(ctx, r.ID); err != nil {
			return nil, false
		}
		sess.mu.Lock()
		a := askText(r, s.spoken(ctx, sess, r), true)
		sess.mu.Unlock()
		return []TurnEvent{{Type: EventAsk, Ask: a.ID, Text: a.Text, ByVoice: a.ByVoice}}, false
	})
}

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
		st := sess.askLocked(r.ID)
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

func (x *Session) askLocked(id string) *askState {
	if x.asks == nil {
		x.asks = map[string]*askState{}
	}
	if x.asks[id] == nil {
		x.asks[id] = &askState{}
	}
	return x.asks[id]
}

func (s *Service) openAsk(ctx context.Context, sess *Session, askID string) (r domain.ApprovalRequest, gone bool, err error) {
	r, err = s.d.Store.ApprovalRequest(ctx, askID)
	if errors.Is(err, store.ErrNotFound) || err == nil && !s.mine(ctx, sess, r) {
		return r, false, httpx.Err(404, "ask_not_found", "This call has no such request.", "")
	}
	return r, err == nil && r.State != domain.ApprovalPending, err
}

type While string

const (
	WhileListening While = ""
	WhileReading   While = "reading"
	WhileReadBack  While = "readback"
)

func (s *Service) Answered(ctx context.Context, id, askID, text string, while While, strange bool) (Reply, error) {
	if while != WhileListening && while != WhileReading && while != WhileReadBack {
		return Reply{}, httpx.Invalid(fmt.Sprintf("%q is no time to answer a request.", while), "")
	}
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
	st := sess.askLocked(askID)
	saidYes := !st.yes.IsZero()
	st.yes = time.Time{}
	left := func(say string) Reply {
		st.left = true
		return Reply{Verdict: v, Say: say, Next: true,
			Note: "The request to " + sp.What + " was not decided. It waits on the user's screen."}
	}
	if !sp.ByVoice() {
		switch v {
		case VerdictOther:
			st.left = true
			return Reply{Verdict: v}, nil
		case VerdictSoft, VerdictLater:
			return left(""), nil
		case VerdictWhy:
			return left(join(stop(sp.Why), sp.Screen)), nil
		}
		return left("I can't take that by voice. " + sp.Screen + " It's on your screen."), nil
	}
	question := "Yes or no?"
	if strange && v == VerdictYes && !(while == WhileReadBack && saidYes) {
		if st.tries++; st.tries >= askTries {
			return left("That still didn't sound like you, so I'll leave it on your screen."), nil
		}
		return Reply{Verdict: VerdictUnclear, Listen: true, Say: "That didn't sound like you, so I don't take it. If it was you, say it again, or answer on your screen."}, nil
	}
	if while == WhileReadBack && saidYes && (v == VerdictYes || v == VerdictSoft) {
		st.yes = time.Now()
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
	st := sess.askLocked(askID)
	yes := st.yes
	st.yes = time.Time{}
	if gone {
		return Reply{Next: true, Note: "The request was already answered on the screen."}, nil
	}
	sp := s.spoken(ctx, sess, r)
	if !yes.IsZero() && !sp.ByVoice() {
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

func (s *Service) LeaveAsk(id, askID string) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	st := sess.askLocked(askID)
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
