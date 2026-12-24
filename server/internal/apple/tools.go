package apple

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

// ToolsFor implements tools.Provider: apple_data_status for every bot, and
// the tools of each kind the user gave the bot.
func (s *Service) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	grants := s.Grants(ctx, botID)
	out := []tools.Tool{s.statusTool()}
	for _, k := range grants {
		switch k {
		case Calendar:
			out = append(out, s.calendarTools()...)
		case Reminders:
			out = append(out, s.reminderTools()...)
		case Contacts:
			out = append(out, s.contactTools()...)
		case Notes:
			out = append(out, s.noteTools()...)
		case Mail:
			out = append(out, s.mailTools()...)
		case Messages:
			out = append(out, s.messageTools()...)
		case Location:
			out = append(out, s.locationTools()...)
		case Health:
			out = append(out, s.healthTools()...)
		}
	}
	return out, nil
}

// --- building tools ---

var yes, no = true, false

// Effects of a tool.
const (
	reads = iota
	changes
	deletes
	sends
)

func annotations(title string, effect int) tools.Annotations {
	a := tools.Annotations{Title: title, ReadOnlyHint: &no, DestructiveHint: &no}
	switch effect {
	case reads:
		a.ReadOnlyHint = &yes
	case deletes:
		a.DestructiveHint = &yes
	case sends:
		a.OpenWorldHint = &yes
	}
	return a
}

type props = map[string]any

func str(d string) props { return props{"type": "string", "description": d} }
func num(d string) props { return props{"type": "integer", "description": d} }
func flag(d string) props {
	return props{"type": "boolean", "description": d}
}
func enum(d string, vals ...string) props {
	return props{"type": "string", "description": d, "enum": vals}
}
func list(d string) props {
	return props{"type": "array", "items": props{"type": "string"}, "description": d}
}

func schema(p props, required ...string) json.RawMessage {
	m := props{"type": "object", "properties": p, "additionalProperties": false}
	if len(required) > 0 {
		m["required"] = required
	}
	return domain.MustJSON(m)
}

const (
	deviceHelp = "Name of the user's device to ask (default: the best one that can answer)."
	cursorHelp = "The \"next\" value of the last result, to get the page after it. Keep the other arguments the same."
)

// tool builds one tool. The handler gets typed arguments; an error it returns
// is text for the model.
func tool[T any](name, title, desc string, effect int, sch json.RawMessage, fn func(ctx context.Context, call tools.Call, a T) (tools.Result, error)) tools.Tool {
	kind := approvals.KindApple
	return tools.Tool{Name: name, Kind: kind, Description: desc, InputSchema: sch, Annotations: annotations(title, effect),
		Handler: func(ctx context.Context, call tools.Call) (tools.Result, error) {
			var a T
			if len(call.Args) > 0 {
				if err := json.Unmarshal(call.Args, &a); err != nil {
					return tools.Error("The arguments are not valid: " + err.Error()), nil
				}
			}
			res, err := fn(ctx, call, a)
			if err != nil {
				return tools.Error(err.Error()), nil
			}
			return res, nil
		}}
}

// card is what an approval shows.
type card struct {
	tool, title, preview string
	input                any
	effect               int
}

// allow asks for approval. The returned error tells the model why not.
func (s *Service) allow(ctx context.Context, call tools.Call, c card) error {
	if s.Approvals == nil {
		return nil
	}
	ann := annotations(c.title, c.effect)
	input := call.Args
	if c.input != nil {
		input = domain.MustJSON(c.input)
	}
	d := s.Approvals.Check(ctx, approvals.Request{BotID: call.BotID, TurnID: s.turnOf(ctx, call), Kind: approvals.KindApple, Server: "acorn", Tool: c.tool,
		Title: c.title, Preview: c.preview, Input: input, ReadOnly: ann.ReadOnlyHint, Destructive: ann.DestructiveHint})
	if d.Allowed {
		return nil
	}
	msg := "The user did not allow this, so nothing was done."
	switch d.Outcome {
	case approvals.OutcomeExpired:
		msg = "Nobody answered the approval request in time, so nothing was done."
	case approvals.OutcomeRule, approvals.OutcomePreset:
		msg = "An approval rule blocks this, so nothing was done."
	}
	if t := d.DenialText(); t != "" {
		msg = t
	} else if d.Answer != "" {
		msg += " Note from the user: " + d.Answer
	}
	return modelError{msg}
}

