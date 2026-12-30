package approvals

import (
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"acorn/internal/domain"
)

const (
	ChoiceExact  = "exact"
	ChoicePrefix = "prefix"
	ChoiceFolder = "folder"
	ChoiceSite   = "site"
	ChoiceTool   = "tool"
	ChoiceKind   = "kind"
)

type choice struct {
	domain.RuleChoice
	what     string
	standard bool
}

func requestOf(r domain.ApprovalRequest) Request {
	return Request{BotID: r.BotID, ThreadID: r.ThreadID, TurnID: r.TurnID, Kind: r.Kind, Server: r.Server, Tool: r.Tool, Title: r.Title,
		Class: r.Class, Input: r.Input, Preview: domain.Deref(r.Preview)}
}

func runsShell(req Request) bool {
	return req.Kind == KindExecute || req.Class.Effect == domain.RunsShell
}

func allChoices(r domain.ApprovalRequest) []choice {
	req := requestOf(r)
	subject := req.Preview
	exact := func(title, what string, m domain.RuleMatch) choice {
		m.Exact = true
		return choice{RuleChoice: domain.RuleChoice{ID: ChoiceExact, Title: title, Detail: domain.Truncate(m.Pattern, 300), Match: m}, what: what}
	}
	var out []choice
	switch {
	case noRules(r.Kind):
		return nil
	case r.Kind == KindSecret:
		names, command := SecretInput(r.Input)
		m := domain.RuleMatch{Kind: r.Kind, Server: r.Server, Tool: r.Tool, Pattern: SecretSubject(names, command)}
		title := "Only these secrets, for " + toolWords(r.Tool) + " in " + r.Server
		if command != "" {
			title = "Only these secrets, for this command"
		}
		if m.Pattern == "" {
			m.Pattern = r.Title
		}
		c := exact(title, m.Pattern, m)
		c.standard = true
		out = append(out, c)
	case r.Class.SendsEmail() && subject != "":
		c := exact("Emails to exactly these people", "email to "+subject,
			domain.RuleMatch{Kind: r.Kind, Server: r.Server, Tool: r.Tool, Pattern: subject})
		c.standard = true
		out = append(out, c)
	case runsShell(req):
		m := domain.RuleMatch{Kind: r.Kind}
		where := ""
		if r.Kind != KindExecute {
			m.Server, m.Tool, where = r.Server, r.Tool, " on your computer"
		}
		line := subject
		if line == "" {
			line = r.Title
		}
		em := m
		em.Pattern = line
		c := exact("Only this command", line, em)
		c.standard = true
		out = append(out, c)
		if p := commandPrefix(line); p != "" {
			pm := m
			pm.Pattern = p + " *"
			out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoicePrefix, Title: "Commands that start with “" + p + "”",
				Detail: "With any arguments" + where + ".", Match: pm}, what: p + " *"})
		}
		out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoiceKind, Title: "Any command" + where, Wide: true,
			Detail: "Every shell command, without asking.", Match: m}, what: "any command" + where})
	case IsFileKind(r.Kind) && subject != "":
		c := exact("Only this file", subject, domain.RuleMatch{Kind: r.Kind, Pattern: subject})
		dir, short, own := ownFolder(r.Kind, subject)
		if !own {
			dir, short = otherFolder(subject)
		}
		c.standard = !own || dir == ""
		out = append(out, c)
		if dir != "" {
			out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoiceFolder, Title: "Files in " + short,
				Detail: "Also files in the folders inside it.", Match: domain.RuleMatch{Kind: r.Kind, Pattern: dir + "/*"}},
				what: "files in " + short, standard: own})
		}
		if words := map[string]string{KindEdit: "Any file change", KindRead: "Reading any file"}[r.Kind]; words != "" {
			out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoiceKind, Title: words, Wide: true,
				Detail: "Every file the bot can reach.", Match: domain.RuleMatch{Kind: r.Kind}}, what: strings.ToLower(words)})
		}
	case r.Kind == KindFetch && subject != "":
		c := exact("Only this address", subject, domain.RuleMatch{Kind: r.Kind, Pattern: subject})
		c.standard = true
		out = append(out, c)
		if site := siteOf(subject); site != "" {
			out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoiceSite, Title: "Every page of " + strings.SplitN(site, "://", 2)[1],
				Match: domain.RuleMatch{Kind: r.Kind, Pattern: site + "/*"}}, what: site})
		}
		out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoiceKind, Title: "Any web address", Wide: true,
			Match: domain.RuleMatch{Kind: r.Kind}}, what: "any web address"})
	case req.own() && r.Kind == KindComputer && r.Tool == ToolComputerAct && subject != "":
		c := exact("Only exactly these steps", "exactly these steps: "+subject, domain.RuleMatch{Kind: r.Kind, Server: r.Server, Tool: r.Tool, Pattern: subject})
		c.standard = true
		out = append(out, c)
	case req.own() && r.Kind == KindComputer && r.Tool == ToolComputerLook && subject != "":
		m := domain.RuleMatch{Kind: r.Kind, Server: r.Server, Tool: r.Tool, Pattern: subject}
		c := exact("Only this: "+subject, subject, m)
		c.standard = true
		out = append(out, c)
		if l, err := ParseComputerLook(r.Input); err == nil && l.App != "" {
			m.Pattern = l.form() + "*"
			out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoiceTool, Title: "The same for every app", Wide: true, Match: m}, what: l.form() + "any app"})
		}
	case r.Tool != "":
		m := domain.RuleMatch{Kind: r.Kind, Server: r.Server, Tool: r.Tool, Exact: true}
		what := r.Tool
		if r.Server != "" {
			what = r.Server + " › " + r.Tool
		}
		script := r.Class.Effect == domain.RunsCode
		if subject != "" {
			em := m
			em.Pattern = subject
			title := "Only for “" + domain.Truncate(oneLine(subject), 60) + "”"
			if script {
				title = "Only this script"
			}
			c := exact(title, what+": "+oneLine(subject), em)
			c.standard = script
			if !script {
				c.Detail = "The rest of the input may differ."
			}
			out = append(out, c)
		}
		where := ""
		if !ownServer(r.Server) {
			where = " in " + r.Server
		}
		out = append(out, choice{RuleChoice: domain.RuleChoice{ID: ChoiceTool, Title: "“" + toolWords(r.Tool) + "”" + where + ", with any input",
			Wide: script || r.Class.Effect == domain.Deletes && r.Class.Asks == domain.Always, Match: m}, what: what, standard: !script || subject == ""})
	default:
		pattern := subject
		if pattern == "" {
			pattern = r.Title
		}
		c := exact("Only exactly this", pattern, domain.RuleMatch{Kind: r.Kind, Pattern: pattern})
		c.standard = true
		out = append(out, c)
	}
	return out
}

