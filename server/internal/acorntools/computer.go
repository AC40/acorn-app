package acorntools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/tools"
	"acorn/internal/vault"
)

const noComputer = "No computer is available. Ask the user to open the Acorn app on their Mac and turn on \"Let bots use this Mac\"."

type oldComputerTool struct {
	action, title string
	class         domain.ToolClass
	shows         string
	secrets       bool
}

var oldComputerTools = map[string]oldComputerTool{
	"computer_screenshot":        {action: "screenshot", title: "Take a screenshot", class: waits, shows: "The screen"},
	"computer_click":             {action: "click", title: "Click", class: controls},
	"computer_type":              {action: "type", title: "Type text", class: controls, secrets: true},
	"computer_key":               {action: "key", title: "Press keys", class: controls},
	"computer_scroll":            {action: "scroll", title: "Scroll", class: works},
	"computer_open":              {action: "open", title: "Open", class: domain.ToolClass{Effect: domain.Controls, SpokenYesIsEnough: true}},
	"computer_ui_tree":           {action: "ui_tree", title: "Read an app's window", class: waits, shows: "A window"},
	"computer_ui_press":          {action: "ui_press", title: "Press a control", class: controls},
	"computer_ui_set_value":      {action: "ui_set_value", title: "Fill in a field", class: controls, secrets: true},
	"computer_window_screenshot": {action: "window_screenshot", title: "Screenshot one window", class: waits, shows: "A window"},
	"computer_applescript":       {action: "applescript", title: "Run AppleScript", class: domain.ToolClass{Effect: domain.RunsCode}, shows: "A script"},
	"computer_read_file":         {action: "read_file", title: "Read a file", class: controls, shows: "A file"},
	"computer_write_file":        {action: "write_file", title: "Write a file", class: controls},
}

func (p *Provider) computerTools() []tools.Tool {
	device := tools.Str("Name of the computer. Only needed when there are several.")
	app := tools.Str("The app: name (\"Mail\") or bundle id. It has to be open.")
	window := tools.Num("Only this window of the app (0 = front).")
	step := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"do"}, "properties": map[string]any{
		"do":         tools.Enum("What to do.", "press", "fill", "type", "key", "open", "click", "scroll"),
		"element":    tools.Str("press, fill: id from computer_look, like w0.3.1."),
		"name":       tools.Str("press, fill: in place of element, the text on the control, like Send."),
		"role":       tools.Str("With name: button, menuitem, checkbox, textfield."),
		"action":     tools.Str("press: another action of the control: showmenu, increment, decrement, pick, confirm, open."),
		"text":       tools.Str("fill: the new value (on or off for a checkbox). type: text for the focused field. {{secret:NAME}} becomes a secret that you never see."),
		"keys":       tools.Str("key: like cmd+s, return, escape."),
		"target":     tools.Str("open: app name, URL or path."),
		"background": tools.Flag("open: false brings it to the front. Default true."),
		"x":          tools.Num("click, scroll: pixel in the picture of the whole screen."),
		"y":          tools.Num("click, scroll."),
		"button":     tools.Enum("click.", "left", "right"),
		"count":      tools.Num("click: 2 = double click."),
		"dx":         tools.Num("scroll: pixels to the right."),
		"dy":         tools.Num("scroll: pixels down."),
	}}
	out := []tools.Tool{
		{Name: approvals.ToolComputerApps, Title: "See the open apps", Kind: approvals.KindComputer, Class: waits, Answer: tools.Clean,
			Description: "List the user's computers that bots may use and the apps that are open there.",
			InputSchema: withReason(tools.Schema(tools.Props{"device": device})), Handler: p.computerApps},
		{Name: approvals.ToolComputerLook, Title: "Look at an app", Kind: approvals.KindComputer, Class: waits, Answer: tools.Others,
			Description: "Read an app on the user's computer in the background: its buttons, fields, text and menus as an outline with ids for computer_act. " +
				"Called again, it tells only what changed. Without app: a picture of the whole screen, for when nothing else works.",
			InputSchema: withReason(tools.Schema(tools.Props{"app": app, "window": window, "device": device,
				"show":   tools.Enum("outline (default), picture of the window, or both.", approvals.ShowOutline, approvals.ShowPicture, approvals.ShowBoth),
				"inside": tools.Str("Only what is inside this element id, in full."),
				"full":   tools.Flag("Everything again, also what did not change or was left out."),
			})), Handler: p.computerLook},
		{Name: approvals.ToolComputerAct, Title: "Act in an app", Kind: approvals.KindComputer, Class: controls, Answer: tools.HandledByTool,
			Description: "Do steps in one app on the user's computer, in order. It stops at the first step that fails, waits for the app and returns what changed. " +
				"Put all steps you are sure of into one call. press, fill, type and key with app work in the background. " +
				"click and scroll move the user's pointer: only when an app has no usable outline.",
			InputSchema: withReason(tools.Schema(tools.Props{"app": app, "window": window, "device": device,
				"steps": map[string]any{"type": "array", "minItems": 1, "maxItems": 20, "items": step},
			}, "steps")), Handler: p.computerAct},
		p.gated(tools.Tool{Name: approvals.ToolComputerShell, Title: "Run a command", Kind: approvals.KindComputer, Class: domain.ToolClass{Effect: domain.RunsShell}, Answer: tools.Others,
			Description: "Run a shell command (zsh) on the user's computer, also to read and write files there and to run AppleScript (osascript -e '…').",
			InputSchema: tools.Schema(tools.Props{"command": tools.Str("Command line."), "timeoutSeconds": tools.Num("Default 60, max 600."), "device": device}, "command"),
			Handler:     p.computerHandler(oldComputerTool{action: "shell", shows: "A command"})}, approvals.ComputerPreview, nil),
	}
	for name, old := range oldComputerTools {
		t := tools.Tool{Name: name, Kind: approvals.KindComputer, Title: old.title, Class: old.class, Answer: tools.Clean, Unlisted: true,
			Description: "Old name.", InputSchema: tools.Schema(tools.Props{}), Handler: p.computerHandler(old)}
		if old.shows != "" {
			t.Answer = tools.Others
		}
		out = append(out, p.gated(t, approvals.ComputerPreview, nil))
	}
	return append(out, tools.Tool{Name: "computer_devices", Title: "See the computers", Class: waits, Answer: tools.Clean, Unlisted: true,
		Description: "Old name.", InputSchema: tools.Schema(tools.Props{}),
		Handler: handler(func(ctx context.Context, _ tools.Call, _ struct{}) (tools.Result, error) {
			ds, err := p.Computer.Devices(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			return tools.Text(devicesText(ds, nil).own), nil
		})})
}

