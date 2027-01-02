package approvals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/outside"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
)

const (
	KindRead     = "read"
	KindEdit     = "edit"
	KindDelete   = "delete"
	KindMove     = "move"
	KindSearch   = "search"
	KindExecute  = "execute"
	KindThink    = "think"
	KindFetch    = "fetch"
	KindMCP      = "mcp"
	KindAcorn    = "acorn"
	KindComputer = "computer"

	KindQuestion      = "question"
	KindSecret        = "secret"
	KindSecretRequest = "secret_request"
)

func noRules(kind string) bool {
	return kind == KindQuestion || kind == KindSecretRequest || kind == KindSite
}

type Request struct {
	BotID         string
	ThreadID      string
	TurnID        string
	Kind          string
	Server        string
	Tool          string
	Title         string
	Input         json.RawMessage
	Preview       string
	Class         domain.ToolClass
	ReadOnly      *bool
	Destructive   *bool
	Options       []domain.ApprovalOption
	Timeout       time.Duration
	Reason        string
	Because       *domain.ApprovalBecause
	Changes       []domain.ApprovalChange
	Notes         []domain.ApprovalWarning
	Note          string
	Again         bool
	Session       domain.Session
	Scripts       string
	ScriptsKey    string
	ScriptsCut    bool
	Editable      string
	Questions     []domain.Question
	SecretRequest *domain.SecretAsk
	Review        *domain.ApprovalReview
	Outside       []string
	HidesPart     bool
	Home          string
	noCard        bool
}

func (r Request) own() bool { return ownServer(r.Server) }

func ownServer(server string) bool { return server == "" || server == "acorn" }

func (r Request) readOnly() bool {
	return r.Class.Effect == domain.Reads || r.ReadOnly != nil && *r.ReadOnly
}

func (r Request) destructive() bool {
	return r.Class.Effect.Destroys() || r.Destructive != nil && *r.Destructive
}

func (r Request) unknown() bool {
	switch r.Kind {
	case KindExecute, KindFetch, KindQuestion, KindSecret, KindSecretRequest:
		return false
	}
	return r.Server == "acorn" && r.Class.Effect == "" || r.Server == "" && strings.HasPrefix(r.Tool, "mcp_")
}

func (r Request) needsPerson() bool { return r.Class.Asks == domain.Person }

func RequestFor(call tools.Call, turnID string) Request {
	t := call.Tool
	return Request{BotID: call.BotID, TurnID: turnID, Kind: cmp.Or(t.Kind, KindAcorn), Server: "acorn", Tool: t.Name, Title: t.Title, Class: t.Class, Input: call.Args}
}

type Decision struct {
	Allowed     bool
	Outcome     string
	Answer      string
	RequestID   string
	RuleID      string
	ruleEnd     domain.RuleEnd
	Input       json.RawMessage
	Edits       []domain.ApprovalChange
	Answers     []domain.QuestionAnswer
	Attachments []domain.AttachmentRef
	spoken      bool
}

const (
	OutcomeRule      = "rule"
	OutcomePreset    = "preset"
	OutcomeReview    = "review"
	OutcomeExpired   = "expired"
	OutcomeCancelled = "cancelled"
)

type Checker interface {
	Check(ctx context.Context, req Request) Decision
	outside.Marker
}

type Service struct {
	store  *store.Store
	bus    events.Publisher
	writer *threads.Writer
	log    *slog.Logger

	DefaultTimeout time.Duration
	Engine         Engine
	Scrub          func(ctx context.Context, text string) string
	clock          func() time.Time

	saveSecretMu sync.Mutex
	publishMu    sync.Mutex
	mu           sync.Mutex
	waiters      map[string]*waiter
	grants       map[string]grant
	verdicts     map[string]verdict
	scripts      map[string]string
}

const NotScrubbed = "(Acorn could not read its secrets, so this text is not shown.)"