func everyChoices(r domain.ApprovalRequest) (out []choice) {
	req := requestOf(r)
	if r.Kind != KindComputer || !req.own() {
		return nil
	}
	every := func(id, tool, title, what string) {
		if !slices.ContainsFunc(out, func(c choice) bool { return c.Match.Tool == tool }) {
			out = append(out, choice{RuleChoice: domain.RuleChoice{ID: "every_" + id, Title: title, Wide: true,
				Match: domain.RuleMatch{Kind: r.Kind, Server: r.Server, Tool: tool, Exact: true}}, what: what})
		}
	}
	if a, err := ParseComputerAct(r.Input); r.Tool == ToolComputerAct && err == nil {
		for _, s := range a.Steps {
			every(s.Do, stepTools[s.Do].tool, "Every “"+s.Do+"” step, in any app", "every “"+s.Do+"” step")
		}
	}
	if l, err := ParseComputerLook(r.Input); r.Tool == ToolComputerLook && err == nil {
		for _, f := range l.forms() {
			words := map[string]string{"computer_ui_tree": "Reading the text of any app", "computer_window_screenshot": "Pictures of any window", "computer_screenshot": "Pictures of the whole screen"}[f.tool]
			every(strings.TrimPrefix(f.tool, "computer_"), f.tool, words, LowerFirst(words))
		}
	}
	return out
}

func denyChoices(r domain.ApprovalRequest) []choice {
	out, every := allChoices(r), everyChoices(r)
	if len(every) == 0 {
		return out
	}
	for i := range out {
		out[i].standard = false
	}
	if len(every) == 1 {
		every[0].standard = true
		return append(every, out...)
	}
	title := map[string]string{ToolComputerAct: "Any steps on the computer", ToolComputerLook: "Looking at the computer"}[r.Tool]
	all := choice{RuleChoice: domain.RuleChoice{ID: "every", Title: title, Wide: true, Match: domain.RuleMatch{Kind: r.Kind, Server: r.Server, Tool: r.Tool, Exact: true}},
		what: LowerFirst(title), standard: true}
	return append(append([]choice{all}, every...), out...)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

var wrapsCommands = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "ksh": true,
	"python": true, "python3": true, "node": true, "deno": true, "bun": true, "ruby": true, "perl": true, "php": true, "lua": true, "osascript": true,
	"env": true, "xargs": true, "sudo": true, "doas": true, "su": true, "eval": true, "exec": true, "command": true, "builtin": true, "source": true, ".": true,
	"ssh": true, "nice": true, "nohup": true, "setsid": true, "timeout": true, "time": true, "watch": true, "find": true, "awk": true, "gawk": true, "sed": true,
	"tmux": true, "screen": true, "npx": true, "uvx": true, "pnpx": true, "make": true, "acorn": true, "curl": true, "wget": true, "rm": true, "dd": true,
	"tar": true, "rsync": true, "scp": true, "sftp": true, "vi": true, "vim": true, "nvim": true, "emacs": true, "less": true, "man": true, "expect": true, "script": true,
	"strace": true, "gdb": true, "at": true, "crontab": true, "systemd-run": true, "flock": true, "parallel": true, "entr": true, "busybox": true, "chroot": true,
	"unshare": true, "bwrap": true, "stdbuf": true, "taskset": true, "ionice": true, "go": true, "cargo": true}