type onComputer struct {
	p    *Provider
	bot  domain.Bot
	at   engine.CallPlace
	dev  domain.Device
	hide *vault.Scrubber
}

var errNoVault = errors.New("nothing was done: the vault cannot be read, so secrets could show up in the result. Try again.")

func (p *Provider) computerOf(ctx context.Context, call tools.Call, ref string) (onComputer, error) {
	bot, at, err := p.callBot(ctx, call)
	if err != nil {
		return onComputer{}, errors.New(friendly(err))
	}
	dev, err := p.Computer.Pick(ctx, ref)
	if err != nil {
		return onComputer{}, err
	}
	known, err := p.Store.SecretsOfBot(ctx, bot)
	if err != nil {
		return onComputer{}, errNoVault
	}
	return onComputer{p, bot, at, dev, scrubberFor(known, nil)}, nil
}

func (c *onComputer) do(ctx context.Context, action string, args map[string]any, timeout time.Duration) (json.RawMessage, error) {
	return c.p.Computer.DoIn(ctx, c.bot.ThreadID, c.dev.ID, c.bot.ID, c.bot.Name, action, args, timeout)
}

func (c *onComputer) fillSecrets(ctx context.Context, texts ...*string) error {
	used := map[string]string{}
	for _, text := range texts {
		full, err := vault.Expand(ctx, *text, func(ctx context.Context, name string) (string, error) {
			return c.p.Store.SecretForBot(ctx, c.bot, name)
		}, used)
		if err != nil {
			return errors.Unwrap(err)
		}
		*text = full
	}
	if len(used) == 0 {
		return nil
	}
	known, err := c.p.Store.SecretsOfBot(ctx, c.bot)
	if err != nil {
		return errNoVault
	}
	c.hide = scrubberFor(known, used)
	return nil
}

