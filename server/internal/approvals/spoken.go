package approvals

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"acorn/internal/domain"
)

type Spoken struct {
	What    string
	Details string
	All     string
	Caution string
	Screen  string
	Why     string
	Twice   bool
}

func (s Spoken) ByVoice() bool { return s.Screen == "" }

const (
	spokenStart = 250
	spokenLimit = 1200
	spokenAll   = 3000
)

var projectCommand = regexp.MustCompile(`^((python3?|node) [^-]|(npm|pnpm|yarn|bun) (run )?(test|build|lint|check|typecheck)(-all)?( |$)|(npm|pnpm|yarn) (install|ci)$|(go|cargo) (build|test|vet|check)( |$)|make( (all|test|build|check))?$)`)

func commandByVoice(line string) bool {
	return commandDanger(line, 0) == "" || !readShell(line).unsafe && !slices.ContainsFunc(CommandWords(line), func(words []string) bool {
		return !projectCommand.MatchString(strings.Join(words, " "))
	})
}

func (s *Service) Speak(ctx context.Context, r domain.ApprovalRequest) Spoken {
	return speak(r, s.readsAfter(ctx, r))
}

func Speak(r domain.ApprovalRequest) Spoken { return speak(r, false) }

func speak(r domain.ApprovalRequest, readsAfter bool) Spoken {
	req := requestOf(r)
	out := Spoken{What: cmp.Or(r.Summary, Summary(req), LowerFirst(r.Title))}
	if r.Because != nil {
		out.Why = r.Because.Text
	}
	if r.Reason != "" {
		out.Why = strings.TrimSpace(out.Why + " My own reason: " + sentence(r.Reason))
	}
	doubt := doubtOf(r)
	out.Twice, out.Caution = weighs(r, req)
	if doubt != "" {
		out.Twice, out.Caution = true, strings.TrimSpace(doubt+" "+out.Caution)
	}
	var d details
	switch r.Kind {
	case KindQuestion:
		out.What, d, out.Twice = "", questionDetails(r), false
	case KindSecretRequest:
		d.screen = "Please don't say it out loud, type it there."
	default:
		d = spokenDetails(req, out.What, readsAfter)
	}
	switch {
	case d.screen != "":
	case d.partial && doubt != "" && d.all == "":
		d.screen = doubt + " And I can't read all of it out loud."
	case d.partial && doubt != "":
		d.text, d.all = d.all, ""
	}
	out.Screen = d.screen
	for text, from := range map[*string]string{&out.What: out.What, &out.Details: d.text, &out.All: d.all} {
		clean, ok := sayable(from)
		if !ok && out.Screen == "" {
			out.Screen = "There are signs in it that I can't read out loud."
		}
		*text = oneLine(clean)
	}
	return out
}

func doubtOf(r domain.ApprovalRequest) string {
	switch {
	case r.Kind == KindQuestion:
		return ""
	case len(r.Outside) > 0, r.Because != nil && r.Because.Kind == domain.BecauseOutside:
		return "I've read text from other people before this."
	case r.Review != nil && r.Review.Decision != domain.ReviewAllow && !r.Review.Failed:
		return "The safety check wasn't sure about it."
	}
	return ""
}

func weighs(r domain.ApprovalRequest, req Request) (twice bool, caution string) {
	switch {
	case r.Kind == KindSite:
		return true, "I can open it from then on, without asking."
	case r.Tool == "routine_watch_command":
		return true, "It runs again and again, without asking."
	case Lasts(r):
		return true, "It goes on from then on, without asking."
	case r.Class.Effect == domain.Sends, r.Class.Asks == domain.Person, r.Kind == KindMail, r.Kind == KindSecret:
		return true, ""
	case r.Risk != domain.RiskLow && r.Risk != domain.RiskMedium, removes(r.Tool):
		return true, ""
	case r.Kind == KindComputer && r.Class.Effect != domain.Reads && !r.Class.SpokenYesIsEnough:
		return true, ""
	case r.Kind == KindExecute && !commandByVoice(cmp.Or(req.Preview, req.Title)):
		return true, ""
	case IsFileKind(r.Kind) && r.Kind != KindRead:
		_, _, own := ownFolder(req.Kind, req.Preview)
		return !own || r.Kind == KindDelete, ""
	case r.Kind == KindFetch && oddAddress(req.Preview):
		return true, ""
	}
	return slices.ContainsFunc(append(slices.Clone(r.Warnings), Warnings(req)...), func(w domain.ApprovalWarning) bool {
		return slices.Contains([]string{domain.WarnIrreversible, domain.WarnSends, domain.WarnCosts, domain.WarnSecret, domain.WarnAdmin}, w.Kind)
	}), ""
}

