// Package approvals decides whether a bot may do something: rules (global
// or per bot), presets, and pending requests that people answer in the
// clients. The engine and the connection gateway both call Check.
package approvals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// Special request kinds besides the tool kinds of the protocol.
const (
	KindQuestion = "question" // ask_user
	KindSecret   = "secret"   // acorn secret run
	// KindSecretRequest asks the user to put a secret into the vault
	// (secret_request). Only Decide with a deny and SaveSecret end it.
	KindSecretRequest = "secret_request"
)

// Request is something a bot wants to do.
type Request struct {
	BotID    string
	ThreadID string // where the approval card goes; empty = bot's thread
	TurnID   string
	Kind     string // read|edit|delete|move|search|execute|think|fetch|mcp|acorn|computer|other|secret|question
	Server   string // "acorn", a connection name, or "" for the agent's own tools
	Tool     string
	Title    string
	Input    json.RawMessage
	Preview  string // command, URL or path; rule patterns match it
	// MCP tool annotations, when known.
	ReadOnly    *bool
	Destructive *bool
	// Options offered on the card. Defaults to allow once/always, deny once/always.
	Options []domain.ApprovalOption
	// Timeout for an answer. Zero uses the user's setting.
	Timeout time.Duration
	// Reason is why, in the bot's own words. It is shown, never judged.
	Reason string
	// Because says why the user is asked, for callers of Ask.
	Because *domain.ApprovalBecause
	// Changes are what the action changes, before and after.
	Changes []domain.ApprovalChange
	// Notes are warnings of the caller, next to those Acorn finds itself.
	Notes []domain.ApprovalWarning
	// Note tells the safety check what to look at. It is not on the card.
	Note string
	// Again asks the same a second time: the first answer does not count.
	Again bool
	// Session is the session that asks, when it is known for sure although no
	// turn runs in it.
	Session string
	// Scripts is what stands in the files that a command names, for the safety
	// check, when the bot may have written them from text of others.
	Scripts string
	// ScriptsKey changes when one of these files does. It leaves out files that
	// are only listed there.
	ScriptsKey string
	// ScriptsCut: a file that the command starts could not be shown there.
	// Then a person decides.
	ScriptsCut bool
	// Editable is "email" when Input is an Email the user may change.
	Editable string
	// Questions and SecretRequest are what such a card asks for.
	Questions     []domain.Question
	SecretRequest *domain.SecretAsk
	// Review and Outside go on the card (set by Check).
	Review  *domain.ApprovalReview
	Outside []string
}

// Decision is the outcome of Check.
type Decision struct {
	Allowed bool
	// Outcome: allow_once|allow_always|deny|deny_always (a person decided),
	// rule|preset|review (decided without asking), expired, cancelled.
	Outcome   string
	Answer    string // chosen option id or note (questions)
	RequestID string // set when a person was asked
	RuleID    string // set when a rule decided
	// Input is the input as the person changed it on the card (nil = as it
	// was), Edits what is different.
	Input json.RawMessage
	Edits []domain.ApprovalChange
	// Answers and Attachments answer a question.
	Answers     []domain.QuestionAnswer
	Attachments []domain.AttachmentRef
}

// Outcomes besides the decision values.
const (
	OutcomeRule      = "rule"
	OutcomePreset    = "preset"
	OutcomeReview    = "review" // the reviewer decided (review.go)
	OutcomeExpired   = "expired"
	OutcomeCancelled = "cancelled"
)

// Checker is the interface other packages depend on.
type Checker interface {
	Check(ctx context.Context, req Request) Decision
}

