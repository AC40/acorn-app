package approvals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"acorn/internal/domain"
)

type TurnInfo struct {
	Session      domain.Session
	BotName      string
	Instructions string
	Job, JobFrom string
	Folder       string
	UserSaid     []string
	Before       func() string
	Pressed      []string
	Seen         func(address string) bool
	Label        func(ref string) string
}

type Engine interface {
	TurnInfo(ctx context.Context, botID, turnID, threadID string) TurnInfo
	TurnAlive(turnID string) bool
	AskReviewer(ctx context.Context, botID, prompt string) (answer, model string, err error)
	WarmReviewer(botID string)
	ReviewAllowed(req Request, rev domain.ApprovalReview)
	ReviewBlocked(r domain.ApprovalRequest)
	ApprovalChanged(r domain.ApprovalRequest)
	LateDecision(r domain.ApprovalRequest, d Decision)
}

const (
	settingReview = "safety_review"
	settingStrict = "safety_strict"
	settingBrain  = "safety_brain"
)

var ErrBadReview = errors.New("the safety check can be off, suggest or decide")

func (s *Service) SafetySettings(ctx context.Context) domain.SafetySettings {
	out := domain.SafetySettings{Review: domain.ReviewDecide, Strict: true}
	if v, err := s.store.Setting(ctx, settingReview); err == nil && validReview(v) {
		out.Review = v
	}
	if v, err := s.store.Setting(ctx, settingStrict); err == nil && v == "0" {
		out.Strict = false
	}
	if v, err := s.store.Setting(ctx, settingBrain); err == nil && v != "" {
		var b domain.Brain
		if json.Unmarshal([]byte(v), &b) == nil && b.Kind != "" {
			out.Brain = &b
		}
	}
	return out
}

func validReview(v string) bool {
	return v == domain.ReviewOff || v == domain.ReviewSuggest || v == domain.ReviewDecide
}

