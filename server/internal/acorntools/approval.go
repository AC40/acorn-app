package acorntools

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

type changesFunc func(ctx context.Context, call tools.Call) []domain.ApprovalChange

func (p *Provider) gated(t tools.Tool, preview func(json.RawMessage) string, changes changesFunc) tools.Tool {
	return p.gatedUnless(nil, t, preview, changes)
}

func (p *Provider) gatedUnless(harmless func(context.Context, tools.Call) bool, t tools.Tool, preview func(json.RawMessage) string, changes changesFunc) tools.Tool {
	inner := t.Handler
	t.InputSchema = withReason(t.InputSchema)
	t.Handler = func(ctx context.Context, call tools.Call) (tools.Result, error) {
		var reason string
		call.Args, reason = takeReason(call.Args)
		req := approvals.RequestFor(call, p.Engine.TurnOf(ctx, call))
		req.Title, req.Reason = approvals.ToolTitle(cmp.Or(t.Title, t.Name), call.Args), reason
		if changes != nil {
			req.Changes = changes(ctx, call)
			req.HidesPart = slices.ContainsFunc(req.Changes, isCut)
		}
		if preview != nil {
			req.Preview = preview(call.Args)
		}
		check := p.Approvals.Check
		if harmless != nil && harmless(ctx, call) {
			check = p.Approvals.CheckHarmless
		}
		d := check(ctx, req)
		if d.Allowed {
			return inner(ctx, call)
		}
		return tools.Error(d.Refused("nothing was done")), nil
	}
	return t
}

func isCut(c domain.ApprovalChange) bool {
	return slices.ContainsFunc([]string{c.Before, c.After}, func(s string) bool {
		return strings.HasSuffix(s, "…") && utf8.RuneCountInString(s) >= maxChangeText
	})
}

func denied(d approvals.Decision, said, expired string) string {
	if d.Outcome == approvals.OutcomeExpired {
		said = expired
	}
	if d.Answer != "" {
		said += " Note from the user: " + d.Answer
	}
	return said
}

var allowOrDeny = []domain.ApprovalOption{
	{ID: domain.DecisionAllowOnce, Name: "Allow", Kind: domain.DecisionAllowOnce},
	{ID: domain.DecisionDeny, Name: "Deny", Kind: domain.DecisionDeny},
}

func argString(key string) func(json.RawMessage) string {
	return func(raw json.RawMessage) string {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			if v, ok := m[key].(string); ok {
				return v
			}
		}
		return ""
	}
}

func withReason(schema json.RawMessage) json.RawMessage {
	var s map[string]any
	if json.Unmarshal(schema, &s) != nil {
		return schema
	}
	props, ok := s["properties"].(map[string]any)
	if !ok {
		return schema
	}
	if _, taken := props["reason"]; taken {
		return schema
	}
	props["reason"] = tools.Str("One short sentence for the user: why you do this. It is shown when they are asked to allow it.")
	return domain.MustJSON(s)
}

func takeReason(args json.RawMessage) (json.RawMessage, string) {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil || m["reason"] == nil {
		return args, ""
	}
	var reason string
	_ = json.Unmarshal(m["reason"], &reason)
	delete(m, "reason")
	return domain.MustJSON(m), reason
}
