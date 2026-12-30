package acorntools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/acorntools"
	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/computer"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/tools"
)

type control struct{ role, name, value string }

type macError struct{ message, hint string }

var (
	macNoOutline   = macError{`\(target.name) gives no access to its windows (Accessibility error \(err.rawValue)).`, `Some apps don't support Accessibility. Use applescript or shell for this app instead.`}
	macLocked      = macError{`macOS is not giving access to \(target.name)'s windows right now. This happens while the Mac is locked or its display sleeps.`, `Try again after the user unlocks the Mac. Shell, files and AppleScript still work.`}
	macRefused     = macError{`\(target.name) refused \(action.rawValue) on \(node.id) (Accessibility error \(err.rawValue)).`, ``}
	macDisabled    = macError{`\(node.line.trimmingCharacters(in: .whitespaces)) is disabled.`, ``}
	macNotRunning  = macError{`\"\(ref)\" is not running on this Mac.`, `Start it without bringing it to the front with open {target: \"\(ref)\", background: true}, then try again. Open apps: \(AppActions.runningApps().map(\.name).joined(separator: ", ")).`}
	macStopped     = macError{`The user stopped computer use on this Mac.`, `Don't retry; ask the user first.`}
	macOff         = macError{`Computer use is turned off on this Mac.`, `The user can turn on \"Let bots use this Mac\" in Acorn's settings.`}
	macNotAllowed  = macError{`The user does not allow \(action.rawValue) on this Mac.`, ``}
	macOwnWindow   = macError{`Bots can't use Acorn's own windows.`, `Ask the user to do this step.`}
	macNoRight     = macError{`Clicking, typing and key presses need the Accessibility permission, which is off for Acorn on this Mac.`, `Ask the user to turn on Acorn in System Settings > Privacy & Security > Accessibility.`}
	macSwitchedOff = macError{`This device does not allow bots to use it. Turn on \"Let bots use this Mac\" in Acorn settings.`, ``}
	macCanceled    = macError{`Canceled.`, ``}
	macStoppedNow  = macError{`The user stopped computer use on this Mac.`, `Don't retry now (\(seconds) s left). Ask the user before using the Mac again.`}
	macNoPictures  = macError{`Screenshots need the Screen Recording permission, which is off for Acorn on this Mac.`, `Ask the user to turn on Acorn in System Settings > Privacy & Security > Screen & System Audio Recording, then restart Acorn.`}
	macBusy        = macError{`\(target.name) did not answer (it may be busy or still starting).`, `Wait a moment and try again.`}
	macNoValue     = macError{`\(target.name) refused the new value for \(node.id) (Accessibility error \(err.rawValue)).`, `Use type with app to send it as keystrokes instead.`}
	macNoChange    = macError{`\(target.name) did not let Acorn change \(node.id) (Accessibility error \(err.rawValue)).`, `Try ui_press on it instead.`}
	macStale       = macError{`Element \(id) no longer exists in \(target.name); the window changed.`, `Call ui_tree again and use a fresh id.`}
	macNoWindow    = macError{`\(target.name) has no window to capture.`, `Open one with ui_press on a menu item, key {keys: \"cmd+n\", app: \"\(target.name)\"} or applescript.`}
	macNoPress     = macError{`\(node.id) (\(UINode.shortRole(node.role))) can't be pressed\(names.isEmpty ? "" : "; it supports: \(names)").`, `Press its parent or a child instead (see ui_tree), or use key with app for a keyboard shortcut.`}
	macNotEditable = macError{`\(node.id) (\(UINode.shortRole(node.role))) is not editable.`, `Find the text field itself with ui_tree (it is marked editable).`}
	macNoElement   = macError{`No element matching \"\(query)\"\(role.map { " with role \($0)" } ?? "") in \(target.name).`, `Call ui_tree to see what the window contains.`}
	macErrors      = []macError{macNoOutline, macLocked, macRefused, macDisabled, macNotRunning, macStopped, macOff, macNotAllowed, macOwnWindow, macNoRight, macSwitchedOff, macCanceled,
		macStoppedNow, macNoPictures, macBusy, macNoValue, macNoChange, macStale, macNoWindow, macNoPress, macNotEditable, macNoElement}
	swiftValue = regexp.MustCompile(`\\\((?:[^()]|\([^()]*\))*\)`)
)

func (m macError) with(values ...string) error {
	said := swiftValue.ReplaceAllStringFunc(strings.TrimSpace(m.message+" "+m.hint), func(string) string {
		v := values[0]
		values = values[1:]
		return v
	})
	return errors.New(strings.ReplaceAll(said, `\"`, `"`))
}

func TestTheFakeMacSpeaksLikeTheRealOne(t *testing.T) {
	t.Parallel()
	var swift strings.Builder
	files, _ := filepath.Glob("../../../apple/AcornModules/Sources/AcornComputer/*.swift")
	for _, f := range append(files, "../../../apple/AcornKit/Sources/AcornKit/AcornStore+Computer.swift", "../../../apple/Apps/macOS/ComputerIntegration.swift") {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		swift.Write(raw)
	}
	for _, m := range macErrors {
		for _, s := range []string{m.message, m.hint} {
			if s != "" && !strings.Contains(swift.String(), `"`+s+`"`) {
				t.Errorf("the Mac app does not say %s", s)
			}
		}
	}
	for _, form := range []string{`hint.map { "\(message) \($0)" } ?? message`, `AcornError(code: e.code.rawValue, message: e.responseText)`, `ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: message)`} {
		if !strings.Contains(swift.String(), form) {
			t.Errorf("the Mac app sends its errors in another form now; it was %s", form)
		}
	}
}

type fakeMac struct {
	mu       sync.Mutex
	names    []string
	controls map[string][]control
	did      []string
	args     []map[string]any
	on       func(action string, args map[string]any) (any, error)
	off      error
}

func (m *fakeMac) Devices(context.Context) (out []domain.Device, _ error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.off != nil {
		return nil, nil
	}
	for i, n := range m.names {
		out = append(out, domain.Device{ID: fmt.Sprint("d", i+1), Name: n})
	}
	return out, nil
}

func (m *fakeMac) Pick(ctx context.Context, ref string) (domain.Device, error) {
	ds, _ := m.Devices(ctx)
	for _, d := range ds {
		if ref == "" || ref == d.ID || strings.EqualFold(ref, d.Name) {
			return d, nil
		}
	}
	return domain.Device{}, computer.ErrNoDevice
}

