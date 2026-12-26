package approvals

import (
	"cmp"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"acorn/internal/domain"
)

// Glob reports whether s matches pattern. "*" matches any run of
// characters (including "/" and spaces), "?" one character. Case is ignored.
func Glob(pattern, s string) bool {
	p := []rune(strings.ToLower(pattern))
	t := []rune(strings.ToLower(s))
	// Iterative wildcard matching with backtracking to the last "*".
	pi, ti := 0, 0
	star, mark := -1, 0
	for ti < len(t) {
		switch {
		// The wildcard first: a "*" in the text (rm *.log) must not use it up
		// as an ordinary letter, or a deny rule "rm *" would miss it.
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, ti
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == t[ti]):
			pi++
			ti++
		case star >= 0:
			pi = star + 1
			mark++
			ti = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// ruleMatches reports whether a rule applies to a request.
func ruleMatches(r domain.ApprovalRule, req Request) bool {
	if r.BotID != nil && *r.BotID != req.BotID {
		return false
	}
	if req.Kind != KindSecret {
		if r.Action == domain.ActionAllow && runsShell(req) && oddSigns(cmp.Or(req.Preview, req.Title)) {
			return false
		}
		// A rule is made from a card, and a card writes out what the eye does
		// not see.
		r.Match.Pattern, req.Preview, req.Title = Visible(r.Match.Pattern), Visible(req.Preview), Visible(req.Title)
	}
	if r.Match.Exact {
		return exactMatches(r, req)
	}
	m := r.Match
	if m.Kind != "" && !Glob(m.Kind, req.Kind) {
		return false
	}
	if m.Server != "" && !Glob(m.Server, req.Server) {
		return false
	}
	if m.Tool != "" && !Glob(m.Tool, req.Tool) {
		return false
	}
	if m.Pattern != "" {
		if req.Kind == KindSecret {
			return secretMatches(m.Pattern, req, r.Action == domain.ActionAllow)
		}
		if runsShell(req) {
			return commandMatches(m.Pattern, req, r.Action == domain.ActionAllow)
		}
		if IsFileKind(req.Kind) && r.Action == domain.ActionAllow && hasDotSteps(req.Preview) {
			// "*" also matches "/", so a rule for a folder would match
			// "folder/../../elsewhere". A path with "." or ".." steps is
			// allowed only by a rule for exactly that text.
			return strings.EqualFold(m.Pattern, req.Preview)
		}
		if !Glob(m.Pattern, req.Preview) && !Glob(m.Pattern, req.Title) {
			return false
		}
	}
	return true
}

// hasDotSteps reports whether a path has a "." or ".." step.
func hasDotSteps(path string) bool {
	for _, step := range strings.Split(path, "/") {
		if step == "." || step == ".." {
			return true
		}
	}
	return false
}

// commandMatches matches a rule pattern against a shell command. A command
// line can chain several commands ("ls x; rm -rf ~"), so:
//
//   - an allow rule matches only when every simple command matches the
//     pattern and the line has no command substitution and no output
//     redirection to a file;
//   - deny and ask rules match when the whole line or any simple command
//     matches, also behind a shell word, an assignment, a program that starts
//     others ("sudo") or inside "bash -c" and $(…); see eachCommand.
func commandMatches(pattern string, req Request, allow bool) bool {
	line := req.Preview
	if line == "" {
		line = req.Title
	}
	return lineMatches(pattern, line, req.Title, allow)
}

func lineMatches(pattern, line, title string, allow bool) bool {
	if !allow {
		return title != "" && Glob(pattern, title) || startsWhat(line, func(c string) bool { return Glob(pattern, c) })
	}
	shell := readShell(line)
	return !shell.unsafe && len(shell.parts) > 0 && !slices.ContainsFunc(shell.parts, func(p string) bool { return !Glob(pattern, p) })
}

// SecretInput reads the secret names and the command (empty for gateway
// calls) from the input of a secret request.
func SecretInput(input []byte) (names []string, command string) {
	var in struct {
		Names   []string `json:"names"`
		Command string   `json:"command"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil, ""
	}
	seen := map[string]bool{}
	for _, n := range in.Names {
		if n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names, in.Command
}

// SecretSubject is what a rule pattern for kind secret describes: the
// sorted secret names joined by commas, then ": " and the command if there
// is one ("GITHUB_TOKEN,NPM_TOKEN: npm publish").
func SecretSubject(names []string, command string) string {
	s := strings.Join(names, ",")
	if command != "" {
		s += ": " + command
	}
	return s
}

// secretMatches matches a rule pattern against a secret request. An allow
// rule's pattern is "NAMES" or "NAMES: COMMAND": NAMES must match the
// request's sorted, comma-joined names, and COMMAND, when given, must equal
// the command or cover it like an execute allow rule (every part matches,
// nothing unsafe). Deny and ask rules match the subject, preview or title.
func secretMatches(pattern string, req Request, allow bool) bool {
	names, command := SecretInput(req.Input)
	if !allow {
		return Glob(pattern, SecretSubject(names, command)) || Glob(pattern, req.Preview) || Glob(pattern, req.Title)
	}
	if len(names) == 0 {
		return false
	}
	namePat, cmdPat, hasCmd := strings.Cut(pattern, ": ")
	if !Glob(namePat, strings.Join(names, ",")) {
		return false
	}
	if !hasCmd {
		return true
	}
	if command == "" {
		return false
	}
	return command == cmdPat || lineMatches(cmdPat, command, "", true)
}

// specificity ranks matching rules: bot rules beat global rules, and rules
// with more conditions beat broader ones.
func specificity(r domain.ApprovalRule) int {
	n := 0
	if r.BotID != nil {
		n += 100
	}
	for _, f := range []string{r.Match.Kind, r.Match.Server, r.Match.Tool, r.Match.Pattern} {
		if f != "" {
			n += 10
			if r.Match.Exact || !strings.ContainsAny(f, "*?") {
				n++ // exact beats glob
			}
		}
	}
	return n
}

func strictness(action domain.RuleAction) int {
	switch action {
	case domain.ActionDeny:
		return 2
	case domain.ActionAsk:
		return 1
	}
	return 0
}

// bestRule picks the rule that decides req, or nil.
func bestRule(rules []domain.ApprovalRule, req Request) *domain.ApprovalRule {
	var best *domain.ApprovalRule
	for i := range rules {
		r := &rules[i]
		if !ruleMatches(*r, req) {
			continue
		}
		if best == nil {
			best = r
			continue
		}
		sb, sr := specificity(*best), specificity(*r)
		if sr > sb || (sr == sb && strictness(r.Action) > strictness(best.Action)) {
			best = r
		}
	}
	return best
}

// PresetAction is the built-in decision of a preset when no rule matches.
func PresetAction(preset domain.Preset, req Request) domain.RuleAction {
	readOnly := req.readOnly()
	destructive := req.destructive()
	switch {
	case req.Kind == KindQuestion:
		return domain.ActionAsk
	case alwaysPerson(req):
		return domain.ActionAsk
	case req.Kind == KindApple:
		return applePreset(preset, req)
	case req.Kind == KindMail:
		return mailPreset(preset, req)
	}
	if preset == domain.PresetAutonomous {
		return domain.ActionAllow
	}
	switch req.Kind {
	case KindRead, KindSearch, KindThink:
		return domain.ActionAllow
	case KindComputer:
		// The user's own Mac: ask unless the user made a rule.
		return domain.ActionAsk
	case KindSecret:
		// A secret value leaves the vault: ask unless the user made a rule.
		return domain.ActionAsk
	}
	// careful does not trust readOnlyHint from a remote connection; Acorn's
	// own read-only tools stay allowed.
	if readOnly && !destructive && !(preset == domain.PresetCareful && req.Kind == KindMCP) {
		return domain.ActionAllow
	}
	if preset == domain.PresetCareful {
		return domain.ActionAsk
	}
	// balanced
	if destructive || req.Kind == KindDelete {
		return domain.ActionAsk
	}
	return domain.ActionAllow
}

// Risk estimates how risky a request is, for the approval card.
func Risk(req Request) string {
	readOnly := req.readOnly()
	destructive := req.destructive()
	// Some connections mark every tool that is not read-only as destructive
	// (a browser's "navigate" and "click", for example). The card says "high
	// risk" for those only when the name says that something is removed.
	if destructive && req.Kind == KindMCP && !req.own() && !removes(req.Tool) {
		return domain.RiskMedium
	}
	if req.Class.SendsEmail() {
		return domain.RiskMedium
	}
	switch {
	case destructive, req.unknown(), req.Kind == KindDelete:
		return domain.RiskHigh
	case req.Kind == KindExecute, req.Kind == KindEdit, req.Kind == KindMove, req.Kind == KindComputer, req.Kind == KindSecret,
		(req.Kind == KindApple || req.Kind == KindMail) && !readOnly:
		return domain.RiskMedium
	}
	return domain.RiskLow
}

// removes reports whether a tool name says that the tool removes or
// overwrites something.
func removes(tool string) bool {
	t := strings.ToLower(tool)
	for _, w := range []string{"delete", "remove", "drop", "destroy", "purge", "trash", "wipe", "erase", "reset", "revoke", "truncate", "overwrite", "uninstall", "kill"} {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}
