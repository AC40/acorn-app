package approvals

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode"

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
//     matches.
func commandMatches(pattern string, req Request, allow bool) bool {
	line := req.Preview
	if line == "" {
		line = req.Title
	}
	return lineMatches(pattern, line, req.Title, allow)
}

func lineMatches(pattern, line, title string, allow bool) bool {
	parts, unsafe := SplitCommand(line)
	if allow {
		if unsafe || len(parts) == 0 {
			return false
		}
		for _, p := range parts {
			if !Glob(pattern, p) {
				return false
			}
		}
		return true
	}
	if Glob(pattern, line) || (title != "" && Glob(pattern, title)) {
		return true
	}
	for _, p := range parts {
		if Glob(pattern, p) {
			return true
		}
	}
	return false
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

// SplitCommand splits a shell line into simple commands at unquoted ;, &,
// &&, |, |&, || and newlines, the way bash does. It knows single, double
// and ANSI-C ($'…') quotes, backslash escapes and comments.
//
// unsafe is true when an allow rule must not cover the line: it has command
// substitution ($( ), backticks, <( ), >( )), a subshell or parentheses, a
// here-document, a redirection that writes a file (anything but /dev/null;
// >&N, N>&M and >&- only duplicate or close descriptors), an unclosed
// quote, or a ${…} expansion with quotes or nested expansions in it. When
// the parser is unsure, it says unsafe.
func SplitCommand(line string) (parts []string, unsafe bool) {
	const (
		qNone = iota
		qSingle
		qDouble
		qANSI
	)
	var cur, word strings.Builder
	inWord := false
	redir := redirNone // a redirection that waits for its target word
	endWord := func() {
		if !inWord {
			return
		}
		inWord = false
		if redir != redirNone {
			if !safeRedirTarget(redir, word.String()) {
				unsafe = true
			}
			redir = redirNone
		}
		word.Reset()
	}
	setRedir := func(r int) {
		endWord()
		if redir != redirNone {
			unsafe = true // two operators in a row
		}
		redir = r
	}
	flush := func() {
		endWord()
		if redir != redirNone {
			unsafe = true // redirection without a target
			redir = redirNone
		}
		if p := strings.TrimSpace(cur.String()); p != "" {
			parts = append(parts, p)
		}
		cur.Reset()
	}
	emit := func(rs ...rune) {
		for _, r := range rs {
			cur.WriteRune(r)
			word.WriteRune(r)
		}
		inWord = true
	}
	rs := []rune(line)
	at := func(i int) rune {
		if i < len(rs) {
			return rs[i]
		}
		return 0
	}
	quote := qNone
	unsafe = oddSigns(line)
	for i := 0; i < len(rs); i++ {
		c, next := rs[i], at(i+1)
		switch quote {
		case qSingle:
			emit(c)
			if c == '\'' {
				quote = qNone
			}
			continue
		case qANSI:
			emit(c)
			if c == '\\' && i+1 < len(rs) {
				emit(next)
				i++
			} else if c == '\'' {
				quote = qNone
			}
			continue
		case qDouble:
			emit(c)
			switch {
			case c == '\\' && i+1 < len(rs):
				emit(next)
				i++
			case c == '"':
				quote = qNone
			case c == '`', c == '$' && next == '(':
				unsafe = true
			case c == '$' && next == '{' && !plainBraceExpansion(rs, i+2):
				unsafe = true
			}
			continue
		}
		switch {
		case c == '\\' && next == '\n':
			// Line continuation: bash removes both; the word goes on.
			cur.WriteRune(c)
			cur.WriteRune(next)
			i++
		case c == '\\':
			emit(c)
			if i+1 < len(rs) {
				emit(next)
				i++
			}
		case c == '\'':
			quote = qSingle
			emit(c)
		case c == '"':
			quote = qDouble
			emit(c)
		case c == '$' && next == '\'':
			quote = qANSI
			emit(c, next)
			i++
		case c == '$' && next == '"':
			quote = qDouble
			emit(c, next)
			i++
		case c == '$' && next == '{':
			if !plainBraceExpansion(rs, i+2) {
				unsafe = true
			}
			emit(c)
		case c == '#' && !inWord:
			// A comment runs to the end of the line.
			for i+1 < len(rs) && rs[i+1] != '\n' {
				i++
			}
		case c == '`', c == '$' && next == '(':
			unsafe = true
			emit(c)
		case c == '(', c == ')':
			// Subshells, process substitution, function definitions.
			unsafe = true
			endWord()
			cur.WriteRune(c)
		case c == ' ', c == '\t':
			endWord()
			cur.WriteRune(c)
		case c == ';', c == '\n':
			flush()
		case c == '|':
			flush()
			if next == '|' || next == '&' {
				i++
			}
		case c == '&' && next == '>':
			// &> and &>> send stdout and stderr to a file.
			endWord()
			cur.WriteRune(c)
			cur.WriteRune(next)
			i++
			if at(i+1) == '>' {
				cur.WriteRune('>')
				i++
			}
			setRedir(redirWrite)
		case c == '&':
			flush()
			if next == '&' {
				i++
			}
		case c == '>':
			endWord()
			cur.WriteRune(c)
			r := redirWrite
			if next == '>' || next == '|' {
				cur.WriteRune(next)
				i++
			}
			if at(i+1) == '&' {
				cur.WriteRune('&')
				i++
				r = redirDup
			}
			setRedir(r)
		case c == '<':
			endWord()
			cur.WriteRune(c)
			r := redirRead
			switch next {
			case '<':
				cur.WriteRune(next)
				i++
				if at(i+1) == '<' { // here-string: a word follows
					cur.WriteRune('<')
					i++
				} else {
					// Here-document: its body lines are not commands.
					unsafe = true
				}
			case '>': // opens the file for writing too
				cur.WriteRune(next)
				i++
				r = redirWrite
			case '&':
				cur.WriteRune(next)
				i++
				r = redirDup
			}
			setRedir(r)
		default:
			emit(c)
		}
	}
	if quote != qNone {
		unsafe = true
	}
	flush()
	return parts, unsafe
}

// oddSigns: bash takes a backslash at the end of a line out before it reads
// anything else, so that "$\⏎(" is "$(". And a control character is a letter
// for bash, but looks like a space or like nothing here. No reader in this
// package follows that; such a line is not harmless.
func oddSigns(line string) bool {
	return strings.Contains(line, "\\\n") || strings.ContainsFunc(line, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

// Pending redirections in SplitCommand.
const (
	redirNone = iota
	redirRead
	redirWrite
	redirDup
)

// safeRedirTarget reports whether a redirection target is harmless: reads,
// /dev/null, and descriptor duplication (>&2, 2>&1, >&-, 2>&1-).
func safeRedirTarget(r int, w string) bool {
	switch r {
	case redirRead:
		// Bash opens a connection for /dev/tcp/host/port.
		return !strings.ContainsAny(w, "$`{*?[") && !bashSocket.MatchString(strings.NewReplacer(`"`, "", `'`, "", `\`, "").Replace(w))
	case redirWrite:
		return w == "/dev/null"
	case redirDup:
		if w == "/dev/null" || w == "-" {
			return true
		}
		w = strings.TrimSuffix(w, "-")
		if w == "" {
			return false
		}
		for _, c := range w {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	}
	return false
}

// plainBraceExpansion reports whether the ${ before rs[i] is closed by a }
// with no quotes, escapes, expansions or newlines before it.
func plainBraceExpansion(rs []rune, i int) bool {
	for ; i < len(rs); i++ {
		switch rs[i] {
		case '}':
			return true
		case '\'', '"', '\\', '`', '$', '\n':
			return false
		}
	}
	return false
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

func strictness(action string) int {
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

// Tools that always ask, whatever the preset.
var alwaysAskTools = map[string]bool{"bot_delete": true, "email_send": true, "email_reply": true}

// IsEmailTool reports whether a request sends an email (Acorn's email_send
// and email_reply). Those always ask unless a rule for the recipients
// allows them; "Always allow" makes a rule for exactly those recipients.
func IsEmailTool(server, tool string) bool {
	return (server == "" || server == "acorn") && (tool == "email_send" || tool == "email_reply")
}

// PresetAction is the built-in decision of a preset when no rule matches.
func PresetAction(preset string, req Request) string {
	readOnly := req.ReadOnly != nil && *req.ReadOnly
	destructive := req.Destructive != nil && *req.Destructive
	switch {
	case req.Kind == KindQuestion:
		return domain.ActionAsk
	case alwaysAskTools[req.Tool] && (req.Server == "" || req.Server == "acorn"):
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
	case "read", "search", "think":
		return domain.ActionAllow
	case "computer":
		// The user's own Mac: ask unless the user made a rule.
		return domain.ActionAsk
	case KindSecret:
		// A secret value leaves the vault: ask unless the user made a rule.
		return domain.ActionAsk
	}
	// careful does not trust readOnlyHint from a remote connection; Acorn's
	// own read-only tools stay allowed.
	if readOnly && !destructive && !(preset == domain.PresetCareful && req.Kind == "mcp") {
		return domain.ActionAllow
	}
	if preset == domain.PresetCareful {
		return domain.ActionAsk
	}
	// balanced
	if destructive || req.Kind == "delete" {
		return domain.ActionAsk
	}
	return domain.ActionAllow
}

// Risk estimates how risky a request is, for the approval card.
func Risk(req Request) string {
	readOnly := req.ReadOnly != nil && *req.ReadOnly
	destructive := req.Destructive != nil && *req.Destructive
	// Some connections mark every tool that is not read-only as destructive
	// (a browser's "navigate" and "click", for example). The card says "high
	// risk" for those only when the name says that something is removed.
	if destructive && req.Kind == "mcp" && req.Server != "" && req.Server != "acorn" && !removes(req.Tool) {
		return domain.RiskMedium
	}
	if IsEmailTool(req.Server, req.Tool) || req.Kind == KindMail && destructive { // the bin keeps it
		return domain.RiskMedium
	}
	switch {
	case destructive, req.Kind == "delete", alwaysAskTools[req.Tool],
		req.Tool == "computer_shell", req.Tool == "computer_applescript":
		return domain.RiskHigh
	case req.Kind == "execute", req.Kind == "edit", req.Kind == "move", req.Kind == "computer", req.Kind == KindSecret,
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