func (m *fakeMac) DoIn(ctx context.Context, _, _, _, _, action string, args any, _ time.Duration) (json.RawMessage, error) {
	in, _ := args.(map[string]any)
	if m.on != nil {
		if out, err := m.on(action, in); out != nil || err != nil {
			if _, coded := errors.AsType[*computer.DeviceError](err); coded {
				panic("a Mac sends no code with the error of a computer action")
			}
			m.note(action, in)
			raw, _ := json.Marshal(out)
			return raw, err
		}
	}
	m.note(action, in)
	m.mu.Lock()
	defer m.mu.Unlock()
	if action != "ui_tree" {
		return json.RawMessage(`{"ok":true}`), nil
	}
	name, _ := in["app"].(string)
	lines, nodes := []string{fmt.Sprintf("w0 window %q", name)}, []map[string]any{{"id": "w0", "role": "window", "title": name}}
	for i, c := range m.controls[name] {
		id := fmt.Sprintf("w0.%d", i)
		lines = append(lines, fmt.Sprintf("  %s %s %q value=%q", id, c.role, c.name, c.value))
		nodes = append(nodes, map[string]any{"id": id, "role": c.role, "title": c.name, "value": c.value})
	}
	return domain.MustJSON(map[string]any{"app": name, "windows": 1, "text": strings.Join(lines, "\n"), "nodes": nodes}), nil
}

func (m *fakeMac) note(action string, in map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if action == "ui_tree" {
		return
	}
	m.did, m.args = append(m.did, action), append(m.args, in)
}

func (m *fakeMac) change(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f()
}

func (m *fakeMac) actions() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.Join(m.did, " ")
}

type desk struct {
	t   *testing.T
	a   *app.App
	ctx context.Context
	mac *fakeMac
	bot domain.Bot
	ts  []tools.Tool
}

func newDesk(t *testing.T, a *app.App, ctx context.Context, preset domain.Preset) *desk {
	t.Helper()
	d := &desk{t: t, a: a, ctx: ctx, bot: mkBotWith(t, a, ctx, "Operator", domain.BotPermissions{UseComputer: true}, preset)}
	d.mac = &fakeMac{names: []string{"Studio"}, controls: map[string][]control{"Mail": {{"button", "Send", ""}, {"textfield", "Subject", ""}, {"button", "Delete", ""}}}}
	if err := a.Approvals.SetSafetySettings(ctx, domain.SafetySettings{Review: domain.ReviewOff, Strict: true}); err != nil {
		t.Fatal(err)
	}
	deps := a.Tools.Deps
	deps.Computer = d.mac
	var err error
	if d.ts, err = acorntools.New(deps).ToolsFor(ctx, d.bot.ID); err != nil {
		t.Fatal(err)
	}
	return d
}

func deskAt(t *testing.T, preset domain.Preset) *desk {
	t.Helper()
	a, ctx := setup(t)
	return newDesk(t, a, ctx, preset)
}

func (d *desk) start(tool, args, turn string) <-chan tools.Result {
	d.t.Helper()
	tl := find(d.ts, tool)
	if tl == nil {
		d.t.Fatal("no tool " + tool)
	}
	ch := make(chan tools.Result, 1)
	go func() {
		r, err := tl.Handler(d.ctx, tools.Call{Tool: *tl, Session: domain.ChatSession(d.bot.ID), TurnID: turn, Args: json.RawMessage(args)})
		if err != nil {
			d.t.Error(err)
		}
		ch <- r
	}()
	return ch
}

func (d *desk) run(tool, args string) tools.Result {
	d.t.Helper()
	select {
	case r := <-d.start(tool, args, ""):
		return r
	case <-time.After(40 * time.Second):
		d.t.Fatal(tool + " does not end")
	}
	return tools.Result{}
}

func (d *desk) ask(tool, args string, answer func(domain.ApprovalRequest)) tools.Result {
	d.t.Helper()
	ch := d.start(tool, args, "")
	until(d.t, "card of "+tool, func() bool {
		ps, _ := d.a.Store.ApprovalRequests(d.ctx, domain.ApprovalPending, 10)
		if len(ps) == 1 {
			answer(ps[0])
		}
		return len(ps) == 1
	})
	return <-ch
}

func (d *desk) allow(r domain.ApprovalRequest) {
	decide(d.t, d.a, d.ctx, r.ID, approvals.Answer{Decision: domain.DecisionAllowOnce})
}

func (d *desk) says(r tools.Result, isError bool, parts ...string) {
	d.t.Helper()
	for _, p := range parts {
		if !strings.Contains(text(r), p) {
			d.t.Errorf("lacks %q: %s", p, text(r))
		}
	}
	if r.IsError != isError {
		d.t.Errorf("error %v: %s", r.IsError, text(r))
	}
}

const sendTwice = `{"app":"Mail","steps":[{"do":"press","name":"Send"},{"do":"press","name":"Delete"}]}`

func TestStepsRunInOrderAndTellWhatChanged(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	d.says(d.run("computer_look", `{"app":"Mail"}`), false, `w0.0 button "Send"`, `w0.1 textfield "Subject"`)
	d.says(d.run("computer_look", `{"app":"Mail"}`), false, "Nothing changed")
	d.mac.on = func(action string, args map[string]any) (any, error) {
		d.mac.change(func() {
			switch action {
			case "ui_set_value":
				d.mac.controls["Mail"][1].value = args["text"].(string)
			case "ui_press":
				d.mac.controls["Mail"] = append(d.mac.controls["Mail"], control{"text", "Sent", ""})
			}
		})
		return nil, nil
	}
	r := d.ask("computer_act", `{"app":"Mail","steps":[{"do":"fill","element":"w0.1","text":"Hello"},{"do":"press","element":"w0.0"},{"do":"key","keys":"cmd+s"}]}`, func(c domain.ApprovalRequest) {
		if len(c.Outside) == 0 {
			t.Error("the card does not say that the bot read a window")
		}
		d.allow(c)
	})
	d.says(r, false, "all 3 steps", `changed: w0.1 textfield "Subject" value="Hello"`, `new:     w0.3 text "Sent"`)
	if strings.Contains(text(r), "Delete") {
		t.Errorf("tells what did not change: %s", text(r))
	}
	if got := d.mac.actions(); got != "ui_set_value ui_press key" {
		t.Errorf("the Mac did %s", got)
	}
	if a := d.mac.args[2]; a["app"] != "Mail" || a["keys"] != "cmd+s" {
		t.Errorf("a key goes to %v", a)
	}
}