// Service implements Checker.
type Service struct {
	store  *store.Store
	bus    events.Publisher
	writer *threads.Writer
	log    *slog.Logger

	// DefaultTimeout applies when neither the request nor the user's
	// setting says how long to wait.
	DefaultTimeout time.Duration
	// TurnAlive reports whether a turn still runs and was not stopped. Set
	// by the engine before use; nil = no turn is known to run.
	TurnAlive func(turnID string) bool
	// OnLate hands a decision to a bot whose call gave up waiting (see
	// wait.go). Set by the engine before use.
	OnLate func(r domain.ApprovalRequest, d Decision)
	// Hooks of the safety check (review.go). Set before use.
	Safety SafetyHooks

	secretMu  sync.Mutex // one SaveSecret at a time
	mu        sync.Mutex
	waiters   map[string]*waiter
	grants    map[string]grant
	verdicts  map[string]verdict
	scripts   map[string]string // request: the files its command starts
	observers []func(domain.ApprovalRequest)
}

// New returns a service.
func New(s *store.Store, bus events.Publisher, w *threads.Writer, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: s, bus: bus, writer: w, log: log, DefaultTimeout: 30 * time.Minute,
		waiters: map[string]*waiter{}, grants: map[string]grant{}, verdicts: map[string]verdict{}}
}

// Observe registers fn to be called when a request is created or resolved.
func (s *Service) Observe(fn func(domain.ApprovalRequest)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observers = append(s.observers, fn)
}

func (s *Service) notify(r domain.ApprovalRequest) {
	s.mu.Lock()
	obs := append([]func(domain.ApprovalRequest){}, s.observers...)
	s.mu.Unlock()
	for _, fn := range obs {
		fn(r)
	}
}

// Evaluate decides a request from rules and the bot's preset without asking.
// It returns the action and the id of the deciding rule ("" for preset).
func (s *Service) Evaluate(ctx context.Context, req Request) (action, ruleID string, err error) {
	action, because, err := s.evaluate(ctx, req)
	if because != nil {
		ruleID = because.RuleID
	}
	return action, ruleID, err
}

func (s *Service) evaluate(ctx context.Context, req Request) (string, *domain.ApprovalBecause, error) {
	if req.Kind == KindQuestion || req.Kind == KindSecretRequest {
		return domain.ActionAsk, nil, nil
	}
	rules, err := s.store.Rules(ctx)
	if err != nil {
		return "", nil, err
	}
	if r := bestRule(rules, req); r != nil && !(r.Action == domain.ActionAllow && NeedsPerson(req.Kind, req.Tool)) {
		return r.Action, ruleBecause(*r), nil
	}
	preset := domain.PresetBalanced
	if b, err := s.store.Bot(ctx, req.BotID); err == nil && b.ApprovalPreset != "" {
		preset = b.ApprovalPreset
	}
	return PresetAction(preset, req), presetBecause(preset, req), nil
}

func decided(allowed bool, ruleID string) Decision {
	d := Decision{Allowed: allowed, RuleID: ruleID, Outcome: OutcomePreset}
	if ruleID != "" {
		d.Outcome = OutcomeRule
	}
	return d
}

// DefaultOptions are offered for tool approvals.
func DefaultOptions() []domain.ApprovalOption {
	return []domain.ApprovalOption{
		{ID: domain.DecisionAllowOnce, Name: "Allow once", Kind: domain.DecisionAllowOnce},
		{ID: domain.DecisionAllowAlways, Name: "Always allow", Kind: domain.DecisionAllowAlways},
		{ID: domain.DecisionDeny, Name: "Deny", Kind: domain.DecisionDeny},
		{ID: domain.DecisionDenyAlways, Name: "Always deny", Kind: domain.DecisionDenyAlways},
	}
}

// threadOf is where the card of a request goes: where the turn runs (a bot's
// own thread, a group, a background task).
func (s *Service) threadOf(ctx context.Context, req Request) string {
	if req.ThreadID != "" {
		return req.ThreadID
	}
	if req.TurnID != "" {
		if t, err := s.store.Turn(ctx, req.TurnID); err == nil && t.BotID == req.BotID {
			return t.ThreadID
		}
	}
	if b, err := s.store.Bot(ctx, req.BotID); err == nil {
		return b.ThreadID
	}
	return ""
}

// newRequest is the stored form of a request, before anybody decided.
func (s *Service) newRequest(ctx context.Context, req Request, now time.Time) domain.ApprovalRequest {
	opts := req.Options
	if len(opts) == 0 {
		opts = DefaultOptions()
		if NeedsPerson(req.Kind, req.Tool) {
			opts = personOptions()
		}
	}
	ar := domain.ApprovalRequest{
		ID: domain.NewID(), BotID: req.BotID, ThreadID: req.ThreadID, TurnID: req.TurnID,
		Title: req.Title, Kind: req.Kind, Server: req.Server, Tool: req.Tool, Input: req.Input,
		Preview: domain.StrPtr(req.Preview), Risk: Risk(req), Options: opts,
		State: domain.ApprovalPending, CreatedAt: now,
	}
	if ar.Title == "" {
		ar.Title = req.Tool
	}
	s.describe(ctx, &ar, req)
	// The user decides by what they see. (Input is the call itself.)
	for _, t := range []*string{&ar.Title, &ar.Summary, &ar.Reason, ar.Preview} {
		if t != nil {
			*t = Visible(*t)
		}
	}
	if req.ScriptsKey != "" {
		// For a yes that comes after a no (Overrule). Lost with a restart, and
		// then the bot's next try asks again.
		s.mu.Lock()
		if s.scripts == nil || len(s.scripts) > 200 {
			s.scripts = map[string]string{}
		}
		s.scripts[ar.ID] = req.ScriptsKey
		s.mu.Unlock()
	}
	return ar
}

// Ask always asks a person.
func (s *Service) Ask(ctx context.Context, req Request) Decision { return s.ask(ctx, req, nil) }

// ask is Ask; onCard is called once a new card is there.
func (s *Service) ask(ctx context.Context, req Request, onCard func(id string)) Decision {
	if ctx.Err() != nil {
		return Decision{Allowed: false, Outcome: OutcomeCancelled}
	}
	// The caller's time may end while the card is being stored. The card must
	// then be there with someone who waits for the answer, or not at all.
	call := ctx
	ctx = context.WithoutCancel(ctx)
	// A late yes and an open card belong to the session that asked: a chat, a
	// group or a background task.
	req.ThreadID = s.threadOf(ctx, req)
	key := requestKey(req)
	if d, ok := s.takeGrant(key); ok {
		return d // a person allowed exactly this, after the first call gave up
	}
	if w := s.reattach(key); w != nil {
		return s.wait(call, w) // the same call again: its card still waits
	}
	now := domain.Now()
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = s.waitTime(ctx)
	}
	var expires time.Time // zero = until answered
	if timeout > 0 {
		expires = now.Add(timeout)
	}
	ar := s.newRequest(ctx, req, now)
	if !expires.IsZero() {
		ar.ExpiresAt = &expires
	}
	w := &waiter{id: ar.ID, key: key, turnID: req.TurnID, req: ar, expires: expires, ch: make(chan Decision, 1)}
	s.mu.Lock()
	s.waiters[ar.ID] = w
	s.mu.Unlock()
	if err := s.publishNew(ctx, &ar, expires); err != nil {
		s.forget(ar.ID)
		return Decision{Allowed: false, Outcome: OutcomeCancelled}
	}
	if onCard != nil {
		onCard(ar.ID)
	}
	return s.wait(call, w)
}

// publishNew stores a new request, puts its card into the thread and tells
// the clients.
func (s *Service) publishNew(ctx context.Context, ar *domain.ApprovalRequest, expires time.Time) error {
	if ar.ThreadID != "" && s.writer != nil {
		ar.ItemID = domain.NewID()
	}
	if err := s.store.CreateApprovalRequest(ctx, *ar, expires); err != nil {
		s.log.Error("approvals: create request", "err", err)
		return err
	}
	event, status := events.TypeApprovalRequest, domain.ItemStreaming
	if ar.State != domain.ApprovalPending {
		event, status = events.TypeApprovalResolved, domain.ItemDone
	}
	if ar.ItemID != "" {
		it := &domain.Item{ID: ar.ItemID, ThreadID: ar.ThreadID, Kind: domain.KindApproval, Author: threads.SystemAuthor(),
			Status: status, Text: domain.Ptr(ar.Title), TurnID: domain.StrPtr(ar.TurnID),
			Data: domain.MustJSON(*ar)}
		if err := s.writer.Create(ctx, it); err != nil {
			s.log.Error("approvals: create card", "err", err)
		}
	}
	s.bus.Publish(event, *ar)
	s.notify(*ar)
	return nil
}

