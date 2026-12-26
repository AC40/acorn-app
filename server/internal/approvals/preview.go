package approvals

import (
	"context"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

// What a rule would have matched: the matcher that decides runs over what
// Acorn has kept, and nothing changes.

const (
	previewDays = 30
	previewList = 50 // requests in the answer; the count has no limit
)

// PreviewRule tells which requests of the last 30 days the rule in the editor
// would match. It stores nothing, and the end of the rule does not matter.
func (s *Service) PreviewRule(ctx context.Context, in domain.ApprovalRuleInput) (domain.RulePreview, error) {
	in.End = nil
	rule := domain.ApprovalRule{Action: domain.ActionAllow}
	if err := s.applyRule(ctx, &rule, in); err != nil {
		return domain.RulePreview{}, err
	}
	return s.preview(ctx, rule)
}

func (s *Service) preview(ctx context.Context, rule domain.ApprovalRule) (domain.RulePreview, error) {
	out := domain.RulePreview{Days: previewDays, Requests: []domain.PastRequest{}}
	kind := rule.Match.Kind
	for _, k := range []string{KindRead, KindSearch, KindThink} {
		out.Unlisted = out.Unlisted || kind == "" || kind == k || !rule.Match.Exact && Glob(kind, k)
	}
	if rule.Match.Server != "" {
		out.Unlisted = false // the agent's own reading has no server
	}
	add := func(list *[]domain.PastRequest, r domain.ApprovalRequest, whole, asked bool) {
		req := requestOf(r)
		// A card without "Always allow" is for a person each time. The class alone
		// does not say it: an old request has none.
		person := req.needsPerson() || asked && !offers(r, domain.DecisionAllowAlways)
		if noRules(r.Kind) || rule.Action == domain.ActionAllow && person {
			return
		}
		if !whole && rule.Match.Pattern != "" {
			// The pattern cannot be tried. Is it the only doubt?
			any := rule
			any.Match.Pattern = ""
			if ruleMatches(any, req) {
				out.Unclear++
			}
			return
		}
		if !ruleMatches(rule, req) {
			return
		}
		out.Matched++
		if len(*list) < previewList {
			p := domain.PastRequest{ID: r.ID, At: r.CreatedAt, BotID: r.BotID, Kind: r.Kind, Server: r.Server, Tool: r.Tool, Title: r.Title,
				Summary: r.Summary, Preview: domain.Truncate(domain.Deref(r.Preview), 300), State: r.State, Asked: asked}
			if p.Summary == "" {
				p.Summary = Summary(req)
			}
			*list = append(*list, p)
		}
	}
	// Both walks go from the newest to the oldest, so each list has its newest.
	var cards, decisions []domain.PastRequest
	bot, since := domain.Deref(rule.BotID), s.clock().Add(-previewDays*24*time.Hour)
	if err := s.store.EachRequestSince(ctx, bot, since, func(r domain.ApprovalRequest) { add(&cards, r, true, true) }); err != nil {
		return out, err
	}
	err := s.store.EachDecisionSince(ctx, bot, since, func(d domain.AutoDecision) {
		r := autoRequest(d)
		r.ID, r.CreatedAt, r.Summary, r.State = d.ID, d.At, d.Summary, domain.ApprovalAllowed
		if d.Decision == domain.ActionDeny {
			r.State = domain.ApprovalDenied
		}
		add(&decisions, r, keptWhole(d), false)
	})
	out.Requests = append(append(out.Requests, cards...), decisions...)
	slices.SortStableFunc(out.Requests, func(a, b domain.PastRequest) int { return b.At.Compare(a.At) })
	out.Requests = out.Requests[:min(len(out.Requests), previewList)]
	return out, err
}

// keptWhole reports whether a decision still holds what a pattern looks at:
// record cuts long commands and leaves out a long input.
func keptWhole(d domain.AutoDecision) bool {
	if d.Kind == KindSecret && len(d.Input) == 0 {
		return false
	}
	return !strings.HasSuffix(domain.Deref(d.Preview), "…") || len([]rune(*d.Preview)) <= recordedPreview
}