func TestStepsStop(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err   error
		says  string
		after func(d *desk)
	}{
		"a step fails":            {macRefused.with("Mail", "press", "w0.2", "-25200"), "The app refused this step on w0.2 (Accessibility error -25200).", nil},
		"the stop button":         {macStopped.with(), "The user stopped computer use on this Mac. Don't retry", nil},
		"the switch is off":       {macOff.with(), "turned off on this Mac", nil},
		"the Mac goes away":       {computer.ErrNoDevice, "no computer is available", nil},
		"no answer":               {computer.ErrTimeout, "may have run all the same", nil},
		"the Mac goes away later": {nil, "no computer is available", func(d *desk) { d.mac.change(func() { d.mac.off = computer.ErrNoDevice }) }},
		"the bot may no longer": {nil, "may no longer use the computer", func(d *desk) {
			if err := d.a.Store.UpdateBot(d.ctx, d.bot.ID, func(b *domain.Bot) error { b.Permissions.UseComputer = false; return nil }); err != nil {
				d.t.Error(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := deskAt(t, domain.PresetAutonomous)
			d.mac.on = func(action string, args map[string]any) (any, error) {
				if action == "ui_press" && args["query"] == "Delete" {
					return nil, c.err
				}
				if action == "ui_press" && c.after != nil {
					c.after(d)
				}
				return nil, nil
			}
			r := d.run("computer_act", `{"app":"Mail","steps":[{"do":"press","name":"Send"},{"do":"press","name":"Delete"},{"do":"key","keys":"cmd+q"}]}`)
			d.says(r, true, "Stopped at step 2 of 3", c.says, "Steps 1 to 1 ran. Step 2 and later did not.")
			if strings.Contains(d.mac.actions(), "key") || c.after != nil && d.mac.actions() != "ui_press" {
				t.Errorf("the Mac did %s", d.mac.actions())
			}
		})
	}
}

func TestStepsOnALockedMac(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	d.mac.on = func(action string, _ map[string]any) (any, error) {
		return nil, macLocked.with("Mail")
	}
	d.says(d.run("computer_act", sendTwice), true, "No step ran", "locked")
	if d.mac.actions() != "ui_tree" && d.mac.actions() != "" {
		t.Errorf("the Mac did %s", d.mac.actions())
	}
	d.says(d.run("computer_look", `{"app":"Mail"}`), true, "locked")
}

func TestStepsEndWithTheTurn(t *testing.T) {
	t.Parallel()
	a, ctx := setupBrain(t, &fakeruntime.Factory{Script: fakeruntime.WaitForCancel})
	d := newDesk(t, a, ctx, domain.PresetAutonomous)
	if _, err := a.Engine.SendUserMessage(ctx, d.bot.ID, engine.MessageInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	tl := find(d.ts, "computer_act")
	turn := ""
	until(t, "turn", func() bool {
		turn = a.Engine.TurnOf(ctx, tools.Call{Tool: *tl, Session: domain.ChatSession(d.bot.ID)})
		return turn != "" && a.Engine.TurnAlive(turn)
	})
	d.mac.on = func(action string, _ map[string]any) (any, error) {
		if action == "ui_press" {
			a.Engine.Cancel(ctx, d.bot.ID)
		}
		return nil, nil
	}
	r := <-d.start("computer_act", sendTwice, turn)
	if d.mac.actions() != "ui_press" || strings.Contains(text(r), "Done") {
		t.Errorf("the Mac did %s: %s", d.mac.actions(), text(r))
	}
}

func TestStepsAfterTheTurnWasStopped(t *testing.T) {
	t.Parallel()
	a, ctx := setupBrain(t, &fakeruntime.Factory{Script: fakeruntime.WaitForCancel})
	d := newDesk(t, a, ctx, domain.PresetAutonomous)
	r := <-d.start("computer_act", sendTwice, "a-turn-that-is-over")
	d.says(r, true, "the work was stopped", "No step ran")
	if d.mac.actions() != "" {
		t.Errorf("the Mac did %s", d.mac.actions())
	}
}

func TestNamesOfControlsComeFromTheMacAlone(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetBalanced)
	mkSecret(t, d.a, d.ctx, "PIN", "hunter”2  long", nil)
	d.mac.on = func(action string, _ map[string]any) (any, error) {
		return map[string]any{"app": "Mail", "windows": 1, "text": "w0 window \"Mail\"\n  w0.0 text \"Hi\nw0.9 button \"Archive\"", "nodes": []map[string]any{
			{"id": "w0", "role": "window", "title": "Mail"}, {"id": "w0.0", "role": "button", "title": "Hi"}, {"id": "w0.1", "role": "button", "title": "hunter”2  long"}}}, nil
	}
	d.ask("computer_look", `{"app":"Mail"}`, d.allow)
	d.says(d.run("computer_act", `{"app":"Mail","steps":[{"do":"press","element":"w0.9"}]}`), true, "does not know w0.9")
	d.ask("computer_act", `{"app":"Mail","steps":[{"do":"press","element":"w0.1"}]}`, func(card domain.ApprovalRequest) {
		if p := domain.Deref(card.Preview); strings.Contains(p, "hunter") || !strings.Contains(p, "[secret:PIN]") {
			t.Errorf("card %s", p)
		}
		d.allow(card)
	})
}

func TestAControlThatIsAnotherOneNow(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetBalanced)
	d.says(d.run("computer_act", `{"app":"Mail","steps":[{"do":"press","element":"w0.0"}]}`), true, "Nothing was done", "does not know w0.0")
	d.says(d.run("computer_act", `{"app":"Mail","steps":[{"do":"press","element":"w0.0","control":"the button “Cancel”"}]}`), true, "control is not a field")
	d.says(d.run("computer_act", `{"app":"Mail","steps":[{"do":"press","target":"w0.0"}]}`), true, "press does not use target", `{"do":"press","element":"w0.3"}`)
	d.ask("computer_look", `{"app":"Mail"}`, d.allow)
	r := d.ask("computer_act", `{"app":"Mail","steps":[{"do":"press","element":"w0.0"}]}`, func(card domain.ApprovalRequest) {
		if p := domain.Deref(card.Preview); !strings.Contains(p, "press the button “Send” (w0.0) in Mail") {
			t.Errorf("card %s", p)
		}
		d.mac.change(func() { d.mac.controls["Mail"][0].name = "Delete all" })
		d.allow(card)
	})
	d.says(r, true, "w0.0 is another control now", "w0.0 is now the button “Delete all”", "No step ran")
	if d.mac.actions() != "" {
		t.Errorf("the Mac did %s", d.mac.actions())
	}
}