// ErrNotPending is returned by Decide when the request was already decided.
var ErrNotPending = errors.New("approval is not pending")

// ErrBadDecision is returned for an unknown decision value.
var ErrBadDecision = errors.New("unknown decision")

// Answer is what a person decided on a card.
type Answer struct {
	// Decision is allow_once, allow_always, deny or deny_always; for a
	// question the chosen option id, or deny to dismiss it.
	Decision string
	// Note is what the person wrote: why not, or a free answer.
	Note string
	// Scope is the rule an "always" makes (nil = the standard one).
	Scope *domain.RuleScope
	// Email changes the mail before it goes out (allow_once only).
	Email *EmailEdit
	// Answers and Attachments answer a question.
	Answers     []domain.QuestionAnswer
	Attachments []domain.AttachmentRef
}

// Errors of DecideWith.
var (
	ErrNeedsSecret = errors.New("this request needs a secret, not a yes")
	ErrNotEnded    = errors.New("only a request that ended without an answer can be asked again, once")
	ErrBadScope    = errors.New("that rule was not offered on the card")
)

// Decide records a person's answer. For questions, decision is the chosen
// option id (or "deny" to dismiss) and note is free text.
func (s *Service) Decide(ctx context.Context, id, decision, note, decidedBy string) (domain.ApprovalRequest, error) {
	return s.DecideWith(ctx, id, Answer{Decision: decision, Note: note}, decidedBy)
}

// DecideWith is Decide with everything a card can send.
func (s *Service) DecideWith(ctx context.Context, id string, in Answer, decidedBy string) (domain.ApprovalRequest, error) {
	cur, err := s.store.ApprovalRequest(ctx, id)
	if err != nil {
		return cur, err
	}
	if cur.State != domain.ApprovalPending {
		return cur, ErrNotPending
	}
	if in.Decision == domain.DecisionAllowAlways && NeedsPerson(cur.Kind, cur.Tool) {
		in.Decision, in.Scope = domain.DecisionAllowOnce, nil // an older app still offers "Always allow"
	}
	d := Decision{Outcome: in.Decision, RequestID: id}
	state := domain.ApprovalDenied
	var rule *domain.ApprovalRule
	denies := in.Decision == domain.DecisionDeny || in.Decision == domain.DecisionDenyAlways
	switch {
	case cur.Kind == KindQuestion:
		if denies {
			d.Answer = in.Note
			break
		}
		state, d.Allowed = domain.ApprovalAllowed, true
		if d.Answer, d.Answers, err = questionAnswer(cur, in); err != nil {
			return cur, err
		}
		d.Attachments = in.Attachments
	case cur.Kind == KindSecretRequest:
		if !denies {
			return cur, ErrNeedsSecret
		}
		d.Answer = in.Note
	default:
		always := in.Decision == domain.DecisionAllowAlways || in.Decision == domain.DecisionDenyAlways
		switch in.Decision {
		case domain.DecisionAllowOnce, domain.DecisionAllowAlways:
			state, d.Allowed = domain.ApprovalAllowed, true
		case domain.DecisionDeny, domain.DecisionDenyAlways:
		default:
			return cur, ErrBadDecision
		}
		if always && !offers(cur, in.Decision) {
			// This card has no "always" (a command that runs unattended).
			return cur, ErrBadDecision
		}
		d.Answer = in.Note
		if in.Email != nil {
			// Only for this one mail: a rule made from a card is about the
			// recipients that were on it.
			if cur.Editable != "email" || in.Decision != domain.DecisionAllowOnce {
				return cur, ErrBadDecision
			}
			if d.Input, d.Edits, err = applyEmailEdit(cur.Input, *in.Email); err != nil {
				return cur, err
			}
		}
		if always {
			if rule, err = s.ruleFor(ctx, cur, in); err != nil {
				return cur, err
			}
		}
	}
	if rule != nil {
		if err := s.store.CreateRule(ctx, *rule); err != nil {
			return cur, err
		}
		d.RuleID = rule.ID
	}
	r, err := s.resolve(ctx, id, state, decidedBy, d)
	if err != nil {
		if rule != nil {
			// Someone else decided first: their answer counts, and no rule
			// of the late one stays behind.
			_ = s.store.DeleteRule(ctx, rule.ID)
		}
		return cur, err
	}
	s.deliver(id, d)
	return r, nil
}

