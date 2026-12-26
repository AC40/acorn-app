package approvals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"acorn/internal/domain"
)

// The safety check, for work nobody watches.
//
// A bot reads pages, mails and files that other people wrote, and such a
// text can hold instructions. So two things happen before a risky action:
//
//  1. When the session has read text from outside, neither the preset nor an
//     autonomous bot's freedom is enough for an action that can send, delete
//     or change something (Danger).
//  2. Before a person is asked, a second model looks at the action: at what
//     the user asked for, where the bot has read, and what it wants to do.
//     It never sees the outside text itself, so that text cannot talk to it,
//     and it has no tools. It allows, blocks, or leaves it to a person.
//
// A rule of the user always comes first; the reviewer never decides against
// or in place of one. When it fails or takes too long, a person is asked.

// TurnInfo is what the reviewer needs to know about a turn.
type TurnInfo struct {
	// Session is the memory the turn works in: what it read earlier can
	// still steer it.
	Session domain.Session
	BotName string
	// Instructions are the standing instructions of the bot.
	Instructions string
	// Job is what the turn works on when it is not a chat message: the
	// prompt of a routine or of a background task. JobFrom says whose words
	// these are.
	Job, JobFrom string
	// Folder is the bot's own folder on the server.
	Folder string
	// UserSaid are the last messages of the user, the oldest first.
	UserSaid []string
	// Before is what the bot wrote just before the last message of the user:
	// it tells what "yes" and "it" mean. nil = unknown.
	Before func() string
	// Pressed are texts that Acorn wrote when the user pressed a button. The
	// user wanted them sent, but the words are not theirs.
	Pressed []string
	// Seen reports whether an address stands in something the bot was given (a
	// page, a mail, a message of the user), exactly as it is. nil = unknown.
	Seen func(address string) bool
	// Label is what a page itself says about something the bot wants to click
	// (ClickLabel). nil = unknown.
	Label func(ref string) string
	// Move reports whether a step through a page may be made with no check
	// (MoveOf). nil = unknown.
	Move func(tool string, input json.RawMessage) bool
}

// Engine is what the approvals need of the engine (package engine), which runs
// the turns and the reviewer.
type Engine interface {
	// TurnInfo describes a turn, or the work of a thread when no turn is known.
	TurnInfo(ctx context.Context, botID, turnID, threadID string) TurnInfo
	// TurnAlive reports whether a turn still runs and was not stopped.
	TurnAlive(turnID string) bool
	// AskReviewer puts a prompt to the reviewer and returns its answer and the
	// name of the model.
	AskReviewer(ctx context.Context, botID, prompt string) (answer, model string, err error)
	// WarmReviewer gets a reviewer ready: a check will probably follow.
	WarmReviewer(botID string)
	// ReviewAllowed and ReviewBlocked hear what the reviewer decided.
	ReviewAllowed(req Request, rev domain.ApprovalReview)
	ReviewBlocked(r domain.ApprovalRequest)
	// ApprovalChanged hears of a request that was made or has ended.
	ApprovalChanged(r domain.ApprovalRequest)
	// LateDecision hands a decision to a bot whose call gave up waiting (see
	// wait.go).
	LateDecision(r domain.ApprovalRequest, d Decision)
}

const (
	settingReview = "safety_review"
	settingStrict = "safety_strict"
	settingBrain  = "safety_brain"
)

// ErrBadReview is returned for an unknown mode.
var ErrBadReview = errors.New("the safety check can be off, suggest or decide")

// SafetySettings returns the user's settings.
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

// SetSafetySettings stores the user's settings.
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

// Check decides a request. When neither a rule nor the preset nor the
// reviewer decides, it creates a pending request and blocks until a person
// answers, it times out, or ctx ends.
func (s *Service) Check(ctx context.Context, req Request) Decision {
	action, because, err := s.evaluate(ctx, req)
	if err != nil {
		// A rule that denies may be among those that nobody could read.
		s.log.Error("approvals: evaluate", "err", err)
		return s.Ask(ctx, req)
	}
	if because != nil && because.Kind == domain.BecauseRule {
		if action == domain.ActionAsk {
			s.hit(ctx, because.RuleID)
			return s.askBecause(ctx, req, because) // the user wants to see it
		}
		return s.byRule(ctx, req, action, because)
	}
	if noRules(req.Kind) {
		return s.askBecause(ctx, req, because)
	}

	set := s.SafetySettings(ctx)
	info := s.Engine.TurnInfo(ctx, req.BotID, req.TurnID, req.ThreadID)
	if req.TurnID == "" && !req.Session.IsZero() {
		info.Session = req.Session
	}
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
				return decided(true, "") // a card for each remembered line would help nobody
			}
			because = outsideBecause(marks, danger)
		}
	}
	// A yes that came late, or a card that still waits, was a person's.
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
	switch {
	case rev.Decision == domain.ReviewAllow && !s.mayAllow(ctx, req, presetAllows, len(marks) > 0):
		// Its yes is an opinion here: the card shows it.
	case rev.Decision == domain.ReviewAllow, rev.Decision == domain.ReviewDeny:
		return s.reviewed(ctx, req, because, rev)
	}
	req.Review = &rev
	return s.askBecause(ctx, req, because)
}

