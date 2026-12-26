package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"acorn/internal/domain"
)

// The parts that tools are built from: schemas of arguments, handlers with
// typed arguments, and lists in an answer.

// Props are the properties of a JSON Schema object, or one of them.
type Props = map[string]any

func Str(desc string) Props  { return Props{"type": "string", "description": desc} }
func Int(desc string) Props  { return Props{"type": "integer", "description": desc} }
func Num(desc string) Props  { return Props{"type": "number", "description": desc} }
func Flag(desc string) Props { return Props{"type": "boolean", "description": desc} }
func Enum[T ~string](desc string, values ...T) Props {
	return Props{"type": "string", "description": desc, "enum": values}
}

// List is a list of texts.
func List(desc string) Props {
	return Props{"type": "array", "items": Props{"type": "string"}, "description": desc}
}

// Schema is the InputSchema of a tool with these arguments and no others.
func Schema(p Props, required ...string) json.RawMessage {
	s := Props{"type": "object", "properties": p, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return domain.MustJSON(s)
}

// Handle makes the Handler of a tool from a function with typed arguments. An
// error of fn becomes a result that the model reads, in the words of say.
func Handle[T any](say func(error) string, fn func(ctx context.Context, call Call, args T) (Result, error)) func(context.Context, Call) (Result, error) {
	return func(ctx context.Context, call Call) (Result, error) {
		var args T
		if len(call.Args) > 0 {
			if err := json.Unmarshal(call.Args, &args); err != nil {
				return Error("The arguments are not valid: " + err.Error()), nil
			}
		}
		res, err := fn(ctx, call, args)
		if err != nil {
			return Error(say(err)), nil
		}
		return res, nil
	}
}

// Table writes the head and then one line for each row, so that a long list
// stays small and easy to read. next leads to the page after this one.
func Table[T any](head Props, name string, rows []T, next string) string {
	var b strings.Builder
	b.WriteString("{")
	for _, k := range slices.Sorted(maps.Keys(head)) {
		fmt.Fprintf(&b, "%q: %s, ", k, Compact(head[k]))
	}
	fmt.Fprintf(&b, "%q: [", name)
	for i, r := range rows {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n" + Compact(r))
	}
	b.WriteString("]")
	if next != "" {
		fmt.Fprintf(&b, ",\n\"next\": %q", next)
	}
	b.WriteString("}")
	return b.String()
}

// Compact marshals without escaping <, > and &.
func Compact(v any) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return "null"
	}
	return strings.TrimRight(b.String(), "\n")
}