func commandPrefix(line string) string {
	shell := readShell(line)
	if shell.unsafe || len(shell.commands) != 1 || shell.parts[0] != strings.TrimSpace(line) {
		return ""
	}
	words := texts(shell.commands[0])
	if len(words) < 2 || !plainWord(words[0]) || strings.Contains(words[0], "=") {
		return ""
	}
	name := path.Base(words[0])
	if wrapsCommands[name] || wrapsCommands[strings.TrimRight(name, "0123456789.")] {
		return ""
	}
	if len(words) > 2 && plainWord(words[1]) && !strings.HasPrefix(words[1], "-") && !strings.ContainsAny(words[1], "/.") {
		if runsOthers[words[1]] {
			return ""
		}
		return words[0] + " " + words[1]
	}
	if hasSubcommands[name] {
		return ""
	}
	return words[0]
}

var hasSubcommands = map[string]bool{"git": true, "gh": true, "docker": true, "podman": true, "kubectl": true, "npm": true, "pnpm": true,
	"yarn": true, "cargo": true, "go": true, "uv": true, "pip": true, "brew": true, "apt": true, "apt-get": true, "systemctl": true,
	"aws": true, "gcloud": true, "az": true, "terraform": true, "helm": true}

var runsOthers = map[string]bool{"exec": true, "run": true, "x": true, "dlx": true, "eval": true}

func plainWord(w string) bool {
	return w != "" && !strings.ContainsAny(w, "*?'\"\\$`{}[]~!<>|&;()#")
}

func otherFolder(p string) (dir, short string) {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return "", ""
	}
	dir = filepath.Dir(p)
	if strings.Count(dir, "/") < 2 || strings.ContainsAny(dir, "*?") {
		return "", ""
	}
	return dir, dir
}

func siteOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.ContainsAny(u.Host, "*?") {
		return ""
	}
	site := u.Scheme + "://" + u.Host
	if !strings.HasPrefix(raw, site+"/") {
		return ""
	}
	return site
}

func (c choice) rule(botID *string, action domain.RuleAction, ends *domain.RuleEnds) domain.ApprovalRule {
	verb := map[domain.RuleAction]string{domain.ActionDeny: "Deny", domain.ActionAsk: "Ask"}[action]
	if verb == "" {
		verb = "Allow"
	}
	if ends == nil {
		verb = "Always " + strings.ToLower(verb)
	}
	return domain.ApprovalRule{ID: domain.NewID(), BotID: botID, Match: c.Match, Action: action, Ends: ends,
		Description: fmt.Sprintf("%s: %s", verb, domain.Truncate(oneLine(c.what), 80)), CreatedAt: domain.Now()}
}

func wins(rules []domain.ApprovalRule, rule domain.ApprovalRule, req Request) bool {
	all := append(append(make([]domain.ApprovalRule, 0, len(rules)+1), rules...), rule)
	best := bestRule(all, req)
	return best != nil && best.ID == rule.ID
}

func allowChoices(r domain.ApprovalRequest, rules []domain.ApprovalRule) ([]choice, string) {
	req := requestOf(r)
	var out []choice
	covers, hasStandard := false, false
	for _, c := range allChoices(r) {
		rule := c.rule(&r.BotID, domain.ActionAllow, nil)
		if !ruleMatches(rule, req) {
			if c.ID == ChoiceExact {
				break
			}
			continue
		}
		covers = true
		if !wins(rules, rule, req) {
			continue
		}
		c.AllBots = !inBotFolder(r) && wins(rules, c.rule(nil, domain.ActionAllow, nil), req)
		hasStandard = hasStandard || c.standard
		out = append(out, c)
	}
	switch {
	case len(out) > 0:
		if !hasStandard {
			out[0].standard = true
		}
		return out, ""
	case covers:
		return nil, "One of your rules says to ask for this. Change that rule if Acorn should stop asking."
	case runsShell(req):
		return nil, "No rule can cover this command: it runs other commands inside it or writes to a file, so the same words could do something else next time."
	}
	return nil, "No rule can cover this."
}

func inBotFolder(r domain.ApprovalRequest) bool {
	return IsFileKind(r.Kind) && botHomePath.MatchString(domain.Deref(r.Preview))
}

func exactMatches(r domain.ApprovalRule, req Request) bool {
	m := r.Match
	if (m.Kind != "" && m.Kind != req.Kind) || (m.Server != "" && m.Server != req.Server) || (m.Tool != "" && m.Tool != req.Tool && !namesMerged(r, req)) {
		return false
	}
	if m.Pattern == "" {
		return true
	}
	allow := r.Action == domain.ActionAllow
	subject := req.Preview
	if subject == "" {
		subject = req.Title
	}
	switch {
	case req.Kind == KindSecret:
		names, command := SecretInput(req.Input)
		if len(names) == 0 && allow {
			return false
		}
		return SecretSubject(names, command) == m.Pattern || (!allow && subject == m.Pattern)
	case runsShell(req):
		if !allow {
			return startsWhat(subject, func(c string) bool { return c == m.Pattern })
		}
		if subject != m.Pattern {
			return false
		}
		if shell := readShell(subject); shell.unsafe || len(shell.parts) == 0 {
			return false
		}
	}
	return subject == m.Pattern
}