type Deps struct {
	Store  *store.Store
	Bus    events.Publisher
	Writer *threads.Writer
	Engine Engine
	Scrub  func(ctx context.Context, text string) string
	Log    *slog.Logger
}

func New(d Deps) *Service {
	deps.Check("approvals", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{store: d.Store, bus: d.Bus, writer: d.Writer, Engine: d.Engine, Scrub: d.Scrub, log: d.Log, clock: domain.Now, DefaultTimeout: 30 * time.Minute,
		waiters: map[string]*waiter{}, grants: map[string]grant{}, verdicts: map[string]verdict{}}
}

func DefaultOptions() []domain.ApprovalOption {
	return []domain.ApprovalOption{
		{ID: domain.DecisionAllowOnce, Name: "Allow once", Kind: domain.DecisionAllowOnce},
		{ID: domain.DecisionAllowAlways, Name: "Always allow", Kind: domain.DecisionAllowAlways},
		{ID: domain.DecisionDeny, Name: "Deny", Kind: domain.DecisionDeny},
		{ID: domain.DecisionDenyAlways, Name: "Always deny", Kind: domain.DecisionDenyAlways},
	}
}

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

func (s *Service) newRequest(ctx context.Context, req Request, now time.Time) domain.ApprovalRequest {
	opts := req.Options
	if len(opts) == 0 {
		opts = DefaultOptions()
		if req.needsPerson() {
			opts = personOptions()
		}
	}
	ar := domain.ApprovalRequest{
		ID: domain.NewID(), BotID: req.BotID, ThreadID: req.ThreadID, TurnID: req.TurnID,
		Title: req.Title, Kind: req.Kind, Server: req.Server, Tool: req.Tool, Class: req.Class, Input: req.Input,
		Preview: domain.StrPtr(req.Preview), Risk: Risk(req), Options: opts,
		State: domain.ApprovalPending, CreatedAt: now,
	}
	if ar.Title == "" {
		ar.Title = req.Tool
	}
	s.describe(ctx, &ar, req)
	for _, t := range []*string{&ar.Title, &ar.Summary, &ar.Reason, ar.Preview} {
		if t != nil {
			*t = Visible(*t)
		}
	}
	if len(ar.Changes) > 0 {
		ar.Changes = visibleChanges(ar.Changes)
	}
	if req.ScriptsKey != "" {
		s.mu.Lock()
		if s.scripts == nil || len(s.scripts) > 200 {
			s.scripts = map[string]string{}
		}
		s.scripts[ar.ID] = req.ScriptsKey
		s.mu.Unlock()
	}
	return ar
}

func (s *Service) Ask(ctx context.Context, req Request) Decision { return s.ask(ctx, req, nil) }

func (s *Service) ask(ctx context.Context, req Request, onCard func(id string)) Decision {
	if ctx.Err() != nil || req.noCard {
		return Decision{Allowed: false, Outcome: OutcomeCancelled}
	}
	call := ctx
	ctx = context.WithoutCancel(ctx)
	req.ThreadID = s.threadOf(ctx, req)
	key := requestKey(req)
	if d, ok := s.takeGrant(key); ok {
		return d
	}
	if w := s.reattach(key, req.TurnID); w != nil {
		return s.wait(call, w)
	}
	now := domain.Now()
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = s.waitTime(ctx)
	}
	var expires time.Time
	if timeout > 0 {
		expires = now.Add(timeout)
	}
	ar := s.newRequest(ctx, req, now)
	if !expires.IsZero() {
		ar.ExpiresAt = &expires
	}
	s.offerRule(ctx, &ar)
	w := &waiter{id: ar.ID, key: key, turns: []string{req.TurnID}, req: ar, expires: expires, ch: make(chan Decision, 1)}
	s.mu.Lock()
	s.waiters[ar.ID] = w
	s.mu.Unlock()
	if err := s.publishNew(ctx, &ar); err != nil {
		s.forget(ar.ID)
		return Decision{Allowed: false, Outcome: OutcomeCancelled}
	}
	if onCard != nil {
		onCard(ar.ID)
	}
	return s.wait(call, w)
}

