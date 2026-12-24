package acorntools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/tools"
	"acorn/internal/vault"
)

func approvalsQuestion(botID, turnID, question string, opts []domain.ApprovalOption) approvals.Request {
	return approvals.Request{BotID: botID, TurnID: turnID, Kind: approvals.KindQuestion, Server: "acorn", Tool: "ask_user",
		Title: question, Options: opts}
}

// computerAction describes one computer_* tool.
type computerAction struct {
	tool, action, title, desc string
	props                     map[string]any
	required                  []string
	readOnly, destructive     bool
	secrets                   bool // resolve {{secret:NAME}} in "text"
	timeout                   func(args map[string]any) time.Duration
}

func (p *Provider) computerTools() []tools.Tool {
	device := str("Device name or id (default: the first available computer).")
	appRef := str("A running app: name (\"Mail\"), bundle id or pid.")
	with := func(m map[string]any) map[string]any {
		m["device"] = device
		return m
	}
	actions := []computerAction{
		{tool: "computer_screenshot", action: "screenshot", title: "Take a screenshot", readOnly: true,
			desc: "Take a screenshot of the user's computer.", props: with(map[string]any{})},
		{tool: "computer_click", action: "click", title: "Click",
			desc:  "Click at screen coordinates (in screenshot points).",
			props: with(map[string]any{"x": num("X"), "y": num("Y"), "button": enum("left or right", "left", "right"), "count": num("1 = click, 2 = double click")}), required: []string{"x", "y"}},
		{tool: "computer_type", action: "type", title: "Type text", secrets: true,
			desc:  "Type text at the cursor. With app, the text goes to that app's focused field in the background (no focus change). {{secret:NAME}} placeholders are replaced with secret values that you never see.",
			props: with(map[string]any{"text": str("Text to type."), "app": appRef}), required: []string{"text"}},
		{tool: "computer_key", action: "key", title: "Press keys",
			desc:  "Press a key combination, e.g. \"cmd+shift+t\", \"return\", \"escape\". With app, the keys go to that app only, in the background.",
			props: with(map[string]any{"keys": str("Key combination."), "app": appRef}), required: []string{"keys"}},
		{tool: "computer_scroll", action: "scroll", title: "Scroll",
			desc:  "Scroll at a position by dx/dy.",
			props: with(map[string]any{"x": num("X"), "y": num("Y"), "dx": num("Horizontal amount"), "dy": num("Vertical amount")}), required: []string{"dy"}},
		{tool: "computer_open", action: "open", title: "Open",
			desc:  "Open an app by name, a URL, or a file path. background: true keeps the user's front app in front.",
			props: with(map[string]any{"target": str("App name, URL or path."), "background": boolean("Open without bringing it to the front (recommended while the user works).")}), required: []string{"target"}},
		{tool: "computer_ui_tree", action: "ui_tree", title: "Read an app's window", readOnly: true,
			desc: "Background mode: list the buttons, fields, text and menus of a running app's windows as an outline with element ids (w0.3.1). " +
				"It never moves the user's pointer or changes focus. Use it with computer_ui_press and computer_ui_set_value instead of screenshots and clicks.",
			props: with(map[string]any{"app": appRef, "window": num("Only this window (0 = front)."), "maxDepth": num("Default 25."), "maxNodes": num("Default 400, max 3000.")}), required: []string{"app"}},
		{tool: "computer_ui_press", action: "ui_press", title: "Press a control",
			desc: "Background mode: press a button, menu item, checkbox, tab or link in an app without the pointer. " +
				"Give element (an id from computer_ui_tree) or query (its visible text, e.g. \"Send\"), optionally with role (button, menuitem, checkbox...).",
			props: with(map[string]any{"app": appRef, "element": str("Element id from computer_ui_tree."), "query": str("Text on the element."), "role": str("Role filter for query."), "window": num("Only this window."), "action": str("press (default), confirm, pick, open, showmenu, increment, decrement.")}), required: []string{"app"}},
		{tool: "computer_ui_set_value", action: "ui_set_value", title: "Fill in a field", secrets: true,
			desc: "Background mode: put text into a text field (or set a checkbox to on/off, a slider to a number) without keystrokes or focus change. " +
				"{{secret:NAME}} placeholders are replaced with secret values that you never see.",
			props: with(map[string]any{"app": appRef, "element": str("Element id from computer_ui_tree."), "query": str("Label, placeholder or current text of the field."), "role": str("Role filter for query, e.g. textfield."), "window": num("Only this window."), "text": str("The new value.")}), required: []string{"app", "text"}},
		{tool: "computer_window_screenshot", action: "window_screenshot", title: "Screenshot one window", readOnly: true,
			desc:  "Background mode: screenshot one app's window, even when other windows cover it. Use it to see what an app shows without disturbing the user.",
			props: with(map[string]any{"app": appRef, "title": str("Part of the window title."), "window": num("Window index.")}), required: []string{"app"}},
		{tool: "computer_shell", action: "shell", title: "Run a command", destructive: true,
			desc:  "Run a shell command on the user's computer. Returns exit code, stdout and stderr.",
			props: with(map[string]any{"command": str("Command line."), "timeoutSeconds": num("Default 60, max 600.")}), required: []string{"command"},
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
		{tool: "computer_applescript", action: "applescript", title: "Run AppleScript", destructive: true,
			desc:  "Run an AppleScript on the user's Mac and return its output.",
			props: with(map[string]any{"script": str("AppleScript source.")}), required: []string{"script"}},
		{tool: "computer_read_file", action: "read_file", title: "Read a file", readOnly: true,
			desc:  "Read a file from the user's computer (returned as text when possible).",
			props: with(map[string]any{"path": str("Absolute path or ~/path.")}), required: []string{"path"}},
		{tool: "computer_write_file", action: "write_file", title: "Write a file",
			desc:  "Write a text file on the user's computer.",
			props: with(map[string]any{"path": str("Absolute path or ~/path."), "content": str("Text content.")}), required: []string{"path", "content"}},
	}
	out := []tools.Tool{{
		Name: "computer_devices", Kind: "acorn", Annotations: readOnly(),
		Description: "List the user's computers that bots may use right now.",
		InputSchema: obj(map[string]any{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			ds, err := p.Computer.Devices(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			if len(ds) == 0 {
				return tools.Text("No computer is available. Ask the user to open the Acorn app on their Mac and turn on \"Let bots use this Mac\"."), nil
			}
			var vs []map[string]any
			for _, d := range ds {
				vs = append(vs, map[string]any{"id": d.ID, "name": d.Name, "platform": d.Platform, "capabilities": d.Computer})
			}
			return jsonResult(vs), nil
		}),
	}}
	for _, ca := range actions {
		ann := writes()
		if ca.readOnly {
			ann = readOnly()
		}
		if ca.destructive {
			ann = destructive()
		}
		ann.Title = ca.title
		t := tools.Tool{Name: ca.tool, Kind: "computer", Description: ca.desc, Annotations: ann,
			InputSchema: obj(ca.props, ca.required...), Handler: p.computerHandler(ca)}
		out = append(out, p.gated(t, computerPreview))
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
		bot, err := p.Store.Bot(ctx, call.BotID)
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
		var used []string
		if ca.secrets {
			if text, ok := args["text"].(string); ok {
				resolved, vals, err := ResolvePlaceholders(ctx, p.Store, bot, text)
				if err != nil {
					return tools.Error(err.Error()), nil
				}
				args["text"], used = resolved, vals
			}
		}
		if ca.action == "write_file" {
			if c, ok := args["content"].(string); ok {
				args["contentBase64"] = encodeB64(c)
				delete(args, "content")
			}
		}
		timeout := time.Duration(0)
		if ca.timeout != nil {
			timeout = ca.timeout(args)
		}
		res, err := p.Computer.Do(ctx, dev.ID, bot.ID, bot.Name, ca.action, args, timeout)
		// Results can show secrets typed earlier (a field's value in ui_tree,
		// a file, command output): clean them of every secret the bot may use.
		sc := BotScrubber(ctx, p.Store, bot, used)
		if err != nil {
			return tools.Error(sc.String(err.Error())), nil
		}
		out := computerResult(ca.action, res, sc)
		if label := computerReads[ca.action]; label != "" && !out.IsError {
			begin, end := outside.Fence(ctx, outside.Source{Kind: "computer", Label: label + " on " + dev.Name, BotID: call.BotID, TurnID: p.turnOf(call)})
			out.Content = append(append([]tools.Content{{Type: "text", Text: begin}}, out.Content...), tools.Content{Type: "text", Text: end})
		}
		return out, nil
	}
}

// computerReads are the actions that show the bot what others can have
// written: a page or a mail in a window, a downloaded file.
var computerReads = map[string]string{"screenshot": "The screen", "window_screenshot": "A window", "ui_tree": "A window",
	"read_file": "A file", "shell": "A command", "applescript": "A script"}

func computerResult(action string, raw json.RawMessage, sc *vault.Scrubber) tools.Result {
	switch action {
	case "ui_tree":
		var t struct {
			App       string `json:"app"`
			Windows   int    `json:"windows"`
			Truncated bool   `json:"truncated"`
			Text      string `json:"text"`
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
			ImageBase64 string  `json:"imageBase64"`
			Width       int     `json:"width"`
			Height      int     `json:"height"`
			Scale       float64 `json:"scale"`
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
			if b, err := decodeB64(f.ContentBase64); err == nil {
				return tools.Text(sc.String(string(b)))
			}
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		return tools.Text("Done.")
	}
	return tools.Text(sc.String(string(raw)))
}

func encodeB64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func decodeB64(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }
