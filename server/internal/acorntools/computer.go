package acorntools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
	"acorn/internal/vault"
)

// computerAction describes one computer_* tool.
type computerAction struct {
	tool, action, title, desc string
	props                     map[string]any
	required                  []string
	class                     domain.ToolClass
	shows                     string // what the answer shows, when others can have written it: a page or a mail in a window, a downloaded file
	secrets                   bool   // resolve {{secret:NAME}} in "text"
	timeout                   func(args map[string]any) time.Duration
}

type deviceView struct {
	ID           string                       `json:"id"`
	Name         string                       `json:"name"`
	Platform     string                       `json:"platform"`
	Capabilities *domain.ComputerCapabilities `json:"capabilities"`
}

func (p *Provider) computerTools() []tools.Tool {
	device := tools.Str("Device name or id (default: the first available computer).")
	appRef := tools.Str("A running app: name (\"Mail\"), bundle id or pid.")
	with := func(m map[string]any) map[string]any {
		m["device"] = device
		return m
	}
	actions := []computerAction{
		{tool: "computer_screenshot", action: "screenshot", title: "Take a screenshot", class: waits, shows: "The screen",
			desc: "Take a screenshot of the user's computer.", props: with(map[string]any{})},
		{tool: "computer_click", action: "click", title: "Click", class: controls,
			desc:  "Click at screen coordinates (in screenshot points).",
			props: with(map[string]any{"x": tools.Num("X"), "y": tools.Num("Y"), "button": tools.Enum("left or right", "left", "right"), "count": tools.Num("1 = click, 2 = double click")}), required: []string{"x", "y"}},
		{tool: "computer_type", action: "type", title: "Type text", class: controls, secrets: true,
			desc:  "Type text at the cursor. With app, the text goes to that app's focused field in the background (no focus change). {{secret:NAME}} placeholders are replaced with secret values that you never see.",
			props: with(map[string]any{"text": tools.Str("Text to type."), "app": appRef}), required: []string{"text"}},
		{tool: "computer_key", action: "key", title: "Press keys", class: controls,
			desc:  "Press a key combination, e.g. \"cmd+shift+t\", \"return\", \"escape\". With app, the keys go to that app only, in the background.",
			props: with(map[string]any{"keys": tools.Str("Key combination."), "app": appRef}), required: []string{"keys"}},
		{tool: "computer_scroll", action: "scroll", title: "Scroll", class: works,
			desc:  "Scroll at a position by dx/dy.",
			props: with(map[string]any{"x": tools.Num("X"), "y": tools.Num("Y"), "dx": tools.Num("Horizontal amount"), "dy": tools.Num("Vertical amount")}), required: []string{"dy"}},
		{tool: "computer_open", action: "open", title: "Open", class: domain.ToolClass{Effect: domain.Controls, Told: true},
			desc:  "Open an app by name, a URL, or a file path. background: true keeps the user's front app in front.",
			props: with(map[string]any{"target": tools.Str("App name, URL or path."), "background": tools.Flag("Open without bringing it to the front (recommended while the user works).")}), required: []string{"target"}},
		{tool: "computer_ui_tree", action: "ui_tree", title: "Read an app's window", class: waits, shows: "A window",
			desc: "Background mode: list the buttons, fields, text and menus of a running app's windows as an outline with element ids (w0.3.1). " +
				"It never moves the user's pointer or changes focus. Use it with computer_ui_press and computer_ui_set_value instead of screenshots and clicks.",
			props: with(map[string]any{"app": appRef, "window": tools.Num("Only this window (0 = front)."), "maxDepth": tools.Num("Default 25."), "maxNodes": tools.Num("Default 400, max 3000.")}), required: []string{"app"}},
		{tool: "computer_ui_press", action: "ui_press", title: "Press a control", class: controls,
			desc: "Background mode: press a button, menu item, checkbox, tab or link in an app without the pointer. " +
				"Give element (an id from computer_ui_tree) or query (its visible text, e.g. \"Send\"), optionally with role (button, menuitem, checkbox...).",
			props: with(map[string]any{"app": appRef, "element": tools.Str("Element id from computer_ui_tree."), "query": tools.Str("Text on the element."), "role": tools.Str("Role filter for query."), "window": tools.Num("Only this window."), "action": tools.Str("press (default), confirm, pick, open, showmenu, increment, decrement.")}), required: []string{"app"}},
		{tool: "computer_ui_set_value", action: "ui_set_value", title: "Fill in a field", class: controls, secrets: true,
			desc: "Background mode: put text into a text field (or set a checkbox to on/off, a slider to a number) without keystrokes or focus change. " +
				"{{secret:NAME}} placeholders are replaced with secret values that you never see.",
			props: with(map[string]any{"app": appRef, "element": tools.Str("Element id from computer_ui_tree."), "query": tools.Str("Label, placeholder or current text of the field."), "role": tools.Str("Role filter for query, e.g. textfield."), "window": tools.Num("Only this window."), "text": tools.Str("The new value.")}), required: []string{"app", "text"}},
		{tool: "computer_window_screenshot", action: "window_screenshot", title: "Screenshot one window", class: waits, shows: "A window",
			desc:  "Background mode: screenshot one app's window, even when other windows cover it. Use it to see what an app shows without disturbing the user.",
			props: with(map[string]any{"app": appRef, "title": tools.Str("Part of the window title."), "window": tools.Num("Window index.")}), required: []string{"app"}},
		{tool: "computer_shell", action: "shell", title: "Run a command", class: domain.ToolClass{Effect: domain.RunsShell}, shows: "A command",
			desc:  "Run a shell command on the user's computer. Returns exit code, stdout and stderr.",
			props: with(map[string]any{"command": tools.Str("Command line."), "timeoutSeconds": tools.Num("Default 60, max 600.")}), required: []string{"command"},
			timeout: func(a map[string]any) time.Duration {
				s, _ := a["timeoutSeconds"].(float64)
				if s <= 0 {
					s = 60
				}
				if s > 600 {
					s = 600
				}
				return time.Duration(s)*time.Second + 15*time.Second
			}},
		{tool: "computer_applescript", action: "applescript", title: "Run AppleScript", class: domain.ToolClass{Effect: domain.RunsCode}, shows: "A script",
			desc:  "Run an AppleScript on the user's Mac and return its output.",
			props: with(map[string]any{"script": tools.Str("AppleScript source.")}), required: []string{"script"}},
		{tool: "computer_read_file", action: "read_file", title: "Read a file", class: waits, shows: "A file",
			desc:  "Read a file from the user's computer (returned as text when possible).",
			props: with(map[string]any{"path": tools.Str("Absolute path or ~/path.")}), required: []string{"path"}},
		{tool: "computer_write_file", action: "write_file", title: "Write a file", class: controls,
			desc:  "Write a text file on the user's computer.",
			props: with(map[string]any{"path": tools.Str("Absolute path or ~/path."), "content": tools.Str("Text content.")}), required: []string{"path", "content"}},
	}
	out := []tools.Tool{{
		Name: "computer_devices", Class: waits, Answer: tools.Clean,
		Description: "List the user's computers that bots may use right now.",
		InputSchema: tools.Schema(tools.Props{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			ds, err := p.Computer.Devices(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			if len(ds) == 0 {
				return tools.Text("No computer is available. Ask the user to open the Acorn app on their Mac and turn on \"Let bots use this Mac\"."), nil
			}
			var vs []deviceView
			for _, d := range ds {
				vs = append(vs, deviceView{ID: d.ID, Name: d.Name, Platform: d.Platform, Capabilities: d.Computer})
			}
			return jsonResult(vs), nil
		}),
	}}
	for _, ca := range actions {
		t := tools.Tool{Name: ca.tool, Kind: approvals.KindComputer, Description: ca.desc, Title: ca.title, Class: ca.class, Answer: tools.Clean,
			InputSchema: tools.Schema(ca.props, ca.required...), Handler: p.computerHandler(ca)}
		if ca.shows != "" {
			t.Answer = tools.OthersNow
		}
		out = append(out, p.gated(t, computerPreview, nil))
	}
	return out
}

func computerPreview(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "script", "target", "path", "keys", "query", "element", "app", "text"} {
		if v, ok := m[k].(string); ok {
			return v
		}
	}
	return ""
}

