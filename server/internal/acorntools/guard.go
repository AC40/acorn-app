package acorntools

import (
	"cmp"
	"context"
	"time"

	"acorn/internal/outside"
	"acorn/internal/tools"
)

// Guard stands between the tools of a bot and its brain. It goes by what each
// tool says of its answers (tools.Answer).
func (p *Provider) Guard(inner tools.Provider) tools.Provider { return guard{p, inner} }

type guard struct {
	p     *Provider
	inner tools.Provider
}

func (g guard) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	ts, err := g.inner.ToolsFor(ctx, botID)
	for i := range ts {
		ts[i] = g.p.guarded(ts[i])
	}
	return ts, err
}

// guarded takes what is forgotten out of the answers of a tool, and marks text
// of others when the tool has not done it.
func (p *Provider) guarded(t tools.Tool) tools.Tool {
	inner := t.Handler
	t.Handler = func(ctx context.Context, call tools.Call) (tools.Result, error) {
		ctx, marked := outside.Watch(ctx)
		res, err := inner(ctx, call)
		if err != nil {
			return res, err
		}
		if t.Answer.Cleaned() {
			h, err := p.Memory.Hidden(ctx, call.BotID)
			if err != nil {
				return tools.Result{}, err
			}
			for i := range res.Content {
				res.Content[i].Text = h.Text(time.Time{}, res.Content[i].Text)
			}
		}
		if t.Answer.Marked() && !res.IsError && !marked() {
			src := outside.Source{Kind: "tool", Label: cmp.Or(t.Title, t.Name), BotID: call.BotID, TurnID: p.Engine.TurnOf(ctx, call)}
			p.Approvals.MarkOutside(ctx, src)
			res = fenced(res, src.Label)
		}
		return res, nil
	}
	return t
}

// fenced puts a fence around all parts of a result.
func fenced(r tools.Result, label string) tools.Result {
	begin, end := outside.Fence(label)
	r.Content = append(append(tools.Text(begin).Content, r.Content...), tools.Text(end).Content...)
	return r
}
