package tools

import "context"

type joined []Provider

// Join returns a provider with the tools of all given providers.
func Join(ps ...Provider) Provider { return joined(ps) }

func (j joined) ToolsFor(ctx context.Context, botID string) ([]Tool, error) {
	var out []Tool
	for _, p := range j {
		ts, err := p.ToolsFor(ctx, botID)
		if err != nil {
			return nil, err
		}
		out = append(out, ts...)
	}
	return out, nil
}