func (p *Provider) computerHandler(ca computerAction) func(context.Context, tools.Call) (tools.Result, error) {
	return func(ctx context.Context, call tools.Call) (tools.Result, error) {
		args := map[string]any{}
		if len(call.Args) > 0 {
			if err := json.Unmarshal(call.Args, &args); err != nil {
				return tools.Error("the arguments are not valid: " + err.Error()), nil
			}
		}
		bot, at, err := p.callBot(ctx, call)
		if err != nil {
			return tools.Error(friendly(err)), nil
		}
		// Models often call the new value "value" (the tool is named set_value).
		if _, ok := args["text"]; !ok && ca.action == "ui_set_value" {
			if v, ok := args["value"].(string); ok {
				args["text"] = v
				delete(args, "value")
			}
		}
		ref, _ := args["device"].(string)
		delete(args, "device")
		dev, err := p.Computer.Pick(ctx, ref)
		if err != nil {
			return tools.Error(err.Error()), nil
		}
		// A result can show secrets that were typed earlier (the value of a
		// field, a file, the output of a command). They are read before the
		// Mac does anything: a result that cannot be cleaned must not be there.
		hide, err := p.Store.SecretsOfBot(ctx, bot)
		if err != nil {
			return tools.Error("Nothing was done: the vault cannot be read, so secrets could show up in the result. Try again."), nil
		}
		used := map[string]string{}
		if text, ok := args["text"].(string); ok && ca.secrets {
			args["text"], err = vault.Expand(ctx, text, func(ctx context.Context, name string) (string, error) {
				return p.Store.SecretForBot(ctx, bot, name)
			}, used)
			if err != nil {
				return tools.Error(errors.Unwrap(err).Error()), nil
			}
		}
		maps.Copy(hide, used) // the user can have changed a value in between
		sc := vault.NewScrubber(hide)
		if ca.action == "write_file" {
			if c, ok := args["content"].(string); ok {
				args["contentBase64"] = base64.StdEncoding.EncodeToString([]byte(c))
				delete(args, "content")
			}
		}
		timeout := time.Duration(0)
		if ca.timeout != nil {
			timeout = ca.timeout(args)
		}
		res, err := p.Computer.DoIn(ctx, bot.ThreadID, dev.ID, bot.ID, bot.Name, ca.action, args, timeout)
		if err != nil {
			return tools.Error(sc.String(err.Error())), nil
		}
		out := computerResult(ca.action, res, sc)
		if ca.shows != "" && !out.IsError {
			src := outside.Source{Kind: "computer", Label: ca.shows + " on " + dev.Name, BotID: call.BotID, TurnID: at.Turn}
			p.Approvals.MarkOutside(ctx, src)
			out = fenced(out, src.Label)
		}
		return out, nil
	}
}

