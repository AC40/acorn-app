package approvals

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"acorn/internal/domain"
)

// How a request is put to the user in a voice call, and whether a spoken yes
// may decide it at all. Like the card, all of it is made from the stored
// request; no model writes a word of it. The rule: by voice only what the
// user can hear whole and what can be put right again. Everything else needs
// the screen.

// Spoken is a request in words to say.
type Spoken struct {
	// What finishes "I want to …"; it is also what the read-back repeats.
	What string
	// Details is the rest that has to be known before a yes ("" = nothing).
	Details string
	// Screen says why a spoken answer cannot decide this ("" = it can).
	Screen string
	// Why answers "why do you ask?".
	Why string
}

// ByVoice reports whether a spoken yes may decide the request.
func (s Spoken) ByVoice() bool { return s.Screen == "" }

// spokenLimit is how much text a person can follow by ear before a yes.
const spokenLimit = 240

// projectCommand is a command that builds or tests a project, or runs one of
// its scripts.
var projectCommand = regexp.MustCompile(`^((python3?|node) [^-]|(npm|pnpm|yarn|bun) (run )?(test|build|lint|check|typecheck)(-all)?( |$)|(npm|pnpm|yarn) (install|ci)$|(go|cargo) (build|test|vet|check)( |$)|make( (all|test|build|check))?$)`)

// commandByVoice reports whether it is known that a command does no harm that
// stays. No warning is not enough: most programs are not known here.
func commandByVoice(line string) bool {
	return commandDanger(line, 0) == "" || !readShell(line).unsafe && !slices.ContainsFunc(CommandWords(line), func(words []string) bool {
		return !projectCommand.MatchString(strings.Join(words, " "))
	})
}

// Speak puts a stored request into words for a call.
func Speak(r domain.ApprovalRequest) Spoken {
	req := requestOf(r)
	out := Spoken{What: r.Summary}
	if out.What == "" {
		out.What = Summary(req)
	}
	if out.What == "" {
		out.What = LowerFirst(r.Title)
	}
	if r.Because != nil {
		out.Why = r.Because.Text
	}
	if r.Reason != "" {
		out.Why = strings.TrimSpace(out.Why + " My own reason: " + sentence(r.Reason))
	}
	out.Screen = needsScreen(r, req)
	if out.Screen == "" {
		out.Details, out.Screen = spokenDetails(req, out.What)
	}
	if out.Screen == "" && !(hearable(out.What) && hearable(out.Details)) {
		out.Screen = "I can't read all of it out loud."
	}
	out.What, out.Details = oneLine(out.What), oneLine(out.Details)
	return out
}

// needsScreen names why the kind of a request rules out a spoken answer.
func needsScreen(r domain.ApprovalRequest, req Request) string {
	switch {
	case r.Kind == KindQuestion:
		return "It's a question with answers to pick."
	case r.Kind == KindSecretRequest:
		return "Please don't say it out loud, type it there."
	case r.Kind == KindSecret:
		return "A secret is only released on the screen."
	case r.Kind == KindSite:
		return "You need to see the exact name of the website."
	case r.Class.SendsEmail():
		return "An email only goes out after you've seen it."
	case r.Class.SendsAsUser():
		return "A message only goes out after you've seen it."
	case r.Kind == KindMail:
		return "You need to see which mails it means."
	case r.Class.Asks == domain.Person:
		return "Something like this is only decided on the screen."
	// What the safety check marked. The text of other people may have led the
	// bot to this, and its words could sound harmless on purpose. Most cards
	// carry an opinion of the reviewer; only a doubt counts. Its "allow", or no
	// answer from it, leaves the rules below.
	case len(r.Outside) > 0, r.Because != nil && r.Because.Kind == domain.BecauseOutside:
		return "I've read text from other people before this, so I need you to look at it."
	case r.Review != nil && r.Review.Decision != domain.ReviewAllow && !r.Review.Failed:
		return "The safety check wasn't sure about it, so I need you to look at it."
	}
	// The stored warnings and those of today's rules: the stricter counts.
	for _, w := range append(append([]domain.ApprovalWarning{}, r.Warnings...), Warnings(req)...) {
		switch w.Kind {
		case domain.WarnIrreversible:
			return "It can't be undone, so I need you to look at it."
		case domain.WarnSends:
			return "Other people will see it, so I need you to look at it."
		case domain.WarnCosts:
			return "It may cost money, so I need you to look at it."
		case domain.WarnSecret:
			return "A secret is only released on the screen."
		case domain.WarnAdmin:
			return "It has a lot of power, so I need you to look at it."
		}
	}
	switch {
	case r.Risk != domain.RiskLow && r.Risk != domain.RiskMedium, removes(r.Tool):
		return "It's risky, so I need you to look at it."
	case r.Kind == KindComputer && r.Class.Effect != domain.Reads && !r.Class.Told:
		return "You need to see your screen for that."
	case r.Kind == KindExecute && !commandByVoice(cmp.Or(req.Preview, req.Title)):
		return "I can't tell what that command does, so I need you to look at it."
	case r.Tool == "routine_watch_command":
		return "It would run again and again, so I need you to look at it."
	}
	return ""
}

