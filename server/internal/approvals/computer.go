package approvals

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
)

const (
	ToolComputerApps  = "computer_apps"
	ToolComputerLook  = "computer_look"
	ToolComputerAct   = "computer_act"
	ToolComputerShell = "computer_shell"
)

const maxSteps = 20

type ComputerAct struct {
	Device string         `json:"device,omitempty"`
	App    string         `json:"app,omitempty"`
	Window *int           `json:"window,omitempty"`
	Steps  []ComputerStep `json:"steps"`
}

type ComputerStep struct {
	Do         string   `json:"do"`
	Element    string   `json:"element,omitempty"`
	Control    string   `json:"control,omitempty"`
	Name       string   `json:"name,omitempty"`
	Role       string   `json:"role,omitempty"`
	Action     string   `json:"action,omitempty"`
	Text       *string  `json:"text,omitempty"`
	Keys       string   `json:"keys,omitempty"`
	Target     string   `json:"target,omitempty"`
	Background *bool    `json:"background,omitempty"`
	X          *float64 `json:"x,omitempty"`
	Y          *float64 `json:"y,omitempty"`
	DX         *float64 `json:"dx,omitempty"`
	DY         *float64 `json:"dy,omitempty"`
	Button     string   `json:"button,omitempty"`
	Count      *int     `json:"count,omitempty"`
}

type oldTool struct {
	tool, title string
	class       domain.ToolClass
}

var stepTools = map[string]oldTool{
	"press":  {"computer_ui_press", "Press a control", domain.ToolClass{Effect: domain.Controls}},
	"fill":   {"computer_ui_set_value", "Fill in a field", domain.ToolClass{Effect: domain.Controls}},
	"type":   {"computer_type", "Type text", domain.ToolClass{Effect: domain.Controls}},
	"key":    {"computer_key", "Press keys", domain.ToolClass{Effect: domain.Controls}},
	"open":   {"computer_open", "Open", domain.ToolClass{Effect: domain.Controls, SpokenYesIsEnough: true}},
	"click":  {"computer_click", "Click", domain.ToolClass{Effect: domain.Controls}},
	"scroll": {"computer_scroll", "Scroll", domain.ToolClass{Effect: domain.Works}},
}

var stepFields = map[string][]string{
	"press":  {"element", "control", "name", "role", "action"},
	"fill":   {"element", "control", "name", "role", "text"},
	"type":   {"text"},
	"key":    {"keys"},
	"open":   {"target", "background"},
	"click":  {"x", "y", "button", "count"},
	"scroll": {"x", "y", "dx", "dy"},
}

