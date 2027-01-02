package approvals

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"acorn/internal/domain"
)

func ShownInFull(req Request) bool {
	if req.HidesPart {
		return false
	}
	if acornWritesTheCard(req) {
		return true
	}
	in := inputMap(req.Input)
	byAgent := req.Server == ""
	if byAgent && req.Kind == KindExecute {
		command := commandIn(in)
		return command != "" && command == strings.TrimSpace(req.Preview) && runsAtHome(in, req.Home)
	}
	if byAgent && (req.Kind == KindEdit || in == nil) {
		return false
	}
	if in == nil {
		return len(req.Input) == 0 || string(req.Input) == "null"
	}
	for k, v := range in {
		if !(req.own() && changesNothing(req.Kind, k)) && !req.shows(v) {
			return false
		}
	}
	return true
}

func acornWritesTheCard(req Request) bool {
	if req.Kind == KindSite {
		return true
	}
	return req.Server == "acorn" && (req.Kind == KindApple || req.Kind == KindMail || req.Class.SendsEmail() || len(req.Changes) > 0 ||
		req.Tool == ToolComputerAct || req.Tool == ToolComputerLook)
}

func changesNothing(kind, field string) bool {
	switch field {
	case "description", "justification", "reason", "timeout", "timeoutSeconds":
		return true
	case "limit", "offset":
		return kind == KindRead
	}
	return false
}

func runsAtHome(in map[string]any, home string) bool {
	for _, k := range []string{"cwd", "workdir", "working_directory", "workingDirectory", "directory", "dir_path"} {
		if dir, _ := in[k].(string); dir != "" && !sameFolder(dir, home) {
			return false
		}
	}
	return true
}

func sameFolder(a, b string) bool {
	if !filepath.IsAbs(a) || !filepath.IsAbs(b) {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	realA, errA := filepath.EvalSymlinks(a)
	realB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && realA == realB
}

func commandIn(in map[string]any) string {
	for _, k := range []string{"command", "cmd"} {
		switch v := in[k].(type) {
		case string:
			if v != "" {
				return strings.TrimSpace(v)
			}
		case []any:
			var parts []string
			for _, p := range v {
				if s, ok := p.(string); ok {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				return strings.TrimSpace(strings.Join(parts, " "))
			}
		}
	}
	return ""
}

func (r Request) shows(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		v = strings.TrimSpace(v)
		return v == "" || v == strings.TrimSpace(r.Preview) || containsWhole(r.textOfAcorn(), v)
	case []any:
		for _, e := range v {
			if !r.shows(e) {
				return false
			}
		}
		return true
	case map[string]any:
		return len(v) == 0
	}
	return false
}

func (r Request) textOfAcorn() string {
	switch {
	case r.Server == "acorn" || r.Kind == KindSecret:
		return r.Title + "\n" + Summary(r) + "\n" + r.Preview
	case r.Server == "":
		return Summary(r)
	}
	return ""
}

func containsWhole(text, part string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], part)
		if i < 0 {
			return false
		}
		i += from
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		after, _ := utf8.DecodeRuneInString(text[i+len(part):])
		if !inWord(before) && !inWord(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		from = i + size
	}
}

func inWord(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func visibleChanges(list []domain.ApprovalChange) []domain.ApprovalChange {
	out := make([]domain.ApprovalChange, len(list))
	for i, c := range list {
		out[i] = domain.ApprovalChange{Label: Visible(c.Label), Before: Visible(c.Before), After: Visible(c.After)}
	}
	return out
}