func computerResult(action string, raw json.RawMessage, sc *vault.Scrubber) tools.Result {
	switch action {
	case "ui_tree":
		var t struct {
			App     string `json:"app"`
			Windows int    `json:"windows"`
			Text    string `json:"text"`
		}
		if json.Unmarshal(raw, &t) == nil && t.Text != "" {
			head := fmt.Sprintf("%s, %d window(s). Ids work with computer_ui_press / computer_ui_set_value until the window changes.\n", t.App, t.Windows)
			return tools.Text(sc.String(head + t.Text))
		}
	case "window_screenshot":
		var s struct {
			ImageBase64 string `json:"imageBase64"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
			App         string `json:"app"`
			WindowTitle string `json:"windowTitle"`
			OnScreen    bool   `json:"onScreen"`
		}
		if json.Unmarshal(raw, &s) == nil && s.ImageBase64 != "" {
			note := fmt.Sprintf("Window %q of %s, %dx%d. Act on it with computer_ui_tree / computer_ui_press (not coordinates).", s.WindowTitle, s.App, s.Width, s.Height)
			if !s.OnScreen {
				note += " The window is hidden or minimized."
			}
			return tools.Result{Content: []tools.Content{{Type: "image", MimeType: "image/png", Data: s.ImageBase64}, {Type: "text", Text: note}}}
		}
	case "screenshot":
		var s struct {
			ImageBase64 string `json:"imageBase64"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
		}
		if json.Unmarshal(raw, &s) == nil && s.ImageBase64 != "" {
			return tools.Result{Content: []tools.Content{
				{Type: "image", MimeType: "image/png", Data: s.ImageBase64},
				{Type: "text", Text: fmt.Sprintf("Screenshot %dx%d pixels. Give clicks in this image's pixel coordinates. While the user works, prefer the background tools (computer_ui_tree, computer_ui_press, computer_ui_set_value), which don't move their pointer.", s.Width, s.Height)},
			}}
		}
	case "read_file":
		var f struct {
			ContentBase64 string `json:"contentBase64"`
		}
		if json.Unmarshal(raw, &f) == nil {
			if b, err := base64.StdEncoding.DecodeString(f.ContentBase64); err == nil {
				return tools.Text(sc.String(string(b)))
			}
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		return tools.Text("Done.")
	}
	return tools.Text(sc.String(string(raw)))
}