func ParseComputerAct(raw json.RawMessage) (ComputerAct, error) {
	var a ComputerAct
	var loose map[string]json.RawMessage
	if json.Unmarshal(raw, &loose) == nil {
		var inText string
		if json.Unmarshal(loose["steps"], &inText) == nil && inText != "" {
			loose["steps"] = json.RawMessage(inText)
			if again, err := json.Marshal(loose); err == nil {
				raw = again
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	a.App = strings.TrimSpace(a.App)
	if len(a.Steps) == 0 {
		return a, errors.New("steps is empty")
	}
	if len(a.Steps) > maxSteps {
		return a, fmt.Errorf("%d steps are too many; %d is the limit", len(a.Steps), maxSteps)
	}
	for i := range a.Steps {
		if err := a.checkStep(&a.Steps[i]); err != nil {
			return a, fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return a, nil
}

func (a ComputerAct) checkStep(s *ComputerStep) error {
	fields, ok := stepFields[s.Do]
	if !ok {
		return fmt.Errorf("do is %q; it can be press, fill, type, key, open, click or scroll", s.Do)
	}
	s.Element, s.Name, s.Role = strings.TrimSpace(s.Element), strings.TrimSpace(s.Name), strings.TrimSpace(s.Role)
	var given map[string]json.RawMessage
	_ = json.Unmarshal(domain.MustJSON(s), &given)
	for f := range given {
		if f != "do" && !slices.Contains(fields, f) {
			return fmt.Errorf("%s does not use %s", s.Do, f)
		}
	}
	missing := func(f string) error { return fmt.Errorf("%s needs %s", s.Do, f) }
	switch s.Do {
	case "press", "fill":
		switch {
		case a.App == "":
			return missing("app, beside the steps")
		case s.Element == "" && s.Name == "":
			return missing("element (an id from computer_look) or name (the text on it)")
		case s.Element != "" && s.Name+s.Role != "":
			return errors.New("give element or name, not both")
		case s.Do == "fill" && s.Text == nil:
			return missing("text")
		}
	case "type":
		if s.Text == nil || *s.Text == "" {
			return missing("text")
		}
	case "key":
		if strings.TrimSpace(s.Keys) == "" {
			return missing("keys")
		}
	case "open":
		if strings.TrimSpace(s.Target) == "" {
			return missing("target")
		}
		if s.Background == nil {
			s.Background = domain.Ptr(true)
		}
	case "click", "scroll":
		if s.X == nil || s.Y == nil {
			return missing("x and y, in pixels of the picture of the whole screen")
		}
		if s.Do == "scroll" && (s.DX == nil || *s.DX == 0) && (s.DY == nil || *s.DY == 0) {
			return missing("dy or dx")
		}
		if s.Button != "" && s.Button != "left" && s.Button != "right" {
			return errors.New("button can be left or right")
		}
	}
	return nil
}

func (a ComputerAct) Class() domain.ToolClass {
	if len(a.Steps) == 1 {
		return stepTools[a.Steps[0].Do].class
	}
	class := domain.ToolClass{Effect: domain.Works}
	for _, s := range a.Steps {
		if stepTools[s.Do].class.Effect != domain.Works {
			class.Effect = domain.Controls
		}
	}
	return class
}

func (a ComputerAct) OldCall(i int) (action string, args map[string]any) {
	s := a.Steps[i]
	args = map[string]any{}
	put := func(k, v string) {
		if v != "" {
			args[k] = v
		}
	}
	number := func(k string, v *float64) {
		if v != nil {
			args[k] = *v
		}
	}
	switch s.Do {
	case "press", "fill":
		put("app", a.App)
		put("element", s.Element)
		put("query", s.Name)
		put("role", s.Role)
		put("action", s.Action)
		if a.Window != nil && s.Element == "" {
			args["window"] = *a.Window
		}
	case "type", "key":
		put("app", a.App)
		put("keys", s.Keys)
	case "open":
		put("target", s.Target)
		args["background"] = domain.Deref(s.Background)
	case "click", "scroll":
		number("x", s.X)
		number("y", s.Y)
		number("dx", s.DX)
		number("dy", s.DY)
		put("button", s.Button)
		if s.Count != nil {
			args["count"] = *s.Count
		}
	}
	if s.Text != nil {
		args["text"] = *s.Text
	}
	return strings.TrimPrefix(stepTools[s.Do].tool, "computer_"), args
}

func (a ComputerAct) Lines() []string {
	out := make([]string, len(a.Steps))
	for i, s := range a.Steps {
		out[i] = a.line(s)
	}
	return out
}

func (a ComputerAct) line(s ComputerStep) string {
	in := " in " + appWords(a.App)
	byName := a.Window != nil && s.Element == "" && (s.Do == "press" || s.Do == "fill")
	if a.App == "" {
		in = " where the cursor is, in the app in front"
	}
	control := quoteAll(s.Name)
	if s.Role != "" {
		control = "the " + plainOr(s.Role) + " " + control
	}
	if s.Element != "" {
		control = cmp.Or(s.Control, "the control") + " (" + plainOr(s.Element) + ")"
	} else if byName {
		in = fmt.Sprintf(" in window %d of %s", *a.Window, appWords(a.App))
	}
	switch s.Do {
	case "press":
		if s.Action != "" && s.Action != "press" {
			return "do “" + escape(s.Action) + "” on " + control + in
		}
		return "press " + control + in
	case "fill":
		return "fill " + control + " with " + quoteAll(domain.Deref(s.Text)) + in
	case "type":
		return "type " + quoteAll(domain.Deref(s.Text)) + in
	case "key":
		return "press the keys " + quoteAll(s.Keys) + in
	case "open":
		how := " and bring it to the front"
		if domain.Deref(s.Background) {
			how = " in the background"
		}
		return "open " + quoteAll(s.Target) + how
	case "click":
		verb := "click"
		if s.Button == "right" {
			verb = "right-click"
		}
		if n := domain.Deref(s.Count); n > 1 {
			verb = fmt.Sprintf("%s %d times", verb, n)
		}
		return fmt.Sprintf("%s at the point %s, %s of the screen, whatever is there", verb, coordinate(s.X), coordinate(s.Y))
	}
	return fmt.Sprintf("scroll by %s, %s at the point %s, %s of the screen", coordinate(s.DX), coordinate(s.DY), coordinate(s.X), coordinate(s.Y))
}

func coordinate(v *float64) string { return plainValue(domain.Deref(v)) }

func (a ComputerAct) Preview() string {
	lines := a.Lines()
	if len(lines) > 1 {
		for i := range lines {
			lines[i] = fmt.Sprintf("%d. %s", i+1, lines[i])
		}
	}
	if a.App != "" {
		lines = append(lines, "Then read what "+appWords(a.App)+" shows.")
	}
	if a.Device != "" {
		lines = append(lines, "On the computer "+quoteAll(a.Device)+".")
	}
	return strings.Join(lines, "\n")
}

const oldNotificationLimit = 280

func OldAppsHideSteps(r domain.ApprovalRequest) bool {
	if r.Kind != KindComputer || r.Server != "acorn" || r.Tool != ToolComputerAct {
		return false
	}
	warning := 0
	for _, w := range r.Warnings {
		warning = max(warning, len([]rune(w.Text))+len(". "))
	}
	what := cmp.Or(r.Summary, r.Title)
	if shown := strings.TrimSpace(domain.Deref(r.Preview)); !strings.Contains(what, shown) {
		what += "\n" + shown
	}
	return warning+len([]rune(what)) > oldNotificationLimit
}

func (a ComputerAct) summary() string {
	if len(a.Steps) == 1 {
		return domain.Truncate(oneLine(a.Lines()[0]), 200)
	}
	where := " on your computer"
	if a.App != "" {
		where = " in " + appWords(a.App)
	}
	return fmt.Sprintf("do %d steps%s", len(a.Steps), where)
}

func (a ComputerAct) parts(whole Request) []computerPart {
	out := make([]computerPart, len(a.Steps))
	for i, s := range a.Steps {
		_, args := a.OldCall(i)
		old := stepTools[s.Do]
		out[i] = computerPart{oldRequest(whole, old, args), []string{a.line(s)}}
		if m := controlName.FindStringSubmatch(s.Control); m != nil {
			out[i].words = append(out[i].words, m[1])
		}
	}
	return out
}

func oldRequest(whole Request, old oldTool, args map[string]any) Request {
	r := whole
	r.Tool, r.Class, r.Input = old.tool, old.class, domain.MustJSON(args)
	r.Preview, r.Title = ComputerPreview(r.Input), ToolTitle(old.title, r.Input)
	return r
}

var plainPath = regexp.MustCompile(`^[A-Za-z0-9_./~-]+$`)

func asCommand(req Request) Request {
	if !req.own() || req.Kind != KindComputer || req.Tool != readsFile.tool {
		return req
	}
	file, _ := inputMap(req.Input)["path"].(string)
	home, rest := "", file
	if plainPath.MatchString(file) {
		home, rest = file, ""
	} else if inHome, ok := strings.CutPrefix(file, "~/"); ok {
		home, rest = "~/", inHome
	}
	if rest != "" || file == "" {
		rest = "'" + strings.ReplaceAll(rest, "'", `'\''`) + "'"
	}
	line := "cat " + home + rest
	req.Tool, req.Class, req.Input, req.Preview = ToolComputerShell, domain.ToolClass{Effect: domain.RunsShell}, domain.MustJSON(map[string]any{"command": line}), line
	return req
}

func ComputerPreview(raw json.RawMessage) string {
	m := inputMap(raw)
	for _, k := range []string{"command", "script", "target", "path", "keys", "query", "element", "app", "text"} {
		if v, ok := m[k].(string); ok {
			return v
		}
	}
	return ""
}

func ToolTitle(title string, args json.RawMessage) string {
	m := inputMap(args)
	for _, k := range []string{"command", "text", "target", "name", "bot", "path", "keys"} {
		if v, ok := m[k].(string); ok && v != "" {
			return title + ": " + domain.Truncate(v, 80)
		}
	}
	return title
}

const (
	ShowOutline = "outline"
	ShowPicture = "picture"
	ShowBoth    = "both"
)

type ComputerLook struct {
	Device string `json:"device,omitempty"`
	App    string `json:"app,omitempty"`
	Window *int   `json:"window,omitempty"`
	Show   string `json:"show,omitempty"`
	Inside string `json:"inside,omitempty"`
	Full   bool   `json:"full,omitempty"`
}

func ParseComputerLook(raw json.RawMessage) (ComputerLook, error) {
	var l ComputerLook
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return l, errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	l.App, l.Inside = strings.TrimSpace(l.App), strings.TrimSpace(l.Inside)
	switch {
	case l.App == "" && (l.Window != nil || l.Inside != "" || l.Full || l.Show == ShowOutline || l.Show == ShowBoth):
		return l, errors.New("this needs app; without app you get a picture of the whole screen")
	case l.App == "":
		l.Show = ShowPicture
	case l.Show == "":
		l.Show = ShowOutline
	case l.Show != ShowOutline && l.Show != ShowPicture && l.Show != ShowBoth:
		return l, errors.New("show can be outline, picture or both")
	}
	return l, nil
}

func (l ComputerLook) forms() []oldTool {
	reads := domain.ToolClass{Effect: domain.Reads}
	outline, picture := oldTool{"computer_ui_tree", "Read an app's window", reads}, oldTool{"computer_window_screenshot", "Screenshot one window", reads}
	switch {
	case l.App == "":
		return []oldTool{{"computer_screenshot", "Take a screenshot", reads}}
	case l.Show == ShowPicture:
		return []oldTool{picture}
	case l.Show == ShowBoth:
		return []oldTool{outline, picture}
	}
	return []oldTool{outline}
}

func (l ComputerLook) form() string {
	switch {
	case l.App == "":
		return "picture of the whole screen"
	case l.Show == ShowPicture:
		return "picture of a window of "
	case l.Show == ShowBoth:
		return "text and picture of "
	}
	return "text of "
}

func (l ComputerLook) Preview() string {
	what := l.form()
	if l.App != "" {
		what += appWords(l.App)
	}
	if l.Device != "" {
		what += ", on the computer " + quoteAll(l.Device)
	}
	return what
}

func (l ComputerLook) summary() string {
	app := appWords(l.App)
	switch {
	case l.App == "":
		return "see your screen"
	case l.Show == ShowPicture:
		return "take a picture of " + app + " on your computer"
	case l.Show == ShowBoth:
		return "look at " + app + " on your computer and take a picture of it"
	}
	return "look at " + app + " on your computer"
}

func (l ComputerLook) parts(whole Request) []Request {
	var out []Request
	for _, f := range l.forms() {
		args := map[string]any{}
		if l.App != "" {
			args["app"] = l.App
		}
		out = append(out, oldRequest(whole, f, args))
	}
	return out
}

var (
	plainApp    = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._+&-]{0,59}$`)
	processID   = regexp.MustCompile(`^[0-9]+$`)
	controlName = regexp.MustCompile(`(?s)“(.*)”$`)
	plainRole   = regexp.MustCompile(`^[A-Za-z0-9.]{1,60}$`)
)

func appWords(app string) string {
	switch {
	case app == "":
		return "an app"
	case processID.MatchString(app):
		return "the app with the process number " + app
	case plainApp.MatchString(app) && len(strings.Fields(app)) <= 3 && !strings.Contains(app, "  ") && !strings.Contains(app, ". "):
		return app
	}
	return quoteAll(app)
}

func plainOr(s string) string {
	if plainRole.MatchString(s) {
		return s
	}
	return quoteAll(s)
}

var escapes = strings.NewReplacer(`\`, `\\`, "”", `\”`, "\n", "\n     ")

func escape(s string) string { return escapes.Replace(s) }

func quoteAll(s string) string { return "“" + escape(s) + "”" }

func ControlWords(role, name string) string {
	role = plainOr(cmp.Or(role, "control"))
	if name = oneLine(name); name == "" {
		return "the " + role + " without a name"
	}
	return "the " + role + " " + quoteAll(domain.Truncate(name, 80))
}
