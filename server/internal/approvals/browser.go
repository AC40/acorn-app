package approvals

import (
	"math"
	"regexp"
	"strings"
)

var weightyClick = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(send|submit|pay|buy|order|purchase|checkout|delete|remove|publish|post|share|invite|confirm|accept|agree|authori[sz]e|allow|grant|transfer|sign ?up|subscribe|install|download|upload|save|apply|merge|deploy|senden|absenden|kaufen|bezahlen|bestellen|löschen|entfernen|veröffentlichen|teilen|einladen|bestätigen|zustimmen|akzeptieren|überweisen|speichern|abschicken|kündigen|kuendigen|buchen|abbestellen|abmelden|unsubscribe|book|empty|reset|cancel|disable|enable|log ?out|sign ?out|leeren|zurücksetzen|stornieren)(?:[^\p{L}]|$)`)

var movesOnly = map[string]bool{"arrowdown": true, "arrowup": true, "arrowleft": true, "arrowright": true, "pagedown": true, "pageup": true, "home": true, "end": true, "escape": true, "tab": true, "shift+tab": true}

func ClickLabel(snapshot, ref string) string {
	if ref == "" {
		return ""
	}
	found := ""
	for _, l := range strings.Split(snapshot, "\n") {
		m := snapshotLine.FindStringSubmatch(l)
		if m == nil || !strings.Contains(m[2], "[ref="+ref+"]") {
			continue
		}
		if found != "" {
			return ""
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

func plainClick(req Request, label func(ref string) string) bool {
	if label == nil || !strings.EqualFold(strings.ReplaceAll(req.Tool, "-", "_"), "browser_click") {
		return false
	}
	in := inputMap(req.Input)
	for k := range in {
		if k != "element" && k != "ref" && k != "target" {
			return false
		}
	}
	m := clickName.FindStringSubmatch(label(clickRef(in)))
	return m != nil && aWord.MatchString(m[2]) && !weightyClick.MatchString(m[2])
}

var scrollSteps = map[float64]bool{0: true, 1: true, 2: true, 3: true, 5: true, 10: true, 100: true, 200: true, 300: true, 400: true, 500: true, 600: true, 800: true, 1000: true}

func oddScroll(req Request) bool {
	if !strings.EqualFold(strings.ReplaceAll(req.Tool, "-", "_"), "browser_scroll") {
		return false
	}
	for _, v := range inputMap(req.Input) {
		if n, is := v.(float64); is && !scrollSteps[math.Abs(n)] {
			return true
		}
	}
	return false
}

func clickRef(in map[string]any) string {
	ref, _ := in["ref"].(string)
	if ref == "" {
		ref, _ = in["target"].(string)
	}
	return ref
}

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
	return dangerSends, true
}