func offers(r domain.ApprovalRequest, decision string) bool {
	for _, o := range r.Options {
		if o.Kind == decision || o.ID == decision {
			return true
		}
	}
	return false
}

// ruleFor is the rule an "always" answer makes. nil without an error: no
// rule can cover the request, so the answer counts once.
func (s *Service) ruleFor(ctx context.Context, r domain.ApprovalRequest, in Answer) (*domain.ApprovalRule, error) {
	choices := allChoices(r)
	action := domain.ActionDeny
	if in.Decision == domain.DecisionAllowAlways {
		rules, err := s.store.Rules(ctx)
		if err != nil {
			return nil, err
		}
		action = domain.ActionAllow
		choices, _ = allowChoices(r, rules)
	}
	for _, c := range choices {
		if in.Scope == nil && c.standard {
			rule := c.rule(&r.BotID, action)
			return &rule, nil
		}
		if in.Scope != nil && c.ID == in.Scope.Choice {
			bot := &r.BotID
			if in.Scope.AllBots {
				if action == domain.ActionAllow && !c.AllBots {
					return nil, ErrBadScope
				}
				bot = nil
			}
			rule := c.rule(bot, action)
			return &rule, nil
		}
	}
	if in.Scope != nil {
		return nil, ErrBadScope
	}
	return nil, nil
}

// SaveSecret ends a secret_request: store puts the value into the vault.
// The value never passes through this package.
func (s *Service) SaveSecret(ctx context.Context, id, decidedBy string, store func(domain.ApprovalRequest) error) (domain.ApprovalRequest, error) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	cur, err := s.store.ApprovalRequest(ctx, id)
	if err != nil {
		return cur, err
	}
	if cur.State != domain.ApprovalPending {
		return cur, ErrNotPending
	}
	if cur.Kind != KindSecretRequest || cur.SecretRequest == nil {
		return cur, ErrBadDecision
	}
	if err := store(cur); err != nil {
		return cur, err
	}
	d := Decision{Allowed: true, Outcome: domain.DecisionAllowOnce, RequestID: id}
	r, err := s.resolve(ctx, id, domain.ApprovalAllowed, decidedBy, d)
	if err != nil {
		return cur, err
	}
	s.deliver(id, d)
	return r, nil
}

// resolve moves a pending request to state, updates its card, and tells
// observers.
func (s *Service) resolve(ctx context.Context, id, state, decidedBy string, d Decision) (domain.ApprovalRequest, error) {
	s.mu.Lock()
	r, err := s.store.ApprovalRequest(ctx, id)
	if err != nil {
		s.mu.Unlock()
		return r, err
	}
	now := domain.Now()
	r.State, r.DecidedAt = state, &now
	r.DecidedBy, r.RuleID, r.Answer = domain.StrPtr(decidedBy), domain.StrPtr(d.RuleID), domain.StrPtr(d.Answer)
	r.Edited, r.Edits, r.Answers, r.Attachments = d.Input, d.Edits, d.Answers, d.Attachments
	if err := s.store.ResolveApprovalRequest(ctx, r); err != nil {
		s.mu.Unlock()
		if errors.Is(err, store.ErrNotFound) {
			return r, ErrNotPending
		}
		return r, err
	}
	s.mu.Unlock()
	if r.ItemID != "" && s.writer != nil {
		if it, err := s.store.Item(ctx, r.ItemID); err == nil {
			it.Data = domain.MustJSON(r)
			it.Status = domain.ItemDone
			if state == domain.ApprovalExpired || state == domain.ApprovalCancelled {
				it.Status = domain.ItemCancelled
			}
			_ = s.writer.Update(ctx, &it)
		}
	}
	s.bus.Publish(events.TypeApprovalResolved, r)
	s.notify(r)
	return r, nil
}

