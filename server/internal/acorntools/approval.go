package acorntools

import (
	"cmp"
	"context"
	"encoding/json"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

// changesFunc says what a call would change, before and after.
type changesFunc func(ctx context.Context, call tools.Call) []domain.ApprovalChange

// gated adds an approval check in front of a tool. preview and changes say
// what the card shows; both can be nil.
func (p *Provider) gated(t tools.Tool, preview func(json.RawMessage) string, changes changesFunc) tools.Tool {
	inner := t.Handler
	t.InputSchema = withReason(t.InputSchema)
	t.Handler = func(ctx context.Context, call tools.Call) (tools.Result, error) {
		var reason string
		call.Args, reason = takeReason(call.Args)
		req := approvals.RequestFor(call, p.Engine.TurnOf(ctx, call))
		req.Title, req.Reason = titleFor(t, call.Args), reason
		if changes != nil {
			req.Changes = changes(ctx, call)
		}
		if preview != nil {
			req.Preview = preview(call.Args)
		}
		d := p.Approvals.Check(ctx, req)
		if d.Allowed {
			return inner(ctx, call)
		}
		return tools.Error(d.Refused("nothing was done")), nil
	}
	return t
}

// denied is what the bot reads after a card that asked for more than a yes:
// said, or expired when nobody answered, and what the user wrote with it.
func denied(d approvals.Decision, said, expired string) string {
	if d.Outcome == approvals.OutcomeExpired {
		said = expired
	}
	if d.Answer != "" {
		said += " Note from the user: " + d.Answer
	}
	return said
}

// allowOrDeny are the buttons of a card that no rule can answer.
var allowOrDeny = []domain.ApprovalOption{
	{ID: domain.DecisionAllowOnce, Name: "Allow", Kind: domain.DecisionAllowOnce},
	{ID: domain.DecisionDeny, Name: "Deny", Kind: domain.DecisionDeny},
}

func titleFor(t tools.Tool, args json.RawMessage) string {
	title := cmp.Or(t.Title, t.Name)
	var m map[string]any
	if json.Unmarshal(args, &m) == nil {
		for _, k := range []string{"command", "text", "target", "name", "bot", "path", "keys"} {
			if v, ok := m[k].(string); ok && v != "" {
				return title + ": " + domain.Truncate(v, 80)
			}
		}
	}
	return title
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

// withReason adds the optional argument "reason" to a tool that asks for
// approval. It is taken out again before the tool sees the arguments.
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
