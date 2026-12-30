package apple

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

func (s *Service) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	grants, err := s.grants(ctx, botID)
	if err != nil {
		return nil, err
	}
	byKind := map[string]func() []tools.Tool{Calendar: s.calendarTools, Reminders: s.reminderTools, Contacts: s.contactTools, Notes: s.noteTools,
		Messages: s.messageTools, Location: s.locationTools, Health: s.healthTools}
	out := []tools.Tool{s.goneTool()}
	for _, k := range grants {
		out = append(out, byKind[k]()...)
	}
	if !slices.Contains(grants, Calendar) {
		accounts, err := s.accounts(ctx, botID)
		if err != nil {
			return nil, err
		}
		if len(accounts) > 0 {
			out = append(out, s.calendarTools()...)
		}
	}
	return out, nil
}

var (
	reads   = domain.ToolClass{Effect: domain.Reads}
	changes = domain.ToolClass{Effect: domain.Works}
	deletes = domain.ToolClass{Effect: domain.Deletes, Asks: domain.Person}
	sends   = domain.ToolClass{Effect: domain.Sends, Asks: domain.Person}
)

const (
	deviceHelp = "Name of the user's device to ask (default: the best one that can answer)."
	cursorHelp = "The \"next\" value of the last result, to get the page after it. Keep the other arguments the same."
)

func tool[T any](s *Service, name, title, desc string, c domain.ToolClass, ans tools.Answer, sch json.RawMessage, fn func(ctx context.Context, call tools.Call, a T) (tools.Result, error)) tools.Tool {
	return tools.Bind(tools.Tool{Name: name, Kind: approvals.KindApple, Description: desc, InputSchema: sch, Title: title, Class: c, Answer: ans,
		Handler: tools.Handle(error.Error, func(ctx context.Context, call tools.Call, a T) (tools.Result, error) {
			if c.Effect == domain.Reads {
				if err := s.allow(ctx, call, card{title: title}); err != nil {
					return tools.Result{}, err
				}
			}
			return fn(ctx, call, a)
		})})
}

type card struct {
	title, preview string
	input          any
}

func (s *Service) allow(ctx context.Context, call tools.Call, c card) error {
	r := approvals.RequestFor(call, s.Engine.TurnOf(ctx, call))
	r.Title, r.Preview = c.title, c.preview
	if c.input != nil {
		r.Input = domain.MustJSON(c.input)
	}
	d := s.Approvals.Check(ctx, r)
	if d.Allowed {
		return nil
	}
	return errorf("%s", d.Refused("nothing was done"))
}

func (s *Service) fromOthers(ctx context.Context, call tools.Call, kind string, d Device, text string) tools.Result {
	return tools.Text(outside.Read(ctx, s.Approvals, outside.Source{Kind: kind, Label: info(kind).name + " on " + d.Name, BotID: call.BotID, TurnID: s.Engine.TurnOf(ctx, call)}, text))
}

func limitOr(n, def, max int) int {
	switch {
	case n <= 0:
		return def
	case n > max:
		return max
	}
	return n
}

type page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next"`
}

const textPage = 16000

// nextOffset is where the page after this one starts, 0 at the end. The device
// counts characters as people see them ("🇳🇵" is one) and the runes here are
// more, so the length of the text that came says nothing.
func nextOffset(offset, length int) int {
	if offset+textPage < length {
		return offset + textPage
	}
	return 0
}

func (s *Service) goneTool() tools.Tool {
	return tools.Tool{Name: "apple_data_status", Title: "Check Apple data", Class: reads, Answer: tools.Kept, InputSchema: tools.Schema(tools.Props{}), Unlisted: true,
		Description: "Gone: the system prompt says which Apple data a bot may use.",
		Handler: func(ctx context.Context, call tools.Call) (tools.Result, error) {
			text := "The tool apple_data_status is gone. This is how it stands now:\n" + s.Prompt(ctx, call.BotID)
			return tools.Text(strings.TrimSpace(text)), nil
		}}
}

func timeOr(v *time.Time) time.Time {
	if v == nil {
		return time.Time{}
	}
	return *v
}