// RuleFromRequest builds the rule an "always" decision makes when the user
// chose no other: scoped to the bot, for the exact command, file folder,
// recipients or secrets, or for the tool (see allChoices).
func RuleFromRequest(r domain.ApprovalRequest, decision string) domain.ApprovalRule {
	action := domain.ActionAllow
	if decision == domain.DecisionDenyAlways {
		action = domain.ActionDeny
	}
	for _, c := range allChoices(r) {
		if c.standard {
			return c.rule(&r.BotID, action)
		}
	}
	c := choice{RuleChoice: domain.RuleChoice{Match: domain.RuleMatch{Kind: r.Kind, Pattern: r.Title, Exact: true}}, what: r.Title}
	return c.rule(&r.BotID, action)
}

// botHomePath matches a path inside a bot's folder on the server:
// <data>/bots/<handle>/home/<rest>.
var botHomePath = regexp.MustCompile(`^(/.*/bots/[^/]+/home)(/.*)?$`)

// ownFolder returns the folder of a file action inside the bot's own
// folder: its full path, and how to name it to the user ("~/notes").
func ownFolder(kind, path string) (dir, short string, ok bool) {
	if !IsFileKind(kind) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", "", false
	}
	m := botHomePath.FindStringSubmatch(path)
	if m == nil || m[2] == "" {
		return "", "", false
	}
	dir = filepath.Dir(path)
	if strings.ContainsAny(dir, "*?") {
		return "", "", false // the name would act as a wildcard in the rule
	}
	return dir, "~" + strings.TrimPrefix(dir, m[1]), true
}

// IsFileKind reports whether a request of this kind acts on a file path.
func IsFileKind(kind string) bool {
	switch kind {
	case "edit", "read", "delete", "move":
		return true
	}
	return false
}

// CancelPending cancels the open requests of a bot (e.g. when it is deleted).
func (s *Service) CancelPending(ctx context.Context, botID string) {
	s.cancelPending(ctx, func(r domain.ApprovalRequest) bool { return botID == "" || r.BotID == botID })
}

// CancelPendingInThread cancels the pending requests whose card is in a
// thread (a deleted group).
func (s *Service) CancelPendingInThread(ctx context.Context, threadID string) {
	s.cancelPending(ctx, func(r domain.ApprovalRequest) bool { return r.ThreadID == threadID })
}

func (s *Service) cancelPending(ctx context.Context, match func(domain.ApprovalRequest) bool) {
	pending, err := s.store.ApprovalRequests(ctx, domain.ApprovalPending, 1000)
	if err != nil {
		return
	}
	for _, r := range pending {
		if !match(r) {
			continue
		}
		if _, err := s.resolve(ctx, r.ID, domain.ApprovalCancelled, "", Decision{}); err == nil {
			s.deliver(r.ID, Decision{Allowed: false, Outcome: OutcomeCancelled, RequestID: r.ID})
		}
	}
}

// CancelTurn cancels what a stopped turn still asks, also requests whose
// call gave up waiting, and forgets a late yes that was not used.
func (s *Service) CancelTurn(ctx context.Context, botID, turnID string) {
	s.mu.Lock()
	for k, g := range s.grants {
		if g.botID == botID {
			delete(s.grants, k)
		}
	}
	s.mu.Unlock()
	s.cancelPending(ctx, func(r domain.ApprovalRequest) bool { return turnID != "" && r.TurnID == turnID })
}

// ValidateRule checks a rule before it is stored.
func ValidateRule(r domain.ApprovalRule) error {
	switch r.Action {
	case domain.ActionAllow, domain.ActionDeny, domain.ActionAsk:
	default:
		return fmt.Errorf("action must be allow, deny or ask")
	}
	return nil
}
