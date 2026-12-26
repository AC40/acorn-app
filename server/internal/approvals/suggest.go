package approvals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// Rule suggestions: the user allowed the same thing again and again, so one
// quiet line offers the narrow rule for it. One card shows it once; after
// that it waits in Settings › Approvals. A no counts for good.

const (
	suggestAfter = 5
	suggestDays  = 30
)

// suggestable reports whether Acorn may suggest a rule for this. It never does
// for what is risky, sends or deletes something, uses a secret, acts on the
// user's computer, or changes what bots do later. The user can still make
// such a rule on a card.
func suggestable(r domain.ApprovalRequest) bool {
	req := requestOf(r)
	if noRules(r.Kind) || !offers(r, domain.DecisionAllowAlways) || alwaysPerson(req) || r.Risk == domain.RiskHigh || r.Kind == KindDelete {
		return false
	}
	for _, w := range r.Warnings {
		if r.Kind != KindFetch || w.Kind != domain.WarnLeaves { // every page is somewhere else
			return false
		}
	}
	d := Danger(req, nil)
	return d == "" || d == dangerCode // its standard rule is for this very command
}

// allowedByPerson: a yes to exactly what the bot asked for.
func allowedByPerson(r domain.ApprovalRequest) bool {
	by := domain.Deref(r.DecidedBy)
	return r.State == domain.ApprovalAllowed && by != "" && by != domain.DecidedByReviewer && r.OverruledBy == "" && len(r.Edits) == 0
}

func suggestionID(botID string, m domain.RuleMatch) string {
	raw, _ := json.Marshal(m)
	sum := sha256.Sum256(append([]byte(botID+"\n"), raw...))
	return hex.EncodeToString(sum[:12])
}

// narrowChoice is the rule that could be suggested for a request, nil when
// there is none or the user has already said what should happen.
func narrowChoice(r domain.ApprovalRequest, rules []domain.ApprovalRule) *choice {
	if !suggestable(r) || bestRule(rules, requestOf(r)) != nil {
		return nil
	}
	choices, _ := allowChoices(r, rules)
	i := slices.IndexFunc(choices, func(c choice) bool { return c.standard && !c.Wide })
	if i < 0 {
		return nil
	}
	return &choices[i]
}

// suggestionOf suggests the rule c for a bot when what the bot asked in the
// last 30 days speaks for it, else nil.
func suggestionOf(botID string, c choice, past []domain.ApprovalRequest) *domain.RuleSuggestion {
	rule, count := c.rule(&botID, domain.ActionAllow, nil), 0
	for _, p := range past {
		if p.BotID != botID || !ruleMatches(rule, requestOf(p)) {
			continue
		}
		if p.State == domain.ApprovalDenied || !suggestable(p) {
			return nil
		}
		if allowedByPerson(p) {
			count++
		}
	}
	if count < suggestAfter {
		return nil
	}
	return &domain.RuleSuggestion{ID: suggestionID(botID, c.Match), BotID: botID, Choice: c.ID, Title: c.Title,
		Description: rule.Description, Match: c.Match, Count: count, Days: suggestDays}
}

func (s *Service) pastRequests(ctx context.Context, botID string) ([]domain.ApprovalRequest, error) {
	var out []domain.ApprovalRequest
	err := s.store.EachRequestSince(ctx, botID, s.clock().Add(-suggestDays*24*time.Hour), func(r domain.ApprovalRequest) { out = append(out, r) })
	return out, err
}

// offerRule puts a suggestion on a new card, once for each rule. Not when the
// bot has read text of others or the safety check has doubts: then the user
// should look at the request and at nothing else.
func (s *Service) offerRule(ctx context.Context, r *domain.ApprovalRequest) {
	if !suggestable(*r) || len(r.Outside) > 0 || r.Review != nil {
		return
	}
	g, err := s.offerFor(ctx, *r)
	if err != nil {
		s.log.Warn("approvals: suggest a rule", "err", err) // the card is good without it
	}
	r.Suggestion = g
}

func (s *Service) offerFor(ctx context.Context, r domain.ApprovalRequest) (*domain.RuleSuggestion, error) {
	past, err := s.pastRequests(ctx, r.BotID)
	if err != nil || len(past) < suggestAfter {
		return nil, err
	}
	rules, err := s.rulesFor(ctx, requestOf(r))
	if err != nil {
		return nil, err
	}
	c := narrowChoice(r, rules)
	if c == nil {
		return nil, nil
	}
	g := suggestionOf(r.BotID, *c, past)
	if g == nil {
		return nil, nil
	}
	if first, err := s.store.SuggestionOffered(ctx, g.ID, g.BotID, s.clock()); err != nil || !first {
		return nil, err
	}
	return g, nil
}

// RuleSuggestions are all that wait for an answer, the latest request first.
func (s *Service) RuleSuggestions(ctx context.Context) ([]domain.RuleSuggestion, error) {
	out := []domain.RuleSuggestion{}
	past, err := s.pastRequests(ctx, "")
	if err != nil {
		return out, err
	}
	// Each rule is weighed once, however often its action was allowed.
	seen, err := s.store.DeclinedSuggestions(ctx)
	if err != nil {
		return out, err
	}
	all, err := s.Rules(ctx)
	if err != nil {
		return out, err
	}
	for _, r := range past {
		if !allowedByPerson(r) {
			continue
		}
		req := requestOf(r)
		rules, err := s.rulesOf(ctx, all, req)
		if err != nil {
			return out, err
		}
		c := narrowChoice(r, rules)
		if c == nil || seen[suggestionID(r.BotID, c.Match)] {
			continue
		}
		action, _, err := s.evaluateWith(ctx, rules, req)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return out, err
		}
		if err != nil || action != domain.ActionAsk {
			continue // the bot is gone, or its settings allow it by now
		}
		seen[suggestionID(r.BotID, c.Match)] = true
		if g := suggestionOf(r.BotID, *c, past); g != nil {
			out = append(out, *g)
		}
	}
	return out, nil
}

// AnswerSuggestion makes the suggested rule, or remembers the no. The rule
// comes from the stored requests, never from the client.
func (s *Service) AnswerSuggestion(ctx context.Context, id string, accept bool) (*domain.ApprovalRule, error) {
	if !accept {
		bot, err := s.store.SuggestionBot(ctx, id)
		if err == nil {
			return nil, s.store.DeclineSuggestion(ctx, id, bot, s.clock())
		}
		if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		} // no card has offered it, so the list has to know it
	}
	open, err := s.RuleSuggestions(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range open {
		if g.ID != id {
			continue
		}
		if !accept {
			return nil, s.store.DeclineSuggestion(ctx, id, g.BotID, s.clock())
		}
		rule := domain.ApprovalRule{ID: domain.NewID(), BotID: &g.BotID, Match: g.Match, Action: domain.ActionAllow, Description: g.Description, CreatedAt: domain.Now()}
		return &rule, s.store.CreateRule(ctx, rule)
	}
	return nil, store.ErrNotFound
}

// ruleDeleted: whoever deletes an allow rule does not want it suggested again.
func (s *Service) ruleDeleted(ctx context.Context, r domain.ApprovalRule) {
	if r.BotID != nil && r.Action == domain.ActionAllow {
		if err := s.store.DeclineSuggestion(ctx, suggestionID(*r.BotID, r.Match), *r.BotID, s.clock()); err != nil {
			s.log.Warn("approvals: remember a deleted rule", "err", err)
		}
	}
}