func (s *Service) publishNew(ctx context.Context, ar *domain.ApprovalRequest) error {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	if ar.ThreadID != "" {
		ar.ItemID = domain.NewID()
	}
	if err := s.store.CreateApprovalRequest(ctx, *ar); err != nil {
		s.log.Error("approvals: create request", "err", err)
		return err
	}
	s.Engine.ApprovalChanged(*ar)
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
	return nil
}

var ErrNotPending = errors.New("approval is not pending")

var ErrBadDecision = errors.New("unknown decision")

type Answer struct {
	Decision    string
	Spoken      bool
	Note        string
	Scope       *domain.RuleScope
	Email       *EmailEdit
	Answers     []domain.QuestionAnswer
	Attachments []domain.AttachmentRef
}

var (
	ErrNeedsSecret = errors.New("this request needs a secret, not a yes")
	ErrNotEnded    = errors.New("only a request that ended without an answer can be asked again, once")
	ErrBadScope    = errors.New("that rule was not offered on the card")
)

func (s *Service) Decide(ctx context.Context, id, decision, note, decidedBy string) (domain.ApprovalRequest, error) {
	return s.DecideWith(ctx, id, Answer{Decision: decision, Note: note}, decidedBy)
}

func (s *Service) DecideWith(ctx context.Context, id string, in Answer, decidedBy string) (domain.ApprovalRequest, error) {
	cur, err := s.store.ApprovalRequest(ctx, id)
	if err != nil {
		return cur, err
	}
	if cur.State != domain.ApprovalPending {
		return cur, ErrNotPending
	}
	if in.Decision == domain.DecisionAllowAlways && cur.Class.Asks == domain.Person {
		in.Decision, in.Scope = domain.DecisionAllowOnce, nil
	}
	d := Decision{Outcome: in.Decision, RequestID: id, spoken: in.Spoken}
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
			return cur, ErrBadDecision
		}
		d.Answer = in.Note
		if in.Email != nil {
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
		d.RuleID = rule.ID
		if rule.Ends != nil {
			d.ruleEnd = in.Scope.End
		}
	}
	r, err := s.resolve(ctx, id, state, decidedBy, d, rule)
	if err != nil {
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

func (s *Service) ruleFor(ctx context.Context, r domain.ApprovalRequest, in Answer) (*domain.ApprovalRule, error) {
	choices, action := denyChoices(r), domain.ActionDeny
	if in.Decision == domain.DecisionAllowAlways {
		rules, err := s.rulesFor(ctx, requestOf(r))
		if err != nil {
			return nil, err
		}
		choices, action = nil, domain.ActionAllow
		if r.NoRule == "" {
			choices, _ = allowChoices(r, rules)
		}
	}
	var end domain.RuleEnd
	if in.Scope != nil {
		end = in.Scope.End
	}
	ends, over, err := s.newEnds(ctx, end, &r)
	if err != nil {
		return nil, err
	}
	for _, c := range choices {
		if in.Scope == nil && c.standard {
			rule := c.rule(&r.BotID, action, nil)
			return &rule, nil
		}
		if in.Scope != nil && c.ID == in.Scope.Choice {
			bot := &r.BotID
			if in.Scope.AllBots {
				if action == domain.ActionAllow && !c.AllBots {
					return nil, ErrBadScope
				}
				if end == domain.EndTask {
					return nil, ErrBadScope
				}
				bot = nil
			}
			if over {
				return nil, nil
			}
			rule := c.rule(bot, action, ends)
			return &rule, nil
		}
	}
	if in.Scope != nil {
		return nil, ErrBadScope
	}
	return nil, nil
}

func (s *Service) SaveSecret(ctx context.Context, id, decidedBy string, store func(domain.ApprovalRequest) error) (domain.ApprovalRequest, error) {
	s.saveSecretMu.Lock()
	defer s.saveSecretMu.Unlock()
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
	r, err := s.resolve(ctx, id, domain.ApprovalAllowed, decidedBy, d, nil)
	if err != nil {
		return cur, err
	}
	s.deliver(id, d)
	return r, nil
}

func (s *Service) resolve(ctx context.Context, id string, state domain.ApprovalState, decidedBy string, d Decision, rule *domain.ApprovalRule) (domain.ApprovalRequest, error) {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	r, err := s.store.ApprovalRequest(ctx, id)
	if err != nil {
		return r, err
	}
	now := domain.Now()
	r.State, r.DecidedAt = state, &now
	r.DecidedBy, r.RuleID, r.Answer = domain.StrPtr(decidedBy), domain.StrPtr(d.RuleID), domain.StrPtr(d.Answer)
	r.RuleEnd = d.ruleEnd
	r.Edited, r.Edits, r.Answers, r.Attachments = d.Input, d.Edits, d.Answers, d.Attachments
	if err := s.store.ResolveApprovalRequest(ctx, r, rule); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return r, ErrNotPending
		}
		return r, err
	}
	s.updateCard(ctx, r)
	s.Engine.ApprovalChanged(r)
	return r, nil
}

var botHomePath = regexp.MustCompile(`^(/.*/bots/[^/]+/home)(/.*)?$`)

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
		return "", "", false
	}
	return dir, "~" + strings.TrimPrefix(dir, m[1]), true
}

func IsFileKind(kind string) bool {
	switch kind {
	case KindEdit, KindRead, KindDelete, KindMove:
		return true
	}
	return false
}

func (s *Service) CancelPending(ctx context.Context, botID string) {
	s.cancelPending(ctx, func(r domain.ApprovalRequest) bool { return r.BotID == botID })
}

func (s *Service) CancelPendingInThread(ctx context.Context, threadID string) {
	s.cancelPending(ctx, func(r domain.ApprovalRequest) bool { return r.ThreadID == threadID })
}

func (s *Service) cancelPending(ctx context.Context, match func(domain.ApprovalRequest) bool) {
	pending, err := s.store.ApprovalRequests(ctx, domain.ApprovalPending, 1000)
	if err != nil {
		s.log.Error("approvals: cancel requests", "err", err)
		return
	}
	for _, r := range pending {
		if !match(r) {
			continue
		}
		if _, err := s.resolve(ctx, r.ID, domain.ApprovalCancelled, "", Decision{}, nil); err == nil {
			s.deliver(r.ID, Decision{Allowed: false, Outcome: OutcomeCancelled, RequestID: r.ID})
		}
	}
}

func (s *Service) CancelTurn(ctx context.Context, botID, turnID string) {
	thread := s.threadOf(ctx, Request{BotID: botID, TurnID: turnID})
	s.mu.Lock()
	for k, g := range s.grants {
		if g.botID == botID && g.threadID == thread {
			delete(s.grants, k)
		}
	}
	s.mu.Unlock()
	s.cancelPending(ctx, func(r domain.ApprovalRequest) bool {
		return turnID != "" && (r.TurnID == turnID || s.waitedIn(r.ID, turnID))
	})
}

func (s *Service) updateCard(ctx context.Context, r domain.ApprovalRequest) {
	if r.ItemID != "" {
		it, err := s.store.Item(ctx, r.ItemID)
		if err == nil {
			it.Data = domain.MustJSON(r)
			switch r.State {
			case domain.ApprovalPending:
			case domain.ApprovalExpired, domain.ApprovalCancelled:
				it.Status = domain.ItemCancelled
			default:
				it.Status = domain.ItemDone
			}
			err = s.writer.Update(ctx, &it)
		}
		if err != nil {
			s.log.Error("approvals: update card", "err", err)
		}
	}
	event := events.TypeApprovalResolved
	if r.State == domain.ApprovalPending {
		event = events.TypeApprovalRequest
	}
	s.bus.Publish(event, r)
}