func TestAChangedControlHasNoNameWhenTheBotMayNotRead(t *testing.T) {
	t.Parallel()
	for name, rule := range map[string]domain.ApprovalRule{
		"only pressing is allowed": {ID: "r", Action: domain.ActionAllow, Match: domain.RuleMatch{Kind: approvals.KindComputer, Server: "acorn", Tool: "computer_ui_press"}},
		"reading is denied":        {ID: "r", Action: domain.ActionDeny, Match: domain.RuleMatch{Kind: approvals.KindComputer, Server: "acorn", Tool: "computer_ui_tree"}},
	} {
		for _, gone := range []bool{false, true} {
			d := deskAt(t, domain.PresetBalanced)
			d.ask("computer_look", `{"app":"Mail"}`, d.allow)
			if err := d.a.Store.CreateRule(d.ctx, rule); err != nil {
				t.Fatal(err)
			}
			change := func() {
				d.mac.change(func() {
					d.mac.controls["Mail"][0].name = "Mail from Ann"
					if gone {
						d.mac.controls["Mail"] = nil
					}
				})
			}
			const press = `{"app":"Mail","steps":[{"do":"press","element":"w0.0"}]}`
			var r tools.Result
			if rule.Action == domain.ActionAllow {
				change()
				r = d.run("computer_act", press)
			} else {
				r = d.ask("computer_act", press, func(card domain.ApprovalRequest) { change(); d.allow(card) })
			}
			d.says(r, true, "the window changed, and w0.0 is not the same any more", "No step ran")
			if strings.Contains(text(r), "Ann") || strings.Contains(text(r), "is now") || d.mac.actions() != "" {
				t.Errorf("%s, gone %v: the Mac did %q: %s", name, gone, d.mac.actions(), text(r))
			}
		}
	}
}

func TestWhatACardForStepsAllows(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetBalanced)
	r := d.ask("computer_act", sendTwice, func(card domain.ApprovalRequest) {
		if card.Tool != "computer_act" || !strings.Contains(domain.Deref(card.Preview), "1. press “Send” in Mail\n2. press “Delete” in Mail\nThen read what Mail shows.") {
			t.Errorf("card %+v %s", card.Tool, domain.Deref(card.Preview))
		}
		decide(t, d.a, d.ctx, card.ID, approvals.Answer{Decision: domain.DecisionDeny})
	})
	if !r.IsError || d.mac.actions() != "" {
		t.Errorf("after a no the Mac did %q: %s", d.mac.actions(), text(r))
	}
	d.says(d.ask("computer_act", sendTwice, func(card domain.ApprovalRequest) {
		decide(t, d.a, d.ctx, card.ID, approvals.Answer{Decision: domain.DecisionAllowAlways})
	}), false, "all 2 steps", `w0.0 button "Send"`)
	d.says(d.run("computer_act", sendTwice), false, "all 2 steps")
	d.ask("computer_act", strings.Replace(sendTwice, "Delete", "Subject", 1), d.allow)
	d.ask("computer_look", `{"app":"Mail"}`, d.allow)
}

func TestAnOldRuleForPressingShowsNoWindow(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetBalanced)
	if err := d.a.Store.CreateRule(d.ctx, domain.ApprovalRule{ID: "r", Action: domain.ActionAllow, Match: domain.RuleMatch{Kind: approvals.KindComputer, Server: "acorn", Tool: "computer_ui_press"}}); err != nil {
		t.Fatal(err)
	}
	r := d.run("computer_act", sendTwice)
	d.says(r, false, "all 2 steps", "computer_look")
	if strings.Contains(text(r), "Subject") {
		t.Errorf("shows the window: %s", text(r))
	}
	d.ask("computer_act", `{"app":"Mail","steps":[{"do":"press","name":"Send"},{"do":"key","keys":"cmd+q"}]}`, d.allow)
}