type details struct {
	text, all, screen string
	partial           bool
}

func questionDetails(r domain.ApprovalRequest) details {
	qs := r.Questions
	if len(qs) == 0 {
		qs = []domain.Question{{Text: r.Title, Options: r.Options}}
	}
	var out []string
	for i, q := range qs {
		text := sentence(q.Text)
		if len(qs) > 1 {
			text = fmt.Sprintf("Number %d: %s", i+1, text)
		}
		var names []string
		for _, o := range q.Options {
			if o.Kind != "text" {
				names = append(names, o.Name)
			}
		}
		if len(names) > 0 {
			text += " You can say: " + strings.Join(names, ", or ") + "."
		}
		out = append(out, text)
	}
	return details{text: strings.Join(out, " ")}
}

func spokenDetails(req Request, what string, readsAfter bool) details {
	req = asCommand(req)
	if command, runs := commandOf(req); runs && command != "" {
		return commandDetails(command)
	}
	var m Email
	switch {
	case req.own() && req.Tool == ToolComputerAct:
		return stepDetails(req, what, readsAfter)
	case req.own() && req.Tool == ToolComputerLook:
		return lookDetails(req)
	case req.Kind == KindSite:
		return hostDetails(req.Preview)
	case IsFileKind(req.Kind):
		if strings.Contains(what, "…") {
			return details{screen: "The name of the file is too long to read out loud."}
		}
		if req.Kind == KindEdit {
			return details{text: "What I write in it is on your screen.", partial: true}
		}
		return details{}
	case req.Kind == KindFetch && (req.Tool != "web_search" || req.Preview != ""):
		return addressDetails(req.Preview)
	case req.Class.Effect == domain.Sends && json.Unmarshal(req.Input, &m) == nil && len(m.To) > 0:
		return emailDetails(m)
	case (req.Kind == KindApple || req.Kind == KindMail) && req.Preview != "":
		return textDetails(req.Preview)
	case req.Kind == KindComputer && (req.Tool == "computer_click" || req.Tool == "computer_ui_press") && inputMap(req.Input)["query"] == nil:
		return details{text: "I can't tell you what is at that place.", partial: true}
	}
	return inputDetails(req.Input, what)
}

func stepDetails(req Request, what string, readsAfter bool) details {
	a, err := ParseComputerAct(req.Input)
	if err != nil {
		return details{screen: "I can't read the steps out loud."}
	}
	var out []string
	unseen := false
	for i, line := range a.Lines() {
		if strings.ContainsAny(domain.Deref(a.Steps[i].Text), "\n\r\t") {
			return details{screen: "The text has several lines, and I can't read out where they end."}
		}
		said := oneLine(secretPlaceholder.ReplaceAllString(line, "the secret $1"))
		if strings.ContainsFunc(said, silent) {
			return details{screen: "There are signs in it that I can't read out loud."}
		}
		unseen = unseen || a.Steps[i].Do == "click" || a.Steps[i].Do == "scroll"
		switch {
		case len(a.Steps) > 1:
			out = append(out, sentence(fmt.Sprintf("Step %d: %s", i+1, said)))
		case said != what:
			out = append(out, sentence("All of it: "+said))
		}
	}
	if unseen {
		out = append(out, "I can't tell you what is at that place.")
	}
	if a.App != "" && readsAfter {
		out = append(out, "Then I read what "+appWords(a.App)+" shows.")
	}
	if a.Device != "" {
		out = append(out, "It is on the computer "+sentence(a.Device))
	}
	text := strings.Join(out, " ")
	if len([]rune(text)) > spokenLimit {
		return details{screen: "The steps are too long to read out loud."}
	}
	return details{text: text, partial: unseen}
}