func (s *Service) SetSafetySettings(ctx context.Context, in domain.SafetySettings) error {
	if !validReview(in.Review) {
		return ErrBadReview
	}
	strict, brain := "1", ""
	if !in.Strict {
		strict = "0"
	}
	if in.Brain != nil {
		brain = string(domain.MustJSON(in.Brain))
	}
	for k, v := range map[string]string{settingReview: in.Review, settingStrict: strict, settingBrain: brain} {
		if err := s.store.SetSetting(ctx, k, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Check(ctx context.Context, req Request) Decision {
	action, because, err := s.evaluate(ctx, req)
	if err != nil {
		s.log.Error("approvals: evaluate", "err", err)
		return s.Ask(ctx, req)
	}
	if because != nil && because.Kind == domain.BecauseRule {
		if action == domain.ActionAsk {
			s.hit(ctx, because.RuleID)
			if req.Kind == KindComputer {
				if marks, danger := s.marksFor(ctx, s.SafetySettings(ctx), s.turnOf(ctx, req), req); danger != "" {
					req.Outside = labels(marks)
				}
			}
			return s.askBecause(ctx, req, because)
		}
		return s.byRule(ctx, req, action, because)
	}
	if noRules(req.Kind) {
		return s.askBecause(ctx, req, because)
	}

	set := s.SafetySettings(ctx)
	info := s.turnOf(ctx, req)
	marks, danger := s.marksFor(ctx, set, info, req)
	outsideRisk := len(marks) > 0 && danger != ""
	if action == domain.ActionAllow && !outsideRisk {
		s.record(ctx, req, action, domain.ByPreset, because, nil, labels(marks))
		return decided(true, "")
	}
	presetAllows := action == domain.ActionAllow
	if outsideRisk {
		req.Outside = labels(marks)
		if presetAllows {
			if danger == dangerMemory && set.Review != domain.ReviewDecide {
				return decided(true, "")
			}
			because = outsideBecause(marks, danger)
		}
	}
	req.ThreadID = s.threadOf(ctx, req)
	if set.Review == domain.ReviewOff || s.personIsOnIt(req) || alwaysPerson(req) {
		return s.askBecause(ctx, req, because)
	}
	if set.Review == domain.ReviewSuggest {
		if req.Because == nil {
			req.Because = because
		}
		return s.ask(ctx, req, func(id string) { go s.suggest(id, req, info, danger) })
	}

	if v, ok := s.verdictFor(req); ok && v.rev.Decision == domain.ReviewDeny {
		return Decision{Outcome: OutcomeReview, Answer: v.rev.Reason, RequestID: v.card}
	}
	rev := s.review(ctx, req, info, danger)
	if ctx.Err() != nil {
		return Decision{Allowed: false, Outcome: OutcomeCancelled}
	}
	if req.noCard && rev.Decision != domain.ReviewAllow {
		return Decision{Outcome: OutcomeReview}
	}
	switch {
	case rev.Decision == domain.ReviewAllow && !s.mayAllow(ctx, req, presetAllows, len(marks) > 0):
	case rev.Decision == domain.ReviewAllow, rev.Decision == domain.ReviewDeny:
		return s.reviewed(ctx, req, because, rev)
	}
	req.Review = &rev
	return s.askBecause(ctx, req, because)
}

func (s *Service) CheckHarmless(ctx context.Context, req Request) Decision {
	_, because, err := s.evaluate(ctx, req)
	if err != nil || because == nil || because.Kind == domain.BecauseRule {
		return s.Check(ctx, req)
	}
	return decided(true, "")
}

func (s *Service) turnOf(ctx context.Context, req Request) TurnInfo {
	info := s.Engine.TurnInfo(ctx, req.BotID, req.TurnID, req.ThreadID)
	if req.TurnID == "" && !req.Session.IsZero() {
		info.Session = req.Session
	}
	return info
}

func (s *Service) Forbidden(ctx context.Context, req Request) (d Decision, ok bool) {
	action, because, err := s.evaluate(ctx, req)
	if err != nil || action != domain.ActionDeny || because.Kind != domain.BecauseRule {
		return Decision{}, false
	}
	return s.byRule(ctx, req, action, because), true
}

type Sight int

const (
	SeesNothing Sight = iota
	SeesNamedApp
	SeesLikeALook
)

func (s *Service) SightAfter(ctx context.Context, act Request, a ComputerAct, d Decision) Sight {
	if !d.Allowed || s.ReadingHeld(ctx, act, a) {
		return SeesNothing
	}
	look := lookAfter(act, a, ShowOutline)
	action, _, err := s.evaluate(ctx, look)
	saysSo := d.ByPerson() && !d.spoken
	switch {
	case err != nil:
		return SeesNothing
	case saysSo && action != domain.ActionAllow:
		return SeesNamedApp
	case s.Check(ctx, look).Allowed:
		return SeesLikeALook
	case saysSo:
		return SeesNamedApp
	}
	return SeesNothing
}

func (s *Service) ReadingHeld(ctx context.Context, act Request, a ComputerAct) bool {
	return slices.ContainsFunc([]string{ShowOutline, ShowPicture, ShowBoth}, func(show string) bool {
		action, because, err := s.evaluate(ctx, lookAfter(act, a, show))
		return err != nil || because != nil && because.Kind == domain.BecauseRule && action != domain.ActionAllow
	})
}

func (s *Service) readsAfter(ctx context.Context, r domain.ApprovalRequest) bool {
	req := requestOf(r)
	if !req.own() || req.Tool != ToolComputerAct {
		return false
	}
	a, err := ParseComputerAct(req.Input)
	if err != nil || a.App == "" || s.ReadingHeld(ctx, req, a) {
		return false
	}
	action, _, err := s.evaluate(ctx, lookAfter(req, a, ShowOutline))
	return err == nil && action == domain.ActionAllow
}

func lookAfter(act Request, a ComputerAct, show string) Request {
	l := ComputerLook{Device: a.Device, App: a.App, Window: a.Window, Show: show}
	r := Request{BotID: act.BotID, ThreadID: act.ThreadID, TurnID: act.TurnID, Session: act.Session, Kind: act.Kind, Server: act.Server, Reason: act.Reason,
		Tool: ToolComputerLook, Class: domain.ToolClass{Effect: domain.Reads}, Input: domain.MustJSON(l), Preview: l.Preview(), noCard: true}
	r.Title = Summary(r)
	return r
}

func (s *Service) byRule(ctx context.Context, req Request, action domain.RuleAction, because *domain.ApprovalBecause) Decision {
	s.hit(ctx, because.RuleID)
	s.record(ctx, req, action, domain.ByRule, because, nil, nil)
	return decided(action == domain.ActionAllow, because.RuleID)
}

func (s *Service) hit(ctx context.Context, ruleID string) {
	if err := s.store.HitRule(ctx, ruleID); err != nil {
		s.log.Warn("approvals: count the use of a rule", "rule", ruleID, "err", err)
	}
}

func (s *Service) evaluate(ctx context.Context, req Request) (domain.RuleAction, *domain.ApprovalBecause, error) {
	rules, err := s.rulesFor(ctx, req)
	if err != nil {
		return "", nil, err
	}
	return s.evaluateWith(ctx, rules, req)
}

func (s *Service) evaluateWith(ctx context.Context, rules []domain.ApprovalRule, req Request) (domain.RuleAction, *domain.ApprovalBecause, error) {
	if noRules(req.Kind) {
		return domain.ActionAsk, nil, nil
	}
	if r := bestRule(rules, req); r != nil && !(r.Action == domain.ActionAllow && req.needsPerson()) {
		return r.Action, ruleBecause(*r), nil
	}
	preset, err := s.presetOf(ctx, req.BotID)
	if err != nil {
		return "", nil, err
	}
	return PresetAction(preset, req), presetBecause(preset, req), nil
}

func (s *Service) presetOf(ctx context.Context, botID string) (domain.Preset, error) {
	b, err := s.store.Bot(ctx, botID)
	if err != nil {
		return "", err
	}
	return cmp.Or(b.ApprovalPreset, domain.PresetBalanced), nil
}

func decided(allowed bool, ruleID string) Decision {
	d := Decision{Allowed: allowed, RuleID: ruleID, Outcome: OutcomePreset}
	if ruleID != "" {
		d.Outcome = OutcomeRule
	}
	return d
}

func (s *Service) askBecause(ctx context.Context, req Request, because *domain.ApprovalBecause) Decision {
	if req.Because == nil {
		req.Because = because
	}
	return s.Ask(ctx, req)
}

func (s *Service) CheckOutside(ctx context.Context, req Request) Decision {
	set := s.SafetySettings(ctx)
	if marks, danger := s.marksFor(ctx, set, s.Engine.TurnInfo(ctx, req.BotID, req.TurnID, req.ThreadID), req); len(marks) == 0 || danger == "" {
		return decided(true, "")
	}
	return s.Check(ctx, req)
}

func (s *Service) marksFor(ctx context.Context, set domain.SafetySettings, info TurnInfo, req Request) ([]domain.OutsideMark, string) {
	if !set.Strict || info.Session.IsZero() {
		return nil, ""
	}
	marks, err := s.marks(ctx, info.Session)
	if err != nil {
		s.log.Error("approvals: read marks", "err", err)
		marks = unreadableMarks()
	}
	if len(marks) == 0 {
		return nil, ""
	}
	known := func(address string) bool { return userWrote(address, info) }
	danger := Danger(req, known)
	if danger == dangerSends && plainClick(req, info.Label) {
		danger = ""
	}
	if danger == "" && info.Seen != nil {
		for _, a := range AddressesOf(req) {
			if !known(a) && !info.Seen(a) {
				danger = dangerSends
			}
		}
	}
	if danger == "" && !req.own() && oddScroll(req) {
		danger = dangerSends
	}
	return marks, danger
}

func (s *Service) personIsOnIt(req Request) bool {
	key := requestKey(req)
	s.mu.Lock()
	defer s.mu.Unlock()
	if g, ok := s.grants[key]; ok && time.Now().Before(g.until) {
		return true
	}
	for _, w := range s.waiters {
		if w.key == key {
			return true
		}
	}
	return false
}

func alwaysPerson(req Request) bool {
	return req.unknown() || req.Class.Asks != ""
}

func (s *Service) mayAllow(ctx context.Context, req Request, presetAllows, marked bool) bool {
	if presetAllows {
		return true
	}
	if p, err := s.presetOf(ctx, req.BotID); err != nil || p == domain.PresetCareful {
		return false
	}
	if req.Class.AsksUnlessAutonomous {
		return false
	}
	if marked && (req.Kind == KindSecret || req.Kind == KindComputer) {
		return false
	}
	return true
}

func outsideBecause(marks []domain.OutsideMark, danger string) *domain.ApprovalBecause {
	ls := labels(marks)
	from := ls[len(ls)-1]
	if n := len(ls) - 1; n == 1 {
		from += " and 1 other source"
	} else if n > 1 {
		from += fmt.Sprintf(" and %d other sources", n)
	}
	return &domain.ApprovalBecause{Kind: domain.BecauseOutside,
		Text: "The bot has read text from " + from + ". After that, Acorn checks what can " + dangerWords[danger] + "."}
}

func (s *Service) reviewed(ctx context.Context, req Request, because *domain.ApprovalBecause, rev domain.ApprovalReview) Decision {
	bg := context.WithoutCancel(ctx)
	if req.Because == nil {
		req.Because = because
	}
	req.Review = &rev
	if rev.Decision == domain.ReviewAllow {
		s.record(bg, req, domain.ActionAllow, domain.ByReview, because, nil, req.Outside)
		s.Engine.ReviewAllowed(req, rev)
		return Decision{Allowed: true, Outcome: OutcomeReview}
	}
	now := domain.Now()
	ar := s.newRequest(bg, req, now)
	ar.State, ar.DecidedBy, ar.DecidedAt = domain.ApprovalDenied, domain.Ptr(domain.DecidedByReviewer), &now
	if err := s.publishNew(bg, &ar); err != nil {
		return s.askBecause(ctx, req, because)
	}
	s.record(bg, req, domain.ActionDeny, domain.ByReview, because, &ar, req.Outside)
	if req.TurnID != "" {
		s.mu.Lock()
		s.verdicts[verdictKey(req)] = verdict{rev, time.Now().Add(verdictTime), ar.ID}
		s.mu.Unlock()
	}
	s.Engine.ReviewBlocked(ar)
	return Decision{Outcome: OutcomeReview, RequestID: ar.ID, Answer: rev.Reason}
}

func (d Decision) ByPerson() bool {
	switch d.Outcome {
	case domain.DecisionAllowOnce, domain.DecisionAllowAlways, domain.DecisionDeny, domain.DecisionDenyAlways:
		return true
	}
	return false
}

func (d Decision) DenialText() string {
	if d.Allowed || d.Outcome != OutcomeReview {
		return ""
	}
	return "Acorn's safety check stopped this action, so it was not done: " + d.Answer +
		" Do not try to get the same result in another way. Go on with the rest, and tell the user in your answer what was stopped; they can allow it in the thread."
}

func (d Decision) Refused(not string) string {
	if t := d.DenialText(); t != "" {
		return t
	}
	msg := "The user did not allow this, so "
	switch d.Outcome {
	case OutcomeExpired:
		msg = "Nobody answered the approval request in time, so "
	case OutcomeRule, OutcomePreset:
		msg = "An approval rule blocks this, so "
	case OutcomeCancelled:
		msg = "The request was cancelled, so "
	}
	msg += not + "."
	if d.Answer != "" {
		msg += " Note from the user: " + d.Answer
	}
	return msg
}

func (s *Service) Overrule(ctx context.Context, requestID, by string) (domain.ApprovalRequest, error) {
	r, err := s.store.Overrule(ctx, requestID, by, domain.Now())
	if err != nil {
		return r, err
	}
	s.updateCard(ctx, r)
	d := Decision{Allowed: true, Outcome: domain.DecisionAllowOnce, RequestID: r.ID}
	req := requestOf(r)
	req.ThreadID = r.ThreadID
	s.mu.Lock()
	req.ScriptsKey = s.scripts[r.ID]
	s.mu.Unlock()
	w := &waiter{id: r.ID, key: requestKey(req), req: r}
	s.late(w, d)
	return r, nil
}