// spokenDetails says what the summary leaves out, whole or not at all.
func spokenDetails(req Request, what string) (details, screen string) {
	const tooLong = "It's too much to read out loud."
	switch {
	case req.Kind == KindExecute:
		c, ok := spokenCommand(cmp.Or(req.Preview, req.Title))
		if !ok {
			return "", "The command is too long or too odd to read out loud."
		}
		return "The command is: " + c + ".", ""
	case req.Kind == KindEdit:
		if _, _, own := ownFolder(req.Kind, req.Preview); !own {
			return "", "It changes a file outside my own folder."
		}
		return "What I write in it is on your screen.", ""
	case req.Kind == KindFetch && (req.Tool != "web_search" || req.Preview != ""):
		u, err := url.Parse(req.Preview)
		if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || len(req.Preview) > 100 {
			return "", "The address is too long or too odd to read out loud."
		}
		if p := strings.Trim(u.Path, "/"); p != "" {
			return "The page is " + spokenPath(p) + ".", ""
		}
		return "", ""
	case req.Kind == KindApple && req.Preview != "":
		if len([]rune(req.Preview)) > spokenLimit {
			return "", tooLong
		}
		return sentence(strings.ReplaceAll(strings.TrimSpace(req.Preview), "\n", ". ")), ""
	}
	text, ok := spokenInput(req.Input, what)
	if !ok || len([]rune(text)) > spokenLimit {
		return "", tooLong
	}
	return text, ""
}

// spokenInput reads a tool's input out as "name: value" pairs. ok is false
// when it has parts that cannot be read out (objects in objects). A text that
// already stands in what is not said twice.
func spokenInput(raw json.RawMessage, what string) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", true
	}
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return "", false
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		var v string
		switch x := in[k].(type) {
		case nil:
			continue
		case []any:
			var parts []string
			for _, e := range x {
				p, ok := scalar(e)
				if !ok {
					return "", false
				}
				parts = append(parts, p)
			}
			v = strings.Join(parts, ", ")
		default:
			p, ok := scalar(x)
			if !ok {
				return "", false
			}
			v = p
		}
		if v = strings.TrimSpace(v); len(v) > 2 && strings.Contains(strings.ToLower(what), strings.ToLower(v)) {
			continue
		}
		if v != "" {
			out = append(out, sentence(toolWords(k)+": "+strings.ReplaceAll(v, "\n", ". ")))
		}
	}
	return strings.Join(out, " "), true
}

func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		if x {
			return "yes", true
		}
		return "no", true
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%.2f", x), ".00"), true
	}
	return "", false
}

var plainCommand = regexp.MustCompile(`^[A-Za-z0-9 ._/@:=,+-]{1,80}$`)

// spokenCommand reads a short plain command out sign by sign. Anything with
// quotes, pipes, wildcards or variables is not plain.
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

// hearable reports whether a voice says everything that stands in s. Signs
// that speech leaves out, or that are invisible, would hide a part of it.
func hearable(s string) bool {
	if strings.Contains(s, "…") {
		return false // cut short
	}
	for _, r := range s {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.Is(unicode.Mn, r), r == ' ', r == '\n':
		case strings.ContainsRune(`.,:;!?'"()-/@&%+“”‘’–—€$£#_~`, r):
		default:
			return false
		}
	}
	return true
}

// sentence ends s with a full stop when it has no end of its own.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.ContainsRune(".!?", []rune(s)[len([]rune(s))-1]) {
		s += "."
	}
	return s
}
