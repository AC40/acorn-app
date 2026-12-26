package apple

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

// ToolsFor implements tools.Provider: apple_data_status for every bot, and
// the tools of each kind the user gave the bot. A calendar account brings the
// tools of the calendar, too.
func (s *Service) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	grants, err := s.grants(ctx, botID)
	if err != nil {
		return nil, err
	}
	byKind := map[string]func() []tools.Tool{Calendar: s.calendarTools, Reminders: s.reminderTools, Contacts: s.contactTools, Notes: s.noteTools,
		Mail: s.mailTools, Messages: s.messageTools, Location: s.locationTools, Health: s.healthTools}
	out := []tools.Tool{s.statusTool()}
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

// --- building tools ---

// The classes of tools for the user's data. What goes out in their name and
// what is deleted cannot be taken back, so a person allows it each time.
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

// tool builds one tool. The handler gets typed arguments; an error it returns
// is text for the model. A reading tool is checked before its handler runs:
// presets allow it, a rule can ask or deny. A handler that changes something
// asks itself, when it knows what the card must show.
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

// card is what an approval shows.
type card struct {
	title, preview string
	// input is what the approval keeps; nil = the arguments of the call.
	input any
}

// allow asks for approval. The returned error tells the model why not.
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

// --- results ---

// fromOthers wraps a result that holds text of other people.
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

// page is one page of a list as a device sends it.
type page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next"`
}

// textPage is how many characters of a long text one call returns.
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

// --- apple_data_status ---

func (s *Service) statusTool() tools.Tool {
	return tools.Tool{Name: "apple_data_status", Title: "Check Apple data", Class: reads, Answer: tools.Kept, InputSchema: tools.Schema(tools.Props{}),
		Description: "Show which of the user's Apple data (" + names(every) + ") you may use, which device answers for it, and what the user must do when something is off or out of reach. Call it when a tool you need is missing.",
		Handler: func(ctx context.Context, call tools.Call) (tools.Result, error) {
			ov, err := s.Overview(ctx)
			if err != nil {
				return tools.Error(err.Error()), nil
			}
			name := "this bot"
			if b, err := s.Store.Bot(ctx, call.BotID); err == nil {
				name = b.Name
			}
			type row struct {
				Data   string `json:"data"`
				State  string `json:"state"`
				Device string `json:"device,omitempty"`
				ToDo   string `json:"toDo,omitempty"`
			}
			accounts, err := s.accounts(ctx, call.BotID)
			if err != nil {
				return tools.Error(err.Error()), nil
			}
			var rows []row
			for _, k := range kinds {
				r := row{Data: k.id}
				list := candidates(ov.Devices, k.id)
				switch granted := slices.Contains(ov.Bots[call.BotID], k.id); {
				case k.id == Calendar && len(accounts) > 0:
					if granted && len(list) > 0 {
						accounts = append(accounts, list[0])
					}
					r.State, r.Device = "ready", deviceNames(accounts)
				case granted && len(list) > 0:
					r.State, r.Device = "ready", list[0].Name
				case granted:
					r.State, r.ToDo = "not reachable", s.unavailable(ov.Devices, k.id).Error()
				case len(list) > 0:
					r.State, r.Device = "not allowed for you", list[0].Name
					r.ToDo = fmt.Sprintf("The user opens %s's settings in Acorn, Access, and turns on %s.", name, k.name)
				default:
					r.State, r.ToDo = "off", howToOffer(k.id).Error()+" In the same step they choose the bots that may use it."
				}
				rows = append(rows, r)
			}
			return tools.Text(tools.Table(tools.Props{"timeZone": s.loc(ctx).String()}, "appleData", rows, "")), nil
		}}
}

func timeOr(v *time.Time) time.Time {
	if v == nil {
		return time.Time{}
	}
	return *v
}
