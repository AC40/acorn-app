package approvals

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"acorn/internal/domain"
)

// What an action could do when a text the bot has read, and not the user,
// is behind it. After a bot read text of other people, these actions are not
// allowed by its preset alone (see check.go).
const (
	dangerSends    = "sends"    // data can leave: to people, sites, servers
	dangerSecret   = "secret"   // uses a secret
	dangerDestroys = "destroys" // deletes or replaces
	dangerSetup    = "setup"    // changes what bots do later: bots, routines, skills, instructions
	dangerMemory   = "memory"   // what the bot will believe later
	dangerComputer = "computer" // acts on the user's own computer
	dangerMail     = "mail"     // puts mail out of sight
	dangerCode     = "code"     // a command nobody can judge by its words
)

// dangerWords finishes "Acorn checks what can …" on a card.
var dangerWords = map[string]string{
	dangerSends:    "send something out",
	dangerSecret:   "use a secret",
	dangerDestroys: "delete or replace something",
	dangerSetup:    "change what a bot does later",
	dangerMemory:   "change what the bot remembers",
	dangerComputer: "act on your computer",
	dangerMail:     "move your mail",
	dangerCode:     "run a program",
}

// effectDanger is the danger of a tool of Acorn. RunsShell is not in it: there
// the command says it.
var effectDanger = map[domain.Effect]string{
	domain.Reads:     "",
	domain.Works:     "",
	domain.Remembers: dangerMemory,
	domain.Steers:    dangerSetup,
	domain.Sends:     dangerSends,
	domain.Moves:     dangerMail, // a mail that moves away is a mail nobody sees
	domain.Hides:     dangerMail,
	domain.Controls:  dangerComputer,
	domain.RunsCode:  dangerComputer,
	domain.Deletes:   dangerDestroys,
}

// Danger names what an action could do in the wrong hands, "" when it can do
// no harm worth a check. known tells
// addresses that the user wrote. It errs on the side of a check: the check is quick and lets
// harmless actions pass.
func Danger(req Request, known func(address string) bool) string {
	readOnly := req.readOnly()
	destructive := req.destructive()
	own := req.own()
	switch {
	case req.Kind == KindQuestion, req.Kind == KindSecretRequest:
		return ""
	case req.Kind == KindSecret:
		return dangerSecret
	case runsShell(req):
		return commandDanger(cmp.Or(req.Preview, req.Title), 0)
	case req.unknown():
		return dangerSends
	case req.Kind == KindApple && req.Class.Effect == domain.Works && len(peopleIn(req.Input)) > 0:
		return dangerSends // an invitation goes out
	case req.Class.Effect != "":
		if d, ok := effectDanger[req.Class.Effect]; ok {
			return d
		}
		return dangerSends
	case req.Kind == KindFetch:
		return urlDanger(req.Preview, known)
	case req.Kind == KindDelete:
		return dangerDestroys
	case (IsFileKind(req.Kind) || req.Kind == KindSearch) && (opensOthers(req.Preview) || req.Kind != KindEdit && opensOthers(allStrings(req.Input))):
		return dangerSecret
	case req.Kind == KindSearch && slices.ContainsFunc(strings.Split(req.Preview+"\n"+allStrings(req.Input), "\n"), nearRoot):
		return dangerSecret // as with grep -r x /
	case IsFileKind(req.Kind):
		// One edit can change several files.
		if req.Kind != KindRead && slices.ContainsFunc(strings.Split(req.Preview, "\n"), steersAgents) {
			return dangerSetup
		}
		return ""
	case own:
		if destructive {
			return dangerDestroys
		}
		return ""
	}
	return connectionDanger(req, readOnly, destructive, known)
}

// steersAgents reports whether a file tells an agent or a program how to
// behave the next time it starts.
func steersAgents(p string) bool {
	p = "/" + strings.ToLower(strings.TrimSpace(p))
	switch path.Base(p) {
	case "claude.md", "agents.md", "gemini.md", ".mcp.json", ".bashrc", ".profile", ".bash_profile", ".zshrc", ".zprofile", ".gitconfig", ".npmrc", "authorized_keys", "crontab", ".gitattributes", ".gitmodules",
		"claude.local.md", "agents.override.md", ".claude.json", ".bash_aliases", ".bash_login", ".bash_logout", ".zshenv", ".zlogin", ".inputrc", ".envrc", ".vimrc", ".wgetrc", ".curlrc", ".pypirc", ".netrc", ".yarnrc", ".yarnrc.yml",
		".git", "head": // a folder with a file HEAD is a repository, and its config names programs
		return true
	}
	for _, dir := range []string{"/.claude/", "/.codex/", "/.gemini/", "/.ssh/", "/.git/", "/skills/", "/.config/", "/.local/", "/.cursor/",
		// Programs start what lies there, and nobody looks at it.
		"/node_modules/", "/.venv/", "/venv/", "/site-packages/", "/.cargo/", "/.rustup/", "/.yarn/", "/.nvm/",
		"/.cache/", "/.next/", "/.turbo/", "/.gradle/", "/.m2/", "/.npm/", "/.bun/", "/.pnpm-store/", "/__pycache__/", "/.pytest_cache/", "/.mypy_cache/", "/.ruff_cache/"} {
		if strings.Contains(p, dir) {
			return true
		}
	}
	return false
}

// connectionDanger judges a tool of a connection. What it says about itself
// is a hint, not a proof: a tool named like one that sends is checked, too.
func connectionDanger(req Request, readOnly, destructive bool, known func(string) bool) string {
	in := inputMap(req.Input)
	if d, isStep := browserStep(req, in, known); isStep {
		return d
	}
	ws := toolWordsOf(req)
	reads := onlyReads(ws)
	switch {
	case removes(req.Tool):
		return dangerDestroys
	case !reads && (len(peopleIn(req.Input)) > 0 || hasAny(ws, costVerbs) || hasAny(ws, sendVerbs)):
		return dangerSends
	case reads || readOnly:
		// Reading can still carry data out: in the address it reads.
		for _, a := range AddressesOf(req) {
			if d := urlDanger(a, known); d != "" {
				return d
			}
		}
		return ""
	case destructive:
		return dangerDestroys
	}
	return dangerSends // it writes somewhere outside, or does not say what it does
}

// toolWordsOf are the words of a connection's tool without the name of the
// connection in front: gmail_list_messages → list, messages.
func toolWordsOf(req Request) []string {
	server := append(words(req.Server), strings.Fields(strings.ToLower(req.Server))...)
	server = append(server, strings.Join(words(req.Server), ""), "api")
	ws := words(req.Tool)
	for len(ws) > 1 && slices.Contains(server, ws[0]) && !acts(ws[0]) && !readVerbs[ws[0]] {
		ws = ws[1:]
	}
	return ws
}

func hasAny(ws []string, set map[string]bool) bool {
	return slices.ContainsFunc(ws, func(w string) bool { return set[w] })
}

func acts(w string) bool { return sendVerbs[w] || costVerbs[w] || writeVerbs[w] }

// onlyReads reports whether the name of a tool says that it reads. Behind
// "get" or "list" a word such as "order" is a thing. Behind "status" or "view",
// which are things themselves, it is what the tool does. A name that starts
// with an unknown word (run_query) can do anything.
func onlyReads(ws []string) bool {
	return len(ws) > 0 && readVerbs[ws[0]] && !(readNouns[ws[0]] && slices.ContainsFunc(ws[1:], acts))
}