func (p *Provider) computerHandler(old oldComputerTool) func(context.Context, tools.Call) (tools.Result, error) {
	return func(ctx context.Context, call tools.Call) (tools.Result, error) {
		args := map[string]any{}
		if len(call.Args) > 0 {
			if err := json.Unmarshal(call.Args, &args); err != nil {
				return tools.Error("the arguments are not valid: " + err.Error()), nil
			}
		}
		if v, ok := args["value"].(string); ok && args["text"] == nil && old.action == "ui_set_value" {
			args["text"] = v
			delete(args, "value")
		}
		ref, _ := args["device"].(string)
		delete(args, "device")
		c, err := p.computerOf(ctx, call, ref)
		if err != nil {
			return tools.Error(err.Error()), nil
		}
		if text, ok := args["text"].(string); ok && old.secrets {
			if err := c.fillSecrets(ctx, &text); err != nil {
				return tools.Error(err.Error()), nil
			}
			args["text"] = text
		}
		if content, ok := args["content"].(string); ok && old.action == "write_file" {
			args["contentBase64"] = base64.StdEncoding.EncodeToString([]byte(content))
			delete(args, "content")
		}
		timeout := time.Duration(0)
		if old.action == "shell" {
			timeout = shellTimeout(args)
		}
		res, err := c.do(ctx, old.action, args, timeout)
		if err != nil && old.action == "shell" {
			return c.failed(ctx, err, old.shows), nil
		}
		if err != nil {
			return tools.Error(c.hide.String(err.Error())), nil
		}
		m, picture := computerResult(old.action, res, c.hide)
		if old.shows == "" {
			return tools.Text(joined(m.own, m.theirs)), nil
		}
		return c.answer(ctx, m, old.shows, picture...), nil
	}
}

func shellTimeout(args map[string]any) time.Duration {
	s, _ := args["timeoutSeconds"].(float64)
	if s <= 0 {
		s = 60
	}
	return time.Duration(min(s, 600))*time.Second + 15*time.Second
}

const shownOfLongValue = 79

func scrubberFor(known, justTyped map[string]string) *vault.Scrubber {
	hide := maps.Clone(known)
	maps.Copy(hide, justTyped)
	for name, v := range maps.Clone(hide) {
		line := strings.ReplaceAll(v, "\n", " ")
		if line != v {
			hide[name+" in one line"] = line
		}
		if r := []rune(line); len(r) > shownOfLongValue {
			hide[name+"…"] = string(r[:shownOfLongValue])
		}
	}
	return vault.NewScrubber(hide)
}

