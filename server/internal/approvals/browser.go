package approvals

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// The steps of a browser connection.

// Words in the name of a button that make a click more than a click.
var weightyClick = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(send|submit|pay|buy|order|purchase|checkout|delete|remove|publish|post|share|invite|confirm|accept|agree|authori[sz]e|allow|grant|transfer|sign ?up|subscribe|install|download|upload|save|apply|merge|deploy|senden|absenden|kaufen|bezahlen|bestellen|löschen|entfernen|veröffentlichen|teilen|einladen|bestätigen|zustimmen|akzeptieren|überweisen|speichern|abschicken|kündigen|kuendigen|buchen|abbestellen|abmelden|unsubscribe|book|empty|reset|cancel|disable|enable|log ?out|sign ?out|leeren|zurücksetzen|stornieren)(?:[^\p{L}]|$)`)

// movesOnly are the keys that move through a page.
var movesOnly = map[string]bool{"arrowdown": true, "arrowup": true, "arrowleft": true, "arrowright": true, "pagedown": true, "pageup": true, "home": true, "end": true, "escape": true, "tab": true, "shift+tab": true}

// ClickLabel is what a page itself says about the thing with this mark in the
// last picture that the bot got of it: `- link "About us" [ref=e12]`.
func ClickLabel(snapshot, ref string) string {
	if ref == "" {
		return ""
	}
	found := ""
	for _, l := range strings.Split(snapshot, "\n") {
		// Only what stands behind the name is a mark: the name is a text of
		// the page, and can hold the mark of another thing.
		m := snapshotLine.FindStringSubmatch(l)
		if m == nil || !strings.Contains(m[2], "[ref="+ref+"]") {
			continue
		}
		if found != "" {
			return "" // two things with one mark
		}
		found = m[1]
	}
	return found
}

var snapshotLine = regexp.MustCompile(`^\s*- (\w+(?: "(?:[^"\\]|\\.)*")?)((?: \[[^\]"]*\])+)`)

var (
	clickName = regexp.MustCompile(`^(link|tab) "((?:[^"\\]|\\.)*)"`)
	aWord     = regexp.MustCompile(`\p{L}{3}`)
)

// plainClick reports whether a click only moves through pages: on a link or a
// tab, because a button can do anything, and with a name
// that the page itself names with a word, and not with one that does more
// than that. A key of a keypad has no word, and what the bot calls the thing
// proves nothing.
func plainClick(req Request, label func(ref string) string) bool {
	if label == nil || !strings.EqualFold(strings.ReplaceAll(req.Tool, "-", "_"), "browser_click") {
		return false
	}
	m := clickName.FindStringSubmatch(label(clickRef(inputMap(req.Input))))
	return m != nil && aWord.MatchString(m[2]) && !weightyClick.MatchString(m[2])
}

// MoveOf names a step that only moves through a page. The page notices each
// one, so which one it is tells something: ways is how many the bot can choose
// from, 0 for a click, where the page says how many links it has. name is ""
// for all other steps.
func MoveOf(tool string, input json.RawMessage, label func(ref string) string) (name string, ways int) {
	t := strings.ToLower(strings.ReplaceAll(tool, "-", "_"))
	in := inputMap(input)
	text := func(k string) string { s, _ := in[k].(string); return strings.ToLower(s) }
	switch t {
	case "browser_click":
		if plainClick(Request{Tool: tool, Input: input}, label) {
			for k := range in {
				if k != "element" && k != "ref" && k != "target" {
					// Which button, with which keys, how often: a page sees it all.
					return "odd click " + string(input), tooMany
				}
			}
			return "click " + label(clickRef(in)), 0
		}
	case "browser_press_key":
		if movesOnly[text("key")] {
			return "key " + text("key"), len(movesOnly)
		}
	case "browser_scroll":
		b, _ := json.Marshal(in)
		for _, v := range in {
			if n, is := v.(float64); is && !scrollSteps[math.Abs(n)] {
				return "scroll " + string(b), tooMany
			}
		}
		return "scroll " + string(b), 4 * len(scrollSteps)
	case "browser_wait_for":
		// The page sees how long nothing happens.
		if n, is := in["time"].(float64); is {
			if n != math.Trunc(n) || n < 0 || n > 8 {
				return fmt.Sprintf("wait %v", n), tooMany
			}
			return fmt.Sprintf("wait %v", n), 8
		}
		// Waiting for a text ends at once, or after some seconds.
		return "wait " + string(input), 2
	case "browser_navigate_back", "browser_navigate_forward":
		return t, 2
	case "browser_tab_select", "browser_tab_close", "browser_tab_new":
		b, _ := json.Marshal(in)
		return t + string(b), 4
	case "browser_tabs":
		if a := text("action"); a != "" && a != "list" {
			b, _ := json.Marshal(in)
			return t + string(b), 4
		}
	}
	return "", 0
}

// tooMany ways: this step alone can hold a message.
const tooMany = 1 << 20

// scrollSteps are the distances a bot may scroll with no check.
var scrollSteps = map[float64]bool{0: true, 1: true, 2: true, 3: true, 5: true, 10: true, 100: true, 200: true, 300: true, 400: true, 500: true, 600: true, 800: true, 1000: true}

// Clickable counts the links and tabs in a picture of a page, and how many of
// them have this label.
func Clickable(snapshot, label string) (all, same int) {
	for _, l := range strings.Split(snapshot, "\n") {
		if m := snapshotLine.FindStringSubmatch(l); m != nil && clickName.MatchString(m[1]) {
			if all++; m[1] == label {
				same++
			}
		}
	}
	return all, same
}

func clickRef(in map[string]any) string {
	ref, _ := in["ref"].(string)
	if ref == "" {
		ref, _ = in["target"].(string)
	}
	return ref
}

// browserStep judges the steps of a browser connection: a bot makes dozens
// of them for one job, and most only move through a page.
func browserStep(req Request, in map[string]any, known func(string) bool) (danger string, isStep bool) {
	t := strings.ToLower(req.Tool)
	if !strings.HasPrefix(t, "browser_") && !strings.HasPrefix(t, "browser-") {
		return "", false
	}
	text := func(k string) string { s, _ := in[k].(string); return s }
	step := t[len("browser_"):]
	switch step {
	case "snapshot", "take_screenshot", "screenshot", "wait_for", "tabs", "tab_list", "tab_select", "tab_new", "tab_close", "close",
		"navigate_back", "navigate_forward", "console_messages", "network_requests", "scroll", "find":
		if u := text("url"); u != "" {
			return urlDanger(u, known), true
		}
		return "", true
	case "navigate":
		return urlDanger(text("url"), known), true
	case "press_key":
		if movesOnly[strings.ToLower(text("key"))] {
			return "", true
		}
	}
	// A page can read each letter that is typed before anybody submits it, it sees
	// hover and resize, and a click can do anything (see plainClick).
	return dangerSends, true
}