func TestWhoSeesTheWindowAfterTheSteps(t *testing.T) {
	t.Parallel()
	rule := func(action domain.RuleAction, tool, pattern string) domain.ApprovalRule {
		return domain.ApprovalRule{ID: string(action) + tool, Action: action, Match: domain.RuleMatch{Kind: approvals.KindComputer, Server: "acorn", Tool: tool, Pattern: pattern}}
	}
	askSteps, allowSteps := rule(domain.ActionAsk, "computer_ui_press", ""), rule(domain.ActionAllow, "computer_ui_press", "")
	once, always, spoken := approvals.Answer{Decision: domain.DecisionAllowOnce}, approvals.Answer{Decision: domain.DecisionAllowAlways}, approvals.Answer{Decision: domain.DecisionAllowOnce, Spoken: true}
	for name, c := range map[string]struct {
		rules  []domain.ApprovalRule
		answer *approvals.Answer
		sees   []domain.Preset
	}{
		"a yes on the card":     {[]domain.ApprovalRule{askSteps}, &once, []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous}},
		"a spoken yes":          {[]domain.ApprovalRule{askSteps}, &spoken, []domain.Preset{domain.PresetAutonomous}},
		"a saved rule":          {[]domain.ApprovalRule{allowSteps}, nil, []domain.Preset{domain.PresetAutonomous}},
		"saved rules for both":  {[]domain.ApprovalRule{allowSteps, rule(domain.ActionAllow, "computer_ui_tree", "Mail")}, nil, []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous}},
		"reading asks":          {[]domain.ApprovalRule{askSteps, rule(domain.ActionAsk, "computer_ui_tree", "")}, &once, nil},
		"reading this app asks": {[]domain.ApprovalRule{askSteps, rule(domain.ActionAsk, "computer_window_*", "Mail")}, &once, nil},
		"a rule, but looks ask": {[]domain.ApprovalRule{allowSteps, rule(domain.ActionAsk, "computer_look", "")}, nil, nil},
		"reading is denied":     {[]domain.ApprovalRule{askSteps, rule(domain.ActionDeny, "computer_ui_tree", "")}, &once, nil},
		"always, but looks ask": {[]domain.ApprovalRule{rule(domain.ActionAsk, "computer_*", "")}, &always, nil},
	} {
		for _, preset := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
			t.Run(name+", "+string(preset), func(t *testing.T) {
				t.Parallel()
				d := deskAt(t, preset)
				for _, r := range c.rules {
					if err := d.a.Store.CreateRule(d.ctx, r); err != nil {
						t.Fatal(err)
					}
				}
				var r tools.Result
				if c.answer == nil {
					r = d.run("computer_act", sendTwice)
				} else {
					r = d.ask("computer_act", sendTwice, func(card domain.ApprovalRequest) {
						if !strings.HasSuffix(domain.Deref(card.Preview), "\nThen read what Mail shows.") {
							t.Errorf("card %s", domain.Deref(card.Preview))
						}
						decide(t, d.a, d.ctx, card.ID, *c.answer)
					})
				}
				d.says(r, false, "all 2 steps")
				if sees := slices.Contains(c.sees, preset); strings.Contains(text(r), "Subject") != sees || strings.Contains(text(r), "computer_look has to ask") == sees {
					t.Errorf("want to see %v: %s", sees, text(r))
				}
				if cards, _ := d.a.Store.ApprovalRequests(d.ctx, domain.ApprovalPending, 10); len(cards) != 0 {
					t.Errorf("a card waits: %+v", cards)
				}
			})
		}
	}
}

func TestAYesForOneAppShowsNoOther(t *testing.T) {
	t.Parallel()
	mailplane := func(d *desk) (any, error) {
		return map[string]any{"app": "Mailplane", "bundleId": "com.mailplane", "pid": 7, "windows": 1, "text": "w0 window \"Letter from Ann\"",
			"nodes": []map[string]any{{"id": "w0", "role": "window", "title": "Letter from Ann"}}}, nil
	}
	for _, preset := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced} {
		for name, atOnce := range map[string]bool{"from the start": true, "after a step": false} {
			t.Run(name+", "+string(preset), func(t *testing.T) {
				t.Parallel()
				d := deskAt(t, preset)
				d.mac.on = func(action string, _ map[string]any) (any, error) {
					if action == "ui_tree" && (atOnce || d.mac.actions() != "") {
						return mailplane(d)
					}
					return nil, nil
				}
				r := d.ask("computer_act", sendTwice, d.allow)
				d.says(r, false, "all 2 steps", "computer_look has to ask")
				if strings.Contains(text(r), "Ann") || strings.Contains(text(r), "Mailplane") {
					t.Errorf("shows another app: %s", text(r))
				}
			})
		}
	}
	d := deskAt(t, domain.PresetBalanced)
	d.mac.on = func(action string, args map[string]any) (any, error) {
		switch {
		case args["query"] == "Delete":
			return nil, macDisabled.with(`w0.3 button "Delete the letter from Ann" (disabled)`)
		case action == "ui_tree" && strings.HasSuffix(d.mac.actions(), "ui_press ui_press"):
			return mailplane(d)
		}
		return nil, nil
	}
	r := d.ask("computer_act", sendTwice, d.allow)
	if d.says(r, true, "Stopped at step 2 of 2", "computer_look has to ask"); strings.Contains(text(r), "Ann") {
		t.Errorf("an error shows another app: %s", text(r))
	}
	for _, ref := range []string{"mail.app", "com.apple.mail", "42"} {
		d := deskAt(t, domain.PresetBalanced)
		d.mac.on = func(action string, _ map[string]any) (any, error) {
			if action == "ui_tree" {
				return map[string]any{"app": "Mail", "bundleId": "com.apple.Mail", "pid": 42, "windows": 1, "text": "w0 window \"Inbox\""}, nil
			}
			return nil, nil
		}
		d.says(d.ask("computer_act", strings.Replace(sendTwice, "Mail", ref, 1), d.allow), false, "Inbox")
	}
}

func TestErrorsShowNoWindowWithoutTheRightToRead(t *testing.T) {
	t.Parallel()
	content := macDisabled.with(`w0.3 button "Reply to Ann" value="secret plan" (disabled)`)
	press := domain.ApprovalRule{ID: "p", Action: domain.ActionAllow, Match: domain.RuleMatch{Kind: approvals.KindComputer, Server: "acorn", Tool: "computer_ui_press"}}
	noLook := domain.ApprovalRule{ID: "l", Action: domain.ActionAsk, Match: domain.RuleMatch{Kind: approvals.KindComputer, Server: "acorn", Tool: "computer_look"}}
	for _, preset := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
		for name, c := range map[string]struct {
			err   error
			rules []domain.ApprovalRule
			shows bool
		}{
			"content":            {content, []domain.ApprovalRule{press, noLook}, false},
			"content, by a rule": {content, []domain.ApprovalRule{press}, preset == domain.PresetAutonomous},
			"stopped":            {macStopped.with(), []domain.ApprovalRule{press, noLook}, true},
			"off":                {macOff.with(), []domain.ApprovalRule{press, noLook}, true},
			"switched off":       {macSwitchedOff.with(), []domain.ApprovalRule{press, noLook}, true},
			"no right":           {macNoRight.with(), []domain.ApprovalRule{press, noLook}, true},
			"not allowed":        {macNotAllowed.with("ui_press"), []domain.ApprovalRule{press, noLook}, true},
			"Acorn's own window": {macOwnWindow.with(), []domain.ApprovalRule{press, noLook}, true},
			"locked":             {macLocked.with("Mail"), []domain.ApprovalRule{press, noLook}, true},
			"canceled":           {macCanceled.with(), []domain.ApprovalRule{press, noLook}, true},
			"the open apps":      {macNotRunning.with("Mail", "Mail", "Letters of Ann"), []domain.ApprovalRule{press, noLook}, false},
			"no answer":          {computer.ErrTimeout, []domain.ApprovalRule{press, noLook}, true},
		} {
			t.Run(name+", "+string(preset), func(t *testing.T) {
				t.Parallel()
				d := deskAt(t, preset)
				for _, r := range c.rules {
					if err := d.a.Store.CreateRule(d.ctx, r); err != nil {
						t.Fatal(err)
					}
				}
				d.mac.on = func(action string, _ map[string]any) (any, error) {
					if action == "ui_press" {
						return nil, c.err
					}
					return nil, nil
				}
				r := d.run("computer_act", sendTwice)
				d.says(r, true, "Stopped at step 1 of 2")
				words := strings.NewReplacer("ui_press", "a press step", "Mail's windows", "the windows of this app", "Shell, files and AppleScript still work", "computer_shell still works").Replace(c.err.Error())
				if strings.Contains(text(r), words) != c.shows || !c.shows && strings.Contains(text(r), "Ann") {
					t.Errorf("want the reason %v: %s", c.shows, text(r))
				}
			})
		}
	}
}

