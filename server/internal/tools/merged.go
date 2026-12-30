package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"acorn/internal/domain"
)

type Args map[string]json.RawMessage

func (a Args) Has(names ...string) bool {
	return slices.ContainsFunc(names, func(n string) bool {
		switch string(bytes.Join(bytes.Fields(a[n]), nil)) {
		case "", "null", `""`, "false", "0", "[]", "{}":
			return false
		}
		return true
	})
}

func (a Args) True(name string) bool {
	v := strings.Trim(string(bytes.TrimSpace(a[name])), `"`)
	return strings.EqualFold(v, "true")
}

func (a Args) Int(name string) (n int) {
	_ = json.Unmarshal(a[name], &n)
	return n
}

func (a Args) Set(name string, v any) { a[name] = domain.MustJSON(v) }

func (a Args) Rename(from, to string) {
	if v, ok := a[from]; ok {
		delete(a, from)
		a[to] = v
	}
}

func (a Args) Drop(names ...string) {
	for _, n := range names {
		delete(a, n)
	}
}

type merged struct {
	forms []string
	pick  func(Args) string
}

var mergedTools = map[string]merged{}

func ListedName(tool string) string {
	for name, m := range mergedTools {
		if slices.Contains(m.forms, tool) {
			return name
		}
	}
	return tool
}

func NewNameOf(tool string) string {
	name := ListedName(tool)
	if name == tool || slices.Contains(mergedTools[name].forms, name) {
		return ""
	}
	return name
}

func FormOf(tool string, args json.RawMessage) string {
	in, m := Args{}, mergedTools[tool]
	if m.pick == nil || json.Unmarshal(args, &in) != nil {
		return tool
	}
	return m.pick(in)
}

func EachForm(t Tool, change func(Tool) Tool) Tool {
	if t.forms == nil {
		return change(t)
	}
	t.forms = slices.Clone(t.forms)
	for i := range t.forms {
		t.forms[i] = change(t.forms[i])
	}
	t.Handler = t.runForm
	return t
}

func (t Tool) Forms() []Tool { return slices.Clone(t.forms) }

func Merge(ts []Tool, t Tool, props Props) []Tool {
	names := mergedTools[t.Name].forms
	at := slices.IndexFunc(ts, func(f Tool) bool { return slices.Contains(names, f.Name) })
	if at < 0 {
		return ts
	}
	out := slices.Clone(ts)
	all := map[string]any{}
	for i, f := range out {
		if !slices.Contains(names, f.Name) {
			continue
		}
		t.forms = append(t.forms, Bind(f))
		maps.Copy(all, propsOf(f))
		out[i].Unlisted, out[i].Always = true, false
		if f.Name == t.Name {
			at = i
			t.Title, t.Description, t.Always = f.Title, cmp.Or(t.Description, f.Description), f.Always
		}
	}
	for name, p := range props {
		if all[name] = p; p == nil {
			delete(all, name)
		}
	}
	t.Class = sameOrUnknown(t.forms, func(f Tool) domain.ToolClass { return f.Class })
	t.Answer = sameOrUnknown(t.forms, func(f Tool) Answer { return f.Answer })
	t.Kind = sameOrUnknown(t.forms, func(f Tool) string { return f.Kind })
	t.InputSchema, t.takes = Schema(all, neededBy(t.forms, all)...), all
	t.Handler = t.runForm
	if out[at].Name == t.Name {
		out[at] = t
		return out
	}
	return slices.Insert(out, at, t)
}

func sameOrUnknown[V comparable](forms []Tool, of func(Tool) V) (unknown V) {
	v := of(forms[0])
	if slices.ContainsFunc(forms, func(f Tool) bool { return of(f) != v }) {
		return unknown
	}
	return v
}

type schemaParts struct {
	Properties map[string]any `json:"properties"`
	Required   []string       `json:"required"`
}

func partsOf(t Tool) (s schemaParts) {
	_ = json.Unmarshal(t.InputSchema, &s)
	return s
}

func propsOf(t Tool) map[string]any { return partsOf(t).Properties }

func neededBy(forms []Tool, all map[string]any) []string {
	return slices.DeleteFunc(partsOf(forms[0]).Required, func(name string) bool {
		return all[name] == nil || slices.ContainsFunc(forms, func(f Tool) bool { return !slices.Contains(partsOf(f).Required, name) })
	})
}

var harmless = []string{"limit", "cursor", "device", "offset", "skip", "reason"}

func (t Tool) runForm(ctx context.Context, call Call) (Result, error) {
	in := Args{}
	if len(call.Args) > 0 {
		if err := json.Unmarshal(call.Args, &in); err != nil {
			return Error("The arguments are not valid: " + err.Error()), nil
		}
	}
	name := mergedTools[t.Name].pick(in)
	i := slices.IndexFunc(t.forms, func(f Tool) bool { return f.Name == name })
	if i < 0 {
		return Error("You may not use this part of " + t.Name + "."), nil
	}
	f := t.forms[i]
	own := propsOf(f)
	for _, k := range slices.Sorted(maps.Keys(in)) {
		if _, known := t.takes[k]; !known || own[k] != nil {
			continue
		}
		if in.Has(k) && !slices.Contains(harmless, k) && (!in.True(k) || slices.ContainsFunc(t.forms, func(f Tool) bool { return propsOf(f)[k] != nil })) {
			return Error(fmt.Sprintf("%s does not go with the other arguments: they mean “%s”. Nothing was done.", k, cmp.Or(f.Title, strings.ReplaceAll(f.Name, "_", " ")))), nil
		}
		delete(in, k)
	}
	call.Args = domain.MustJSON(in)
	return f.Handler(ctx, call)
}
