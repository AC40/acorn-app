package acorntools

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"acorn/internal/computer"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

type mixed struct{ own, theirs string }

func (m mixed) and(b mixed) mixed {
	return mixed{joined(m.own, b.own), joined(m.theirs, b.theirs)}
}

func (m mixed) size() int { return len(m.own) + len(m.theirs) }

func joined(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "\n" + b
}

func (m mixed) result(label string, pictures ...tools.Content) tools.Result {
	theirs := tools.Result{Content: pictures}
	if m.theirs != "" {
		theirs.Content = append(tools.Text(m.theirs).Content, pictures...)
	}
	if len(theirs.Content) > 0 {
		theirs = fenced(theirs, label)
	}
	if m.own != "" {
		theirs.Content = append(tools.Text(m.own).Content, theirs.Content...)
	}
	return theirs
}

func (c *onComputer) answer(ctx context.Context, m mixed, what string, pictures ...tools.Content) tools.Result {
	src := outside.Source{Kind: "computer", Label: what + " on " + c.dev.Name, BotID: c.bot.ID, TurnID: c.at.Turn}
	c.p.Approvals.MarkOutside(ctx, src)
	return m.result(src.Label, pictures...)
}

func (c *onComputer) failed(ctx context.Context, err error, what string) tools.Result {
	m := c.reason(err)
	if m.theirs == "" {
		return tools.Error(m.own)
	}
	out := c.answer(ctx, m, what)
	out.IsError = true
	return out
}

type mixedError struct {
	mixed
	cause error
}

func (e mixedError) Error() string { return joined(e.own, e.theirs) }

func (e mixedError) Unwrap() error { return e.cause }

func inOwnWords(err error) error {
	if err == nil {
		return nil
	}
	return mixedError{mixed{own: err.Error()}, err}
}

type macSentence struct {
	form        *regexp.Regexp
	own, theirs string
}

const elementID = `([wm][0-9]+(?:\.[0-9]+)*)`

func tellsAll(form, own string) macSentence {
	return macSentence{regexp.MustCompile(`\A(?:` + form + `)\z`), own, ""}
}

func quotes(form, own string) macSentence {
	return macSentence{regexp.MustCompile(`(?s)\A(?:` + form + `)\z`), own, "$said"}
}

var macSentences = []macSentence{
	tellsAll(`The user stopped computer use on this Mac\. (?:Don't retry; ask the user first\.|Don't retry now \([0-9]+ s left\)\. Ask the user before using the Mac again\.)`, "$0"),
	tellsAll(`Computer use is turned off on this Mac\. The user can turn on "Let bots use this Mac" in Acorn's settings\.`, "$0"),
	tellsAll(`This device does not allow bots to use it\. Turn on "Let bots use this Mac" in Acorn settings\.`, "$0"),
	tellsAll(`The user does not allow [a-z_]{1,30} on this Mac\.`, "$0"),
	tellsAll(`Bots can't use Acorn's own windows\. Ask the user to do this step\.`, "$0"),
	tellsAll(`Clicking, typing and key presses need the Accessibility permission, which is off for Acorn on this Mac\. Ask the user to turn on Acorn in System Settings > Privacy & Security > Accessibility\.`, "$0"),
	tellsAll(`Screenshots need the Screen Recording permission, which is off for Acorn on this Mac\. Ask the user to turn on Acorn in System Settings > Privacy & Security > Screen & System Audio Recording, then restart Acorn\.`, "$0"),
	tellsAll(`Canceled\.`, "$0"),
	tellsAll(`macOS is not giving access to .+'s windows right now\. This happens while the Mac is locked or its display sleeps\. Try again after the user unlocks the Mac\. Shell, files and AppleScript still work\.`,
		"macOS is not giving access to the windows of this app right now. This happens while the Mac is locked or its display sleeps. Try again after the user unlocks the Mac. computer_shell still works."),
	tellsAll(`.+ gives no access to its windows \(Accessibility error (-?[0-9]+)\)\. Some apps don't support Accessibility\. Use applescript or shell for this app instead\.`,
		"This app gives no access to its windows (Accessibility error $1). Some apps don't support Accessibility. Use computer_shell, or a picture of the whole screen (computer_look without app) with click and scroll steps."),
	tellsAll(`.+ did not answer \(it may be busy or still starting\)\. Wait a moment and try again\.`, "This app did not answer (it may be busy or still starting). Wait a moment and try again."),
	tellsAll(`.+ refused [a-z]+ on `+elementID+` \(Accessibility error (-?[0-9]+)\)\.`, "The app refused this step on $1 (Accessibility error $2)."),
	tellsAll(`.+ refused the new value for `+elementID+` \(Accessibility error (-?[0-9]+)\)\. Use type with app to send it as keystrokes instead\.`,
		"The app refused the new value for $1 (Accessibility error $2). Use a type step with app to send it as keystrokes instead."),
	tellsAll(`.+ did not let Acorn change `+elementID+` \(Accessibility error (-?[0-9]+)\)\. Try ui_press on it instead\.`,
		"The app did not let Acorn change $1 (Accessibility error $2). Try a press step on it instead."),
	tellsAll(`Element `+elementID+` no longer exists in .+; the window changed\. Call ui_tree again and use a fresh id\.`,
		"Element $1 is not there any more: the window changed. Call computer_look again and use a fresh id."),
	tellsAll(`.+ has no window to capture\. Open one with .+`, "This app has no window to capture. Open one with a press step on a menu item or with a key step like cmd+n."),
	quotes(`(?P<said>`+elementID+` .+ is disabled\.)`, "$2 is disabled."),
	quotes(`(?P<said>`+elementID+` \(.+\) can't be pressed.*\.) Press its parent or a child instead .+`, "$2 can't be pressed. Press its parent or a child instead (see computer_look), or use a key step with app for a keyboard shortcut."),
	quotes(`(?P<said>`+elementID+` \(.+\) is not editable\.) Find the text field itself .+`, "$2 is not editable. Find the text field itself with computer_look (it is marked editable)."),
	quotes(`(?P<said>No element matching ".+\.) Call ui_tree to see what the window contains\.`, "The app has no control that fits this step. Call computer_look to see what the window contains."),
	quotes(`".+" is not running on this Mac\. Start it .+ (?P<said>Open apps: .+)`, "This app is not running on this Mac. Start it with an open step (background: true keeps it behind the others), then try again."),
}

func (c *onComputer) reason(err error) mixed {
	if e, ok := errors.AsType[mixedError](err); ok {
		return mixed{e.own, c.hide.String(e.theirs)}
	}
	for _, known := range []error{computer.ErrNoDevice, computer.ErrTimeout, context.Canceled} {
		if errors.Is(err, known) {
			return mixed{own: known.Error()}
		}
	}
	text := err.Error()
	for _, s := range macSentences {
		if m := s.form.FindStringSubmatchIndex(text); m != nil {
			fill := func(words string) string { return macWords.Replace(string(s.form.ExpandString(nil, words, text, m))) }
			return mixed{fill(s.own), c.hide.String(fill(s.theirs))}
		}
	}
	return mixed{"The Mac could not do it. What it said is below.", c.hide.String(macWords.Replace(text))}
}

var macWords = strings.NewReplacer("ui_tree", "computer_look", "ui_press", "a press step", "ui_set_value", "a fill step", "write_file", "computer_shell", "applescript or shell", "computer_shell")