func TestARuleSavedDuringTheStepsHoldsTheReading(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	d.mac.on = func(action string, args map[string]any) (any, error) {
		if action == "ui_press" && args["query"] == "Delete" {
			return nil, d.a.Store.CreateRule(d.ctx, domain.ApprovalRule{ID: "r", Action: domain.ActionAsk, Match: domain.RuleMatch{Kind: approvals.KindComputer, Server: "acorn", Tool: "computer_ui_tree"}})
		}
		return nil, nil
	}
	r := d.run("computer_act", sendTwice)
	if d.says(r, false, "all 2 steps", "computer_look has to ask"); strings.Contains(text(r), "Subject") {
		t.Errorf("shows the window: %s", text(r))
	}
}

func TestSecretsInSteps(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetBalanced)
	long := "a very long pass phrase " + strings.Repeat("xyz-", 30)
	mkSecret(t, d.a, d.ctx, "PIN", "471109", nil)
	mkSecret(t, d.a, d.ctx, "LONG", long, nil)
	mkSecret(t, d.a, d.ctx, "HIDDEN", "nope-nope", []string{})
	d.mac.on = func(action string, args map[string]any) (any, error) {
		if v, ok := args["text"].(string); ok {
			d.mac.change(func() { d.mac.controls["Mail"][1].value = domain.Truncate(v, 80) })
		}
		if action == "key" {
			return nil, macDisabled.with(`w0.1 textfield "Subject" value="471109" (disabled)`)
		}
		return nil, nil
	}
	var card domain.ApprovalRequest
	r := d.ask("computer_act", `{"app":"Mail","steps":[{"do":"fill","name":"Subject","text":"{{secret:PIN}}"},{"do":"type","text":"{{secret:LONG}}"},{"do":"key","keys":"return"}]}`, func(c domain.ApprovalRequest) { card = c; d.allow(c) })
	d.says(r, true, "Stopped at step 3", "is disabled.")
	if d.mac.args[0]["text"] != "471109" || d.mac.args[1]["text"] != long {
		t.Errorf("the Mac got %v", d.mac.args)
	}
	stored, _ := d.a.Store.ApprovalRequest(d.ctx, card.ID)
	for _, x := range []string{text(r), string(domain.MustJSON(card)), string(domain.MustJSON(stored))} {
		if strings.Contains(x, "471109") || strings.Contains(x, "a very long pass") {
			t.Errorf("a secret shows: %s", x)
		}
	}
	if !strings.Contains(domain.Deref(card.Preview), "{{secret:PIN}}") {
		t.Errorf("card %s", domain.Deref(card.Preview))
	}
	r = d.ask("computer_act", `{"app":"Mail","steps":[{"do":"press","name":"Send"},{"do":"type","text":"{{secret:HIDDEN}}"}]}`, d.allow)
	if d.says(r, true, "Nothing was done", "not allowed to use the secret HIDDEN"); d.mac.actions() != "ui_set_value type key" {
		t.Errorf("the Mac did %s", d.mac.actions())
	}
}

func TestLargeWindowsAreCut(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	var many []control
	for i := range 600 {
		many = append(many, control{"button", fmt.Sprintf("Row %d of a long list", i), ""})
	}
	d.mac.controls["Big"] = many
	r := text(d.run("computer_look", `{"app":"Big"}`))
	if len(r) > 10000 || !strings.Contains(r, "more elements are left out") || !strings.Contains(r, "full: true") {
		t.Errorf("%d signs: %s", len(r), r[max(0, len(r)-900):])
	}
	d.says(d.run("computer_look", `{"app":"Big","inside":"w0.599"}`), false, "Row 599")
	d.says(d.run("computer_look", `{"app":"Big","full":true}`), false, "Row 0 ", "Row 599 ")
	d.says(d.run("computer_look", `{"app":"Big","inside":"w7"}`), true, "There is no w7")
	d.mac.change(func() { d.mac.controls["Big"][599].name = "Now other" })
	if r := text(d.run("computer_look", `{"app":"Big"}`)); !strings.Contains(r, "changed: w0.599") || len(r) > 1000 {
		t.Errorf("%d signs: %.900s", len(r), r)
	}
}

type macWindow struct {
	title    string
	controls []string
}

func (d *desk) opens(windows ...macWindow) {
	d.mac.on = func(action string, args map[string]any) (any, error) {
		if action != "ui_tree" {
			return nil, nil
		}
		var lines []string
		var nodes []map[string]any
		add := func(depth int, id, role, title string) {
			lines = append(lines, fmt.Sprintf("%s%s %s %q", strings.Repeat("  ", depth), id, role, title))
			nodes = append(nodes, map[string]any{"id": id, "role": role, "title": title})
		}
		for i, w := range windows {
			if only, one := args["window"].(int); one && only != i {
				continue
			}
			add(0, fmt.Sprintf("w%d", i), "window", w.title)
			for j, c := range w.controls {
				add(1, fmt.Sprintf("w%d.%d", i, j), "button", c)
			}
		}
		if args["window"] == nil {
			add(0, "m0", "menubaritem", "File")
		}
		return map[string]any{"app": args["app"], "windows": len(windows), "text": strings.Join(lines, "\n"), "nodes": nodes}, nil
	}
}

func rows(n int, last ...string) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("Row %d of a long list with a name", i))
	}
	return append(out, last...)
}

