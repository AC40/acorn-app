package approvals

import (
	"context"
	"slices"
	"time"

	"acorn/internal/domain"
)

const (
	previewDays = 30
	previewList = 50
)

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
		out.Unlisted = false
	}
	add := func(list *[]domain.PastRequest, r domain.ApprovalRequest, whole, asked bool) {
		req := requestOf(r)
		person := req.needsPerson() || asked && !offers(r, domain.DecisionAllowAlways)
		if noRules(r.Kind) || rule.Action == domain.ActionAllow && person {
			return
		}
		if !whole && rule.Match.Pattern != "" {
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