// Forbidden decides a request that a rule of the user denies. ok is false when
// no rule does: then only Check can decide it. It is for callers that have a
// question of their own for the user before Check, and must not ask it for
// something that is not going to happen.
func (s *Service) Forbidden(ctx context.Context, req Request) (d Decision, ok bool) {
	action, because, err := s.evaluate(ctx, req)
	if err != nil || action != domain.ActionDeny || because.Kind != domain.BecauseRule {
		return Decision{}, false // Check meets the same error and asks a person
	}
	return s.byRule(ctx, req, action, because), true
}

// byRule ends a request that a rule allows or denies.
func (s *Service) byRule(ctx context.Context, req Request, action domain.RuleAction, because *domain.ApprovalBecause) Decision {
	s.hit(ctx, because.RuleID)
	s.record(ctx, req, action, domain.ByRule, because, nil, nil)
	return decided(action == domain.ActionAllow, because.RuleID)
}

// hit counts how often a rule decided.
func (s *Service) hit(ctx context.Context, ruleID string) {
	if err := s.store.HitRule(ctx, ruleID); err != nil {
		s.log.Warn("approvals: count the use of a rule", "rule", ruleID, "err", err)
	}
}

// evaluate decides a request from rules and the bot's preset without asking.
func (s *Service) evaluate(ctx context.Context, req Request) (domain.RuleAction, *domain.ApprovalBecause, error) {
	rules, err := s.rulesFor(ctx, req)
	if err != nil {
		return "", nil, err
	}
	return s.evaluateWith(ctx, rules, req)
}

// evaluateWith is evaluate for a caller that has the rules of the request.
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

// CheckOutside is Check for actions that need no approval at all, except
// when the session has read text from outside.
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
		marks = []domain.OutsideMark{{Label: "outside text"}} // the safe side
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
			// The bot put this address together: it can hold what it knows.
			if !known(a) && !info.Seen(a) {
				danger = dangerSends
			}
		}
	}
	if danger == "" && info.Move != nil && !req.own() && !info.Move(req.Tool, req.Input) {
		danger = dangerSends // one step too many: a page can count them
	}
	return marks, danger
}

// personIsOnIt: a person answered this very call late, or its card waits.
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

// alwaysPerson: only the user or a rule of theirs allows it, so the reviewer
// is not even asked.
func alwaysPerson(req Request) bool {
	return req.unknown() || req.Class.Asks != ""
}

// mayAllow reports whether a yes of the reviewer is enough. What the bot's
// preset would allow anyway: yes. What the preset asks for: only for bots
// that are not careful (their user wants to see each step), and with outside
// text in the session neither a secret nor the user's own computer.
func (s *Service) mayAllow(ctx context.Context, req Request, presetAllows, marked bool) bool {
	if presetAllows {
		return true
	}
	if p, err := s.presetOf(ctx, req.BotID); err != nil || p == domain.PresetCareful {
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

// reviewed ends a request that the reviewer decided. A yes only shows at the
// step itself and in the list; a no gets a card that says why.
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
		return s.askBecause(ctx, req, because) // it could not be written down: a person decides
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

// DenialText tells the bot that the reviewer stopped something. "" when a
// person, a rule or the clock did.
func (d Decision) DenialText() string {
	if d.Allowed || d.Outcome != OutcomeReview {
		return ""
	}
	return "Acorn's safety check stopped this action, so it was not done: " + d.Answer +
		" Do not try to get the same result in another way. Go on with the rest, and tell the user in your answer what was stopped; they can allow it in the thread."
}

// Refused tells the bot why it may not: a person, a rule, the clock or the
// reviewer. not says what did not happen then: "nothing was done".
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

// Overrule lets the user allow what the reviewer blocked. The bot is told and
// can make the same call once.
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
	w := &waiter{id: r.ID, key: requestKey(req), turnID: r.TurnID, req: r}
	s.late(w, d)
	return r, nil
}