func computerResult(action string, raw json.RawMessage, sc *vault.Scrubber) (mixed, []tools.Content) {
	switch action {
	case "ui_tree":
		if t, ok := readTree(raw); ok {
			return mixed{"The ids work until the window changes.", sc.String(fmt.Sprintf("%s, %d window(s).\n%s", t.App, t.Windows, t.Text))}, nil
		}
	case "window_screenshot", "screenshot":
		if m, picture, ok := pictureOf(raw, sc); ok {
			return m, picture
		}
	case "shell":
		var r struct {
			ExitCode *int   `json:"exitCode"`
			Stdout   string `json:"stdout"`
			Stderr   string `json:"stderr"`
			TimedOut bool   `json:"timedOut"`
		}
		if json.Unmarshal(raw, &r) == nil && r.ExitCode != nil {
			m := shellText(*r.ExitCode, sc.String(r.Stdout), sc.String(r.Stderr))
			if r.TimedOut {
				m.own += " The command took too long and was stopped. timeoutSeconds gives it more time, at most 600."
			}
			return m, nil
		}
	case "read_file":
		var f struct {
			ContentBase64 string `json:"contentBase64"`
		}
		if json.Unmarshal(raw, &f) == nil {
			if b, err := base64.StdEncoding.DecodeString(f.ContentBase64); err == nil {
				return mixed{theirs: sc.String(string(b))}, nil
			}
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		return mixed{own: "Done."}, nil
	}
	return mixed{theirs: sc.String(string(raw))}, nil
}

const shellLimit = 40000

func shellText(code int, stdout, stderr string) mixed {
	out, left := middleOut(stdout, shellLimit)
	if stderr != "" {
		text, more := middleOut(stderr, shellLimit/4)
		out, left = out+"\n[stderr]\n"+text, left+more
	}
	m := mixed{fmt.Sprintf("Exit code %d.", code), strings.Trim(out, "\n")}
	if left > 0 {
		m.own += fmt.Sprintf(" %d characters of the output are left out below. Read parts with head, tail or sed -n '100,200p'.", left)
	}
	return m
}

func middleOut(s string, limit int) (text string, left int) {
	r := []rune(s)
	if left = len(r) - limit; left <= 0 {
		return s, 0
	}
	return fmt.Sprintf("%s\n[… %d characters left out here …]\n%s", string(r[:limit*3/4]), left, string(r[len(r)-limit/4:])), left
}

func pictureOf(raw json.RawMessage, sc *vault.Scrubber) (mixed, []tools.Content, bool) {
	var s struct {
		ImageBase64 string `json:"imageBase64"`
		Width       int    `json:"width"`
		Height      int    `json:"height"`
		App         string `json:"app"`
		WindowTitle string `json:"windowTitle"`
		OnScreen    bool   `json:"onScreen"`
	}
	if json.Unmarshal(raw, &s) != nil || s.ImageBase64 == "" {
		return mixed{}, nil, false
	}
	picture := []tools.Content{{Type: "image", MimeType: "image/png", Data: s.ImageBase64}}
	if s.App == "" {
		return mixed{own: fmt.Sprintf("The whole screen, %dx%d pixels. Clicks count in the pixels of this picture. While the user works, prefer the outline of an app, which does not move their pointer.", s.Width, s.Height)}, picture, true
	}
	m := mixed{fmt.Sprintf("The picture of the window has %dx%d pixels. They are no coordinates for clicks.", s.Width, s.Height), sc.String(fmt.Sprintf("The picture shows window %q of %s.", s.WindowTitle, s.App))}
	if !s.OnScreen {
		m.own += " The window is hidden or minimized."
	}
	return m, picture, true
}

func upperFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func (p *Provider) computerApps(ctx context.Context, call tools.Call) (tools.Result, error) {
	raw, reason := takeReason(call.Args)
	var in struct {
		Device string `json:"device"`
	}
	_ = json.Unmarshal(raw, &in)
	ds, err := p.Computer.Devices(ctx)
	if err != nil || len(ds) == 0 {
		return tools.Text(noComputer), nil
	}
	if in.Device != "" {
		c, err := p.computerOf(ctx, call, in.Device)
		if err != nil {
			return tools.Error(err.Error()), nil
		}
		ds = []domain.Device{c.dev}
	}
	call.Args = raw
	req := approvals.RequestFor(call, p.Engine.TurnOf(ctx, call))
	req.Reason = reason
	if d := p.Approvals.Check(ctx, req); !d.Allowed {
		return tools.Text(devicesText(ds, nil).own + "\n" + d.Refused("the open apps are not listed")), nil
	}
	open := map[string]mixed{}
	for _, dev := range ds {
		c, err := p.computerOf(ctx, call, dev.ID)
		if err != nil {
			open[dev.ID] = mixed{own: err.Error()}
			continue
		}
		res, err := c.do(ctx, "list_apps", map[string]any{}, 0)
		if err != nil {
			open[dev.ID] = c.reason(err)
			continue
		}
		open[dev.ID] = appsText(res, c.hide)
	}
	return devicesText(ds, open).result("The open apps"), nil
}

func appsText(raw json.RawMessage, sc *vault.Scrubber) mixed {
	var r struct {
		Apps []struct {
			Name   string `json:"name"`
			Active bool   `json:"active"`
			Hidden bool   `json:"hidden"`
		} `json:"apps"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return mixed{own: "the open apps cannot be read"}
	}
	var names []string
	for _, a := range r.Apps {
		name := a.Name
		if a.Active {
			name += " (in front)"
		} else if a.Hidden {
			name += " (hidden)"
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return mixed{own: "open apps: none"}
	}
	return mixed{theirs: sc.String("open apps: " + strings.Join(names, ", "))}
}

func devicesText(ds []domain.Device, open map[string]mixed) (m mixed) {
	if len(ds) == 0 {
		return mixed{own: noComputer}
	}
	for _, d := range ds {
		line := d.Name
		if c := d.Computer; c != nil {
			var off []string
			for _, x := range []struct {
				name string
				on   bool
			}{{"pictures of the screen", c.Screen}, {"control of apps", c.Accessibility}, {"commands", c.Shell}} {
				if !x.on {
					off = append(off, x.name)
				}
			}
			if len(off) > 0 {
				line += " (not allowed there: " + strings.Join(off, ", ") + ")"
			}
		}
		said := open[d.ID]
		if said.own != "" {
			line += "; " + said.own
		}
		if said.theirs != "" {
			said.theirs = d.Name + ": " + said.theirs
		}
		m = m.and(mixed{line, said.theirs})
	}
	return m
}