func (s *Service) turnOf(ctx context.Context, call tools.Call) string {
	if call.TurnID != "" || s.Turn == nil {
		return call.TurnID
	}
	return s.Turn(ctx, call)
}

// mayRead checks a reading tool: presets allow it, a rule can ask or deny.
func (s *Service) mayRead(ctx context.Context, call tools.Call, tool, title string) error {
	return s.allow(ctx, call, card{tool: tool, title: title, effect: reads})
}

// --- results ---

// table writes a result: the head, then one line for each row, so that a long
// list stays small and easy to read.
func table(head props, name string, rows []any, next string) string {
	var b bytes.Buffer
	b.WriteString("{")
	keys := make([]string, 0, len(head))
	for k := range head {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "%q: %s, ", k, compact(head[k]))
	}
	fmt.Fprintf(&b, "%q: [", name)
	for i, r := range rows {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n" + compact(r))
	}
	b.WriteString("]")
	if next != "" {
		fmt.Fprintf(&b, ",\n\"next\": %q", next)
	}
	b.WriteString("}")
	return b.String()
}

// compact marshals without escaping <, > and &.
func compact(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return "null"
	}
	return strings.TrimRight(b.String(), "\n")
}

// fromOthers wraps a result that holds text of other people.
func (s *Service) fromOthers(ctx context.Context, call tools.Call, kind string, d Device, text string) tools.Result {
	return tools.Text(outside.Wrap(ctx, outside.Source{Kind: kind, Label: Name(kind) + " on " + d.Name, BotID: call.BotID, TurnID: s.turnOf(ctx, call)}, text))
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

// askPage asks for a page of a list. A cursor leads back to its device.
func (s *Service) askPage(ctx context.Context, r request, cursor string, out any) (Device, error) {
	if cursor == "" {
		return s.ask(ctx, r, out)
	}
	d, err := s.askID(ctx, cursor, "cursor", r, out)
	return d, err
}

func nextCursor(d Device, next string) string { return tagID(d, next) }

// rawID gives a device its own id back, when the model named something from
// another device's list, this is an error.
func rawID(d Device, id string) (string, error) {
	_, raw, err := deviceOfID([]Device{d}, id)
	if err != nil {
		return "", errorf("%q is not an id of %s. Use ids of one device together.", id, d.Name)
	}
	return raw, nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// --- apple_data_status ---

func (s *Service) statusTool() tools.Tool {
	t := tool("apple_data_status", "Check Apple data", "Show which of the user's Apple data (calendar, reminders, contacts, notes, mail, messages, location, Health) you may use, which device answers for it, and what the user must do when something is off or out of reach. Call it when a tool you need is missing.",
		reads, schema(props{}), func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			ov, err := s.Overview(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			name := "this bot"
			if b, err := s.Store.Bot(ctx, call.BotID); err == nil {
				name = b.Name
			}
			var rows []any
			for _, k := range Kinds {
				row := struct {
					Data   string `json:"data"`
					State  string `json:"state"`
					Device string `json:"device,omitempty"`
					ToDo   string `json:"toDo,omitempty"`
				}{Data: k}
				list := candidates(ov.Devices, k)
				granted := slices.Contains(ov.Bots[call.BotID], k)
				grant := fmt.Sprintf("The user opens %s's settings in Acorn, Apple Data, and turns on %s.", name, Name(k))
				switch {
				case granted && len(list) > 0:
					row.State, row.Device = "ready", list[0].Name
				case granted:
					row.State, row.ToDo = "not reachable", unavailable(ov.Devices, k, s.Now()).Error()
				case len(list) > 0:
					row.State, row.Device, row.ToDo = "not allowed for you", list[0].Name, grant
				default:
					row.State, row.ToDo = "off", howToOffer(k)+". In the same step they choose the bots that may use it."
				}
				rows = append(rows, row)
			}
			return tools.Text(table(props{"timeZone": s.loc(ctx).String()}, "appleData", rows, "")), nil
		})
	t.Kind = "acorn"
	return t
}

func timeOr(v *time.Time) time.Time {
	if v == nil {
		return time.Time{}
	}
	return *v
}