var secretPlaceholder = regexp.MustCompile(`\{\{secret:([A-Za-z0-9_.-]+)\}\}`)

func silent(r rune) bool {
	clean, ok := sayable(string(r))
	return !ok || clean == " " && !unicode.IsSpace(r)
}

func lookDetails(req Request) details {
	l, err := ParseComputerLook(req.Input)
	switch {
	case err != nil:
		return details{screen: "I can't read it out loud."}
	case l.Device != "":
		return details{text: "It is on the computer " + sentence(l.Device)}
	}
	return details{}
}

func commandOf(req Request) (command string, runs bool) {
	switch {
	case req.Kind == KindSecret:
		_, command = SecretInput(req.Input)
		return command, true
	case req.Kind == KindExecute:
		return cmp.Or(req.Preview, req.Title), true
	case req.Class.Effect == domain.RunsShell, req.Tool == "routine_watch_command":
		command, _ = inputMap(req.Input)["command"].(string)
		return cmp.Or(command, req.Preview), true
	}
	return "", false
}

var hearableProgram = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,40}$`)

func commandDetails(line string) details {
	if c, ok := spokenCommand(line); ok {
		return details{text: "The command is: " + c + "."}
	}
	odd := details{screen: "I can't tell what that command does."}
	if oddSigns(line) {
		return odd
	}
	var programs []string
	for _, words := range CommandWords(line) {
		name := path.Base(words[0])
		if !hearableProgram.MatchString(name) {
			return odd
		}
		if !slices.Contains(programs, name) {
			programs = append(programs, name)
		}
	}
	if len(programs) == 0 || len(programs) > 6 {
		return odd
	}
	lead := "I can't read the command out word for word."
	if readShell(line).unsafe {
		lead = "I can't read the command out word for word, and I can't tell all that it does."
	}
	return details{text: lead + " It starts " + spokenPath(strings.Join(programs, ", then ")) + ".", partial: true}
}

func hostDetails(host string) details {
	if strings.Contains(host, "xn--") || strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) || len(host) > 60 {
		return details{screen: "The name of that website looks odd."}
	}
	letters := make([]string, 0, len(host))
	for _, r := range host {
		letters = append(letters, cmp.Or(map[rune]string{'.': "dot", '-': "dash", ':': "colon"}[r], string(r)))
	}
	return details{text: "Letter by letter: " + strings.Join(letters, ", ") + "."}
}

func oddAddress(address string) bool {
	u, err := url.Parse(address)
	return address != "" && (err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || len(address) > 100)
}

func addressDetails(address string) details {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil {
		return details{screen: "The address is too odd to read out loud."}
	}
	if oddAddress(address) {
		return details{text: "The address goes on with more that I can't read out well.", partial: true}
	}
	if p := strings.Trim(u.Path, "/"); p != "" {
		return details{text: "The page is " + spokenPath(p) + "."}
	}
	return details{}
}

func emailDetails(m Email) details {
	var out []string
	for _, l := range []struct {
		name   string
		people []string
	}{{"To", m.To}, {"Copy to", m.Cc}, {"Hidden copy to", m.Bcc}} {
		if len(l.people) > 0 {
			out = append(out, l.name+": "+strings.Join(l.people, ", ")+".")
		}
	}
	head := strings.Join(append(out, "Subject: "+sentence(m.Subject)), " ")
	if len([]rune(head)) > spokenLimit || !allPlainAddresses(m.Everybody()) {
		return details{screen: "There is something odd about who gets it."}
	}
	d := textDetails(m.Text)
	d.text = head + " The text: " + d.text
	if d.all != "" {
		d.all = head + " The text: " + d.all
	}
	return d
}

func allPlainAddresses(people []string) bool {
	for _, p := range people {
		address := p
		if _, inside, ok := strings.Cut(p, "<"); ok {
			address = inside
		}
		if strings.ContainsFunc(address, func(r rune) bool { return r > unicode.MaxASCII }) {
			return false
		}
	}
	return true
}

func textDetails(text string) details {
	var lines []string
	for l := range strings.Lines(text) {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, sentence(l))
		}
	}
	text = strings.Join(lines, " ")
	runes := []rune(text)
	if len(runes) <= spokenStart*2 {
		return details{text: text}
	}
	start := string(runes[:spokenStart])
	if i := strings.LastIndexFunc(start, unicode.IsSpace); i > 0 {
		start = start[:i]
	}
	d := details{partial: true, text: fmt.Sprintf("It has %d words. It starts: %s", len(strings.Fields(text)), sentence(start))}
	if len(runes) <= spokenAll {
		d.all = text
	}
	return d
}

var inputOrder = map[string]int{"to": -4, "cc": -3, "bcc": -2, "subject": -1, "text": 1, "body": 1, "content": 1, "script": 1}

func inputDetails(raw json.RawMessage, what string) details {
	if len(raw) == 0 || string(raw) == "null" {
		return details{}
	}
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return details{screen: "I can't read it out loud."}
	}
	var out details
	var text, all []string
	for _, k := range slices.SortedFunc(maps.Keys(in), func(a, b string) int {
		return cmp.Or(cmp.Compare(inputOrder[a], inputOrder[b]), cmp.Compare(a, b))
	}) {
		v := strings.TrimSpace(plainValue(in[k]))
		if v == "" || len(v) > 2 && strings.Contains(strings.ToLower(what), strings.ToLower(v)) {
			continue
		}
		d := textDetails(v)
		out.partial = out.partial || d.partial
		text, all = append(text, sentence(toolWords(k)+": "+d.text)), append(all, sentence(toolWords(k)+": "+v))
	}
	out.text = strings.Join(text, " ")
	if len([]rune(out.text)) > spokenLimit {
		return details{screen: "It's too much to read out loud."}
	}
	if out.partial {
		if out.all = strings.Join(all, " "); len([]rune(out.all)) > spokenAll {
			out.all = ""
		}
	}
	return out
}

func plainValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return map[bool]string{true: "yes", false: "no"}[x]
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%.2f", x), ".00")
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = plainValue(e)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			parts = append(parts, toolWords(k)+": "+plainValue(x[k]))
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

var plainCommand = regexp.MustCompile(`^[A-Za-z0-9 ._/@:=,+-]{1,80}$`)

func spokenCommand(c string) (string, bool) {
	c = strings.TrimSpace(c)
	if !plainCommand.MatchString(c) || len(strings.Fields(c)) > 8 {
		return "", false
	}
	return spokenPath(c), true
}

func spokenPath(p string) string {
	p = strings.NewReplacer("--", " dash dash ", "/", " slash ", "_", " underscore ", "=", " equals ", "@", " at ", ":", " colon ", "+", " plus ").Replace(p)
	p = regexp.MustCompile(`\.(\S)`).ReplaceAllString(p, " dot $1")
	p = regexp.MustCompile(`(^|\s)-(\S)`).ReplaceAllString(p, "$1 dash $2")
	return strings.Join(strings.Fields(p), " ")
}

func sayable(s string) (string, bool) {
	ok := true
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t', r == '\r', r == '…', unicode.IsSpace(r):
			return ' '
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.Is(unicode.Mn, r), strings.ContainsRune(`.,:;!?'"()-/@&%+“”‘’–—€$£#_~`, r):
			return r
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), !unicode.IsPrint(r):
			ok = false
		}
		return ' '
	}, s), ok
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.ContainsRune(".!?,;:", []rune(s)[len([]rune(s))-1]) {
		s += "."
	}
	return s
}