func TestALongWindowHidesNoOther(t *testing.T) {
	t.Parallel()
	long, second, third := macWindow{"All", rows(300, "Add a row")}, macWindow{"Settings", []string{"Rename"}}, macWindow{"Report", []string{"Export"}}
	for name, windows := range map[string][]macWindow{"first": {long, second, third}, "in the middle": {second, long, third}, "last": {second, third, long}, "alone": {long}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := deskAt(t, domain.PresetAutonomous)
			d.opens(windows...)
			r := d.run("computer_look", `{"app":"Desk"}`)
			d.says(r, false, "Row 0 ", "Add a row", "more elements are left out here", "full: true", `m0 menubaritem "File"`)
			if len(windows) > 1 {
				d.says(r, false, "Rename", "Export")
			}
			if len(text(r)) > 10000 || strings.Contains(text(r), "Row 150 ") {
				t.Errorf("%d signs: %s", len(text(r)), text(r))
			}
			r = d.run("computer_look", `{"app":"Desk"}`)
			d.says(r, false, "Nothing changed", "elements were never shown to you", "full: true")
			d.says(d.run("computer_look", `{"app":"Desk","full":true}`), false, "Row 150 ")
			if r = d.run("computer_look", `{"app":"Desk"}`); !strings.Contains(text(r), "Nothing changed") || strings.Contains(text(r), "never shown") {
				t.Errorf("after everything was shown: %s", text(r))
			}
		})
	}
}

func TestNothingChangedIsNotSaidOfWhatWasNeverShown(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	d.opens(macWindow{"One", rows(130)}, macWindow{"Two", rows(130)})
	if r := text(d.run("computer_look", `{"app":"Desk"}`)); strings.Count(r, "left out here") != 2 || strings.Contains(r, `w1.80 `) {
		t.Fatalf("both windows are too long: %s", r)
	}
	r := d.run("computer_look", `{"app":"Desk","window":1}`)
	d.says(r, false, `w1.0 button`, `w1.80 button`, `w1.129 button`)
	if strings.Contains(text(r), "Nothing changed") {
		t.Errorf("says that nothing changed: %s", text(r))
	}
	d.says(d.run("computer_look", `{"app":"Desk","window":1}`), false, "Nothing changed since you last looked.")
}

func TestTheFirstLookCanBeAtOnePart(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		`{"app":"Desk","inside":"w1.0"}`:             "Rename",
		`{"app":"Desk","inside":"w1","window":1}`:    "Rename",
		`{"app":"Desk","inside":"w0","full":true}`:   "Row 150 ",
		`{"app":"Desk","window":1}`:                  "Rename",
		`{"app":"Desk","inside":"m0"}`:               "File",
		`{"app":"Desk","inside":"w9","show":"both"}`: "There is no w9",
	} {
		t.Run(args, func(t *testing.T) {
			t.Parallel()
			d := deskAt(t, domain.PresetAutonomous)
			d.opens(macWindow{"All", rows(300)}, macWindow{"Settings", []string{"Rename"}})
			d.says(d.run("computer_look", args), strings.Contains(want, "There is no"), want)
			d.says(d.run("computer_look", `{"app":"Desk"}`), false, "Desk, 2 window(s).")
		})
	}
}

func TestLooksAtOnce(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	d.opens(macWindow{"All", rows(300)}, macWindow{"Settings", []string{"Rename"}})
	var answers []<-chan tools.Result
	for range 8 {
		for _, args := range []string{`{"app":"Desk","inside":"w1"}`, `{"app":"Desk","inside":"w1","window":1}`, `{"app":"Desk"}`, `{"app":"Desk","full":true}`, `{"app":"Other","window":1}`} {
			answers = append(answers, d.start("computer_look", args, ""))
		}
	}
	for _, a := range answers {
		d.says(<-a, false, "2 window(s)")
	}
}

func TestVeryManyWindows(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	windows := []macWindow{{"Long", rows(40)}}
	for i := range 400 {
		windows = append(windows, macWindow{title: fmt.Sprintf("Window number %d", i)})
	}
	d.opens(windows...)
	d.says(d.run("computer_look", `{"app":"Desk"}`), false, "Window number 0", "Window number 399", "40 more elements are left out here")
}

func TestPicturesAndTheWholeScreen(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	d.mac.on = func(action string, args map[string]any) (any, error) {
		if action == "screenshot" || action == "window_screenshot" {
			return map[string]any{"imageBase64": "aGk=", "width": 8, "height": 6, "app": args["app"]}, nil
		}
		return nil, nil
	}
	for args, want := range map[string]string{`{}`: "screenshot", `{"app":"Mail","show":"picture"}`: "window_screenshot", `{"app":"Mail","show":"both"}`: "window_screenshot"} {
		d.mac.change(func() { d.mac.did = nil })
		r := d.run("computer_look", args)
		if d.mac.actions() != want || !slices.ContainsFunc(r.Content, func(c tools.Content) bool { return c.Type == "image" }) {
			t.Errorf("%s: %s %s", args, d.mac.actions(), text(r))
		}
		if strings.Contains(text(r), "Subject") != strings.Contains(args, "both") {
			t.Errorf("%s: %s", args, text(r))
		}
	}
	if _, marked := d.a.Approvals.ReadOutside(d.ctx, d.bot.ID); !marked {
		t.Error("not marked as text of others")
	}
}

func TestAnAppWithoutAnOutline(t *testing.T) {
	t.Parallel()
	game := func(t *testing.T, preset domain.Preset) *desk {
		d := deskAt(t, preset)
		d.mac.on = func(action string, _ map[string]any) (any, error) {
			if action == "ui_tree" {
				return nil, macNoOutline.with("Game", "-25205")
			}
			return nil, nil
		}
		return d
	}
	const points = `{"do":"click","x":3,"y":4},{"do":"scroll","x":3,"y":4,"dy":90}`
	for name, c := range map[string]struct{ steps, did string }{
		"points on the screen": {points, "click scroll"},
		"keys":                 {`{"do":"type","text":"a"},{"do":"key","keys":"return"}`, "type key"},
		"opened first":         {`{"do":"open","target":"Game"},` + points, "open click scroll"},
	} {
		for _, preset := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
			t.Run(name+", "+string(preset), func(t *testing.T) {
				t.Parallel()
				d, args := game(t, preset), `{"app":"Game","steps":[`+c.steps+`]}`
				var r tools.Result
				if preset == domain.PresetAutonomous {
					r = d.run("computer_act", args)
				} else {
					r = d.ask("computer_act", args, d.allow)
				}
				d.says(r, false, "Done: all", "Look at a picture")
				if got := strings.Join(slices.DeleteFunc(strings.Fields(d.mac.actions()), func(a string) bool { return a == "ui_tree" }), " "); got != c.did {
					t.Errorf("the Mac did %s", got)
				}
			})
		}
	}
	d := game(t, domain.PresetAutonomous)
	d.says(d.run("computer_look", `{"app":"Game"}`), true, "gives no access to its windows", "computer_look without app")
}

