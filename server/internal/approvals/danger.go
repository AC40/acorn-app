package approvals

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"acorn/internal/domain"
)

const (
	dangerSends    = "sends"
	dangerSecret   = "secret"
	dangerDestroys = "destroys"
	dangerSetup    = "setup"
	dangerMemory   = "memory"
	dangerComputer = "computer"
	dangerMail     = "mail"
	dangerCode     = "code"
)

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

var effectDanger = map[domain.Effect]string{
	domain.Reads:     "",
	domain.Works:     "",
	domain.Remembers: dangerMemory,
	domain.Steers:    dangerSetup,
	domain.Sends:     dangerSends,
	domain.Moves:     dangerMail,
	domain.Hides:     dangerMail,
	domain.Controls:  dangerComputer,
	domain.RunsCode:  dangerComputer,
	domain.Deletes:   dangerDestroys,
}

func Danger(req Request, known func(address string) bool) string {
	req = asCommand(req)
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
		return dangerSends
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
		return dangerSecret
	case IsFileKind(req.Kind):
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

func steersAgents(p string) bool {
	p = "/" + strings.ToLower(strings.TrimSpace(p))
	switch path.Base(p) {
	case "claude.md", "agents.md", "gemini.md", ".mcp.json", ".bashrc", ".profile", ".bash_profile", ".zshrc", ".zprofile", ".gitconfig", ".npmrc", "authorized_keys", "crontab", ".gitattributes", ".gitmodules",
		"claude.local.md", "agents.override.md", ".claude.json", ".bash_aliases", ".bash_login", ".bash_logout", ".zshenv", ".zlogin", ".inputrc", ".envrc", ".vimrc", ".wgetrc", ".curlrc", ".pypirc", ".netrc", ".yarnrc", ".yarnrc.yml",
		".git", "head": // a folder with a file HEAD is a repository, and its config names programs
		return true
	}
	for _, dir := range []string{"/.claude/", "/.codex/", "/.gemini/", "/.ssh/", "/.git/", "/skills/", "/.config/", "/.local/", "/.cursor/",
		"/node_modules/", "/.venv/", "/venv/", "/site-packages/", "/.cargo/", "/.rustup/", "/.yarn/", "/.nvm/",
		"/.cache/", "/.next/", "/.turbo/", "/.gradle/", "/.m2/", "/.npm/", "/.bun/", "/.pnpm-store/", "/__pycache__/", "/.pytest_cache/", "/.mypy_cache/", "/.ruff_cache/"} {
		if strings.Contains(p, dir) {
			return true
		}
	}
	return false
}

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
		for _, a := range AddressesOf(req) {
			if d := urlDanger(a, known); d != "" {
				return d
			}
		}
		return ""
	case destructive:
		return dangerDestroys
	}
	return dangerSends
}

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

func onlyReads(ws []string) bool {
	return len(ws) > 0 && readVerbs[ws[0]] && !(readNouns[ws[0]] && slices.ContainsFunc(ws[1:], acts))
}