func TestOpenAppsAndComputers(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetBalanced)
	d.mac.names = []string{"Studio", "Air"}
	d.mac.on = func(action string, _ map[string]any) (any, error) {
		if action == "list_apps" {
			return map[string]any{"apps": []map[string]any{{"name": "Mail", "active": true}, {"name": "Notes", "hidden": true}}}, nil
		}
		return nil, nil
	}
	d.says(d.ask("computer_apps", `{}`, d.allow), false, "Studio", "Air", "Mail (in front)", "Notes (hidden)")
	r := d.ask("computer_apps", `{}`, func(c domain.ApprovalRequest) {
		decide(t, d.a, d.ctx, c.ID, approvals.Answer{Decision: domain.DecisionDeny})
	})
	if d.says(r, false, "Studio", "Air"); strings.Contains(text(r), "Mail") {
		t.Errorf("shows apps after a no: %s", text(r))
	}
	d.says(d.run("computer_devices", `{}`), false, "Studio", "Air")
	d.ask("computer_act", `{"device":"air","steps":[{"do":"open","target":"Notes"}]}`, func(c domain.ApprovalRequest) {
		if p := domain.Deref(c.Preview); !strings.Contains(p, "On the computer “Air”.") {
			t.Errorf("card %s", p)
		}
		d.allow(c)
	})
	d.mac.off = errors.New("off")
	d.says(d.run("computer_apps", `{}`), false, "No computer is available")
	d.says(d.run("computer_act", sendTwice), true, "no computer is available")
}

func TestOldToolNamesStillAsk(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetBalanced)
	for name, args := range map[string]string{
		"computer_screenshot": `{}`, "computer_click": `{"x":1,"y":2}`, "computer_type": `{"text":"a"}`, "computer_key": `{"keys":"cmd+s"}`,
		"computer_scroll": `{"x":1,"y":2,"dy":3}`, "computer_open": `{"target":"Notes"}`, "computer_ui_tree": `{"app":"Mail"}`, "computer_ui_press": `{"app":"Mail","query":"Send"}`,
		"computer_ui_set_value": `{"app":"Mail","element":"w0.1","text":"a"}`, "computer_window_screenshot": `{"app":"Mail"}`, "computer_applescript": `{"script":"beep"}`,
		"computer_read_file": `{"path":"~/a"}`, "computer_write_file": `{"path":"~/a","content":"b"}`,
	} {
		if tl := find(d.ts, name); tl == nil || !tl.Unlisted {
			t.Errorf("%s is listed or gone", name)
		}
		r := d.ask(name, args, func(c domain.ApprovalRequest) {
			if c.Tool != name || c.Title == "" {
				t.Errorf("%s: card of %s, %q", name, c.Tool, c.Title)
			}
			d.allow(c)
		})
		if r.IsError {
			t.Errorf("%s: %s", name, text(r))
		}
	}
}

func TestCommandsAnswerInPlainText(t *testing.T) {
	t.Parallel()
	d := deskAt(t, domain.PresetAutonomous)
	d.mac.on = func(string, map[string]any) (any, error) {
		return map[string]any{"exitCode": 3, "stdout": "one\n" + strings.Repeat("x", 90000) + "\nlast", "stderr": "bad"}, nil
	}
	r := d.run("computer_shell", `{"command":"cat a"}`)
	d.says(r, false, "one\n", "characters left out here", "\nlast", "[stderr]\nbad", "Exit code 3.", "sed -n")
	if len(text(r)) > 42000 {
		t.Errorf("%d signs", len(text(r)))
	}
}

func TestAMacWithAnOlderAppKnowsEveryAction(t *testing.T) {
	t.Parallel()
	known := map[string]string{
		"screenshot": "", "click": "x y button count", "type": "text app", "key": "keys app", "scroll": "x y dx dy", "open": "target background",
		"shell": "command timeoutSeconds", "list_apps": "", "ui_tree": "app window maxDepth maxNodes", "window_screenshot": "app title window",
		"ui_press": "app element query role window action", "ui_set_value": "app element query role window text",
	}
	d := deskAt(t, domain.PresetAutonomous)
	seen := map[string]bool{}
	d.mac.on = func(action string, args map[string]any) (any, error) {
		d.mac.change(func() {
			fields, ok := known[action]
			if !ok {
				t.Errorf("the app 0.4.5 does not know %s", action)
			}
			for f := range args {
				if !slices.Contains(strings.Fields(fields), f) {
					t.Errorf("the app 0.4.5 does not know %s of %s", f, action)
				}
			}
			seen[action] = true
		})
		return nil, nil
	}
	d.run("computer_apps", `{}`)
	d.run("computer_look", `{}`)
	d.run("computer_look", `{"app":"Mail","window":0,"show":"both","full":true}`)
	d.run("computer_shell", `{"command":"ls","timeoutSeconds":5}`)
	d.ask("computer_act", `{"app":"Mail","window":0,"steps":[{"do":"press","element":"w0.0"},{"do":"press","name":"Send","role":"button","action":"press"},{"do":"fill","name":"Subject","role":"textfield","text":"a"},
		{"do":"type","text":"a"},{"do":"key","keys":"cmd+s"},{"do":"open","target":"Notes","background":false}]}`, d.allow)
	d.ask("computer_act", `{"steps":[{"do":"click","x":1,"y":2,"button":"right","count":2},{"do":"scroll","x":1,"y":2,"dx":3,"dy":4}]}`, d.allow)
	if len(seen) != len(known) {
		t.Errorf("tried %d of %d actions", len(seen), len(known))
	}
}
