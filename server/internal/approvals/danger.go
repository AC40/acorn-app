package approvals

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
)

// What an action could do when a text the bot has read, and not the user,
// is behind it. After a bot read text of other people, these actions are not
// allowed by its preset alone (see review.go).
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

var setupTools = map[string]bool{
	"bot_create": true, "bot_update": true, "bot_delete": true, "group_create": true, "group_update": true,
	"routine_create": true, "routine_update": true, "routine_delete": true, "skill_create": true,
}

// lookTools on the user's computer only look.
var lookTools = map[string]bool{"computer_screenshot": true, "computer_window_screenshot": true, "computer_ui_tree": true, "computer_scroll": true,
	"computer_read_file": true, "computer_devices": true, "computer_windows": true}

// Danger names what an action could do in the wrong hands, "" when it can do
// no harm worth a check. known tells
// addresses that the user wrote. It errs on the side of a check: the check is quick and lets
// harmless actions pass.
func Danger(req Request, known func(address string) bool) string {
	readOnly := req.ReadOnly != nil && *req.ReadOnly
	destructive := req.Destructive != nil && *req.Destructive
	own := req.Server == "" || req.Server == "acorn"
	switch {
	case req.Kind == KindQuestion, req.Kind == KindSecretRequest:
		return ""
	case req.Kind == KindSecret:
		return dangerSecret
	case own && (req.Tool == "memory_save" || req.Tool == "memory_update"):
		return dangerMemory
	case own && setupTools[req.Tool]:
		return dangerSetup
	case IsEmailTool(req.Server, req.Tool):
		return dangerSends
	case req.Kind == KindMail:
		switch {
		case SendsText(req.Kind, req.Tool):
			return dangerSends
		case destructive, req.Tool == "mailbox_move":
			return dangerMail // a mail that moves away is a mail nobody sees
		}
		return ""
	case req.Kind == KindApple:
		switch {
		case SendsText(req.Kind, req.Tool):
			return dangerSends
		case destructive, NeedsPerson(req.Kind, req.Tool):
			return dangerDestroys
		case len(peopleIn(req.Input)) > 0 && !readOnly:
			return dangerSends // an invitation goes out
		}
		return ""
	case runsShell(req):
		return commandDanger(orElse(req.Preview, req.Title), known, 0)
	case req.Kind == "computer":
		if lookTools[req.Tool] {
			return ""
		}
		return dangerComputer
	case req.Kind == "fetch":
		return urlDanger(req.Preview, known)
	case req.Kind == "delete":
		return dangerDestroys
	case (IsFileKind(req.Kind) || req.Kind == "search") && (opensOthers(req.Preview) || req.Kind != "edit" && opensOthers(allStrings(req.Input))):
		return dangerSecret
	case req.Kind == "search" && slices.ContainsFunc(strings.Split(req.Preview+"\n"+allStrings(req.Input), "\n"), nearRoot):
		return dangerSecret // as with grep -r x /
	case IsFileKind(req.Kind):
		// One edit can change several files.
		if req.Kind != "read" && slices.ContainsFunc(strings.Split(req.Preview, "\n"), steersAgents) {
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

// --- addresses ---

var longToken = regexp.MustCompile(`[A-Za-z0-9+=_-]{24,}`)

// urlDanger: an address can carry data out. A plain address of a page is
// fine; one with a query, a long code in it, a sign-in or a bare number as
// its host is checked, unless the user wrote this very address.
func urlDanger(raw string, known func(string) bool) string {
	addr, is := webAddress(raw, true)
	if !is {
		return "" // a search, or a tool that does not say where it goes
	}
	raw = addr
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return dangerSends // nobody here knows where it goes
	}
	host := strings.ToLower(u.Hostname())
	if known != nil && known(raw) {
		return ""
	}
	switch {
	case u.User != nil, len(raw) > 200, isAddress(host), strings.Count(host, ".") > 4:
		return dangerSends
	case u.RawQuery != "" && len(u.RawQuery) > 40, carriesCode(u):
		return dangerSends
	}
	return ""
}

var (
	webScheme  = regexp.MustCompile(`(?i)^(https?):[/\\]*`)
	otherPlace = regexp.MustCompile(`(?i)^(ftps?|wss?|gopher|javascript|data|view-source|blob|filesystem|sftp|dict|ldaps?|tftp|smb):`)
	bareHost   = regexp.MustCompile(`(?i)^(\[[0-9a-f:.]+\]|[\p{L}\p{N}_-]+(\.[\p{L}\p{N}_-]+)*\.([\p{L}][\p{L}\p{N}-]+|[0-9]+)\.?)(:[0-9]+)?([/\\?#].*)?$`)
)

// webAddress reads an address as browsers do: "HTTPS:evil.example\a" opens
// https://evil.example/a. bare also takes one that starts with the host. It
// returns the usual spelling, or the text itself when it is an address of
// another kind.
func webAddress(raw string, bare bool) (addr string, is bool) {
	raw = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' }))
	slashes := func(s string) string {
		end := strings.IndexAny(s, "?#")
		if end < 0 {
			end = len(s)
		}
		return strings.ReplaceAll(s[:end], `\`, "/") + s[end:]
	}
	if m := webScheme.FindStringSubmatch(raw); m != nil {
		return strings.ToLower(m[1]) + "://" + slashes(raw[len(m[0]):]), true
	}
	if strings.HasPrefix(slashes(raw), "//") {
		return "https://" + strings.TrimLeft(slashes(raw), "/"), true
	}
	if otherPlace.MatchString(raw) {
		return raw, true
	}
	if bare && bareHost.MatchString(raw) {
		return "https://" + slashes(raw), true
	}
	return "", false
}

// addressKeys are fields that hold an address also when it has no https://.
var addressKeys = regexp.MustCompile(`(?i)(ur[il]s?|href|links?|address(es)?|page|site|website|host|domain|endpoint|target)$`)

// AddressesOf are the pages an action opens, in the usual spelling. Of a
// connection nobody knows which field it opens.
func AddressesOf(req Request) []string {
	var out []string
	add := func(raw string, bare bool) {
		put := func(a string) {
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
		if a, is := webAddress(raw, bare); is {
			if m := bareHost.FindStringSubmatch(raw); m == nil || m[5] != "" || req.Kind == "fetch" || !fileEnd(m[1]) {
				put(a)
			}
			return
		}
		for _, l := range insideText.FindAllString(raw, 20) {
			if a, is := webAddress(strings.TrimRight(l, ".,;:!?)"), false); is {
				put(a)
			}
		}
	}
	if req.Kind == "fetch" {
		add(req.Preview, true)
	} else if req.Server == "" || req.Server == "acorn" {
		return nil
	}
	var in any
	_ = json.Unmarshal(req.Input, &in)
	var walk func(v any, key string)
	walk = func(v any, key string) {
		switch v := v.(type) {
		case string:
			add(v, addressKeys.MatchString(key))
		case []any:
			for _, x := range v {
				walk(x, key)
			}
		case map[string]any:
			for k, x := range v {
				walk(x, k)
			}
		}
	}
	walk(in, "")
	return out
}

var insideText = regexp.MustCompile(`(?i)https?:[/\\]+[^\s"'<>]+`)

// fileEnd: "offer.md" and "invoice.zip" are files for people, and hosts for a
// browser.
func fileEnd(name string) bool {
	return fileEnds[strings.ToLower(name[strings.LastIndex(name, ".")+1:])]
}

var fileEnds = map[string]bool{"zip": true, "md": true, "mov": true, "sh": true, "py": true, "pl": true, "rs": true, "ps": true, "so": true, "cc": true, "java": true, "doc": true, "pub": true, "bz": true, "gz": true, "ml": true, "mk": true, "mp": true, "ms": true, "tf": true, "st": true, "ts": true, "js": true}

// allStrings joins the texts of an input.
func allStrings(raw json.RawMessage) string {
	var b strings.Builder
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	for {
		t, err := dec.Token()
		if err != nil {
			return b.String()
		}
		if s, ok := t.(string); ok {
			b.WriteString(s + "\n")
		}
	}
}

// carriesCode finds a part that looks like encoded data and not like words.
func carriesCode(u *url.URL) bool {
	for _, tok := range longToken.FindAllString(u.Host+"/"+u.EscapedPath()+"?"+u.RawQuery+"#"+u.Fragment, -1) {
		if looksEncoded(tok) {
			return true
		}
	}
	return false
}

// looksEncoded tells a key or encoded text from words with dashes: few
// separators, and digits mixed with letters or both cases mixed.
func looksEncoded(tok string) bool {
	var digits, upper, lower, seps, switches int
	last := ' '
	for _, r := range tok {
		kind := 'x'
		switch {
		case r >= '0' && r <= '9':
			digits++
			kind = 'd'
		case r >= 'A' && r <= 'Z':
			upper++
			kind = 'u'
		case r >= 'a' && r <= 'z':
			lower++
			kind = 'l'
		default:
			seps++
			kind = 's'
		}
		if kind != last && kind != 's' {
			switches++
		}
		last = kind
	}
	if seps*8 > len(tok) { // a slug: a-title-like-this
		return false
	}
	return (digits > 3 && digits < len(tok) && switches > 6) || (upper > 3 && lower > 3 && switches > 6)
}

func isAddress(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.Contains(host, ":") {
		return true
	}
	return strings.Trim(host, "0123456789.") == ""
}

// --- commands ---

// harmless are programs that only read or only touch the bot's own folder
// and cannot start others or reach the network.
var harmless = map[string]bool{"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "sort": true, "uniq": true, "cut": true, "tr": true,
	"grep": true, "egrep": true, "fgrep": true, "rg": true, "find": true, "fd": true, "tree": true, "stat": true, "file": true, "du": true, "df": true,
	"pwd": true, "cd": true, "echo": true, "printf": true, "date": true, "cal": true, "true": true, "false": true, "test": true, "[": true,
	"basename": true, "dirname": true, "realpath": true, "readlink": true, "which": true, "type": true, "whoami": true, "id": true, "uname": true, "hostname": true,
	"jq": true, "yq": true, "diff": true, "cmp": true, "comm": true, "paste": true, "column": true, "nl": true, "tac": true, "rev": true, "fold": true, "fmt": true,
	"md5sum": true, "sha256sum": true, "sha1sum": true, "cksum": true, "xxd": true, "od": true, "strings": true, "seq": true, "sleep": true, "ps": true, "uptime": true, "free": true,
	"mkdir": true, "touch": true, "pdftotext": true, "pdfinfo": true, "bc": true, "expr": true, "set": true, "less": true, "more": true, "zcat": true, "nproc": true, "command": true}

var harmlessGit = map[string]bool{"status": true, "log": true, "diff": true, "show": true, "branch": true, "blame": true, "rev-parse": true, "ls-files": true, "describe": true, "shortlog": true, "add": true, "commit": true, "remote": true, "grep": true, "tag": true, "stash": true}

// bashSocket: a redirection from or to such a path is a connection.
var bashSocket = regexp.MustCompile(`/dev/(tcp|udp)\b`)

// otherProcess: there stand the environment and the open files of other
// programs, with the tokens of other sessions.
// (In the sandbox a bot sees only its own processes. On a server without one,
// these lists are all there is.)
var otherProcess = regexp.MustCompile(`/proc(/|\b)|/dev/fd|\benviron\b|\benv[a-z]*[*?\[{]`)

// machineFacts are the files there that say something about the computer only.
var machineFacts = regexp.MustCompile(`(^|\s)/proc/(cpuinfo|meminfo|loadavg|uptime|version|stat)($|[\s;|&)])`)

// rootGlob: a path whose first folder is only known when the shell runs
// (/pro?/1/environ), or a pattern that fits "proc" further on.
var rootGlob = regexp.MustCompile(`(^|[\s<>=])/+[^/\s]*[*?\[{$]`)

// upGlob: a pattern behind steps up can reach any folder.
var upGlob = regexp.MustCompile(`\.\./([^\s]*/)?[^\s/]*[*?\[{][^\s]*/`)

var manySlashes = regexp.MustCompile(`/{2,}`)

// lastWord: $_ is the last word of the line before.
var lastWord = regexp.MustCompile(`\$(_\b|\{_\})`)

var noQuotes = strings.NewReplacer(`"`, "", `'`, "", `\`, "")

// opensOthers reports whether a command or a path can lead to what belongs
// to another program.
func opensOthers(line string) bool {
	line = manySlashes.ReplaceAllString(noQuotes.Replace(line), "/")
	for machineFacts.MatchString(line) {
		line = machineFacts.ReplaceAllString(line, " $3")
	}
	return otherProcess.MatchString(line)
}

func commandDanger(line string, known func(string) bool, depth int) string {
	parts, unsafe := SplitCommand(line)
	worst := ""
	raise := func(d string) {
		rank := map[string]int{"": 0, dangerCode: 1, dangerSetup: 2, dangerDestroys: 3, dangerSends: 4, dangerSecret: 5}
		if rank[d] > rank[worst] {
			worst = d
		}
	}
	if unsafe {
		raise(dangerCode)
	}
	commandWarnings(line, func(kind, _ string) {
		switch kind {
		case domain.WarnIrreversible:
			raise(dangerDestroys)
		case domain.WarnAdmin:
			raise(dangerCode)
		default:
			raise(dangerSends)
		}
	})
	if opensOthers(line) {
		raise(dangerSecret)
	}
	if oddSigns(line) || lastWord.MatchString(line) || rootGlob.MatchString(noQuotes.Replace(line)) || upGlob.MatchString(noQuotes.Replace(line)) {
		raise(dangerCode)
	}
	if bashSocket.MatchString(noQuotes.Replace(line)) {
		raise(dangerSends)
	}
	up, cdFrom := 0, "" // steps that cd goes up in all, and "/" when it went to a full path
	for _, part := range parts {
		w, plain := withoutSettings(shellWords(part))
		if !plain {
			raise(dangerCode) // sets a variable (PATH, LD_PRELOAD, …) for what follows
		}
		if len(w) == 0 {
			continue
		}
		name := programName(w[0])
		if name == "cd" && len(w) > 1 {
			if up += strings.Count(w[1].text, ".."); up > 2 || up > 0 && strings.HasPrefix(w[1].text+cdFrom, "/") {
				raise(dangerCode) // near the root of the disk, "p*c" is /proc
			}
			if strings.HasPrefix(w[1].text, "/") {
				cdFrom = "/"
			}
		}
		if script, ok := shellScript(name, w[1:]); ok && depth < 3 {
			raise(commandDanger(script, known, depth+1))
			continue
		}
		if aVersion[name] && len(w) == 2 && (w[1].text == "--version" || w[1].text == "-V" && strings.HasPrefix(name, "python") || w[1].text == "-v" && name == "node") {
			continue
		}
		if name == "find" && slices.ContainsFunc(w[1:], func(x shellWord) bool { return x.text == "-delete" }) {
			raise(dangerDestroys)
		}
		if !harmless[name] && name != "sed" && name != "git" || !staysHarmless(name, w[1:]) {
			raise(dangerCode)
		}
	}
	return worst
}

// --- connections ---

// Words in the name of a button that make a click more than a click.
var weightyClick = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(send|submit|pay|buy|order|purchase|checkout|delete|remove|publish|post|share|invite|confirm|accept|agree|authori[sz]e|allow|grant|transfer|sign ?up|subscribe|install|download|upload|save|apply|merge|deploy|senden|absenden|kaufen|bezahlen|bestellen|löschen|entfernen|veröffentlichen|teilen|einladen|bestätigen|zustimmen|akzeptieren|überweisen|speichern|abschicken|kündigen|kuendigen|buchen|abbestellen|abmelden|unsubscribe|book|empty|reset|cancel|disable|enable|log ?out|sign ?out|leeren|zurücksetzen|stornieren)(?:[^\p{L}]|$)`)

// connectionDanger judges a tool of a connection. What it says about itself
// is a hint, not a proof: a tool named like one that sends is checked, too.
func connectionDanger(req Request, readOnly, destructive bool, known func(string) bool) string {
	in := inputMap(req.Input)
	if d, isStep := browserStep(req, in, known); isStep {
		return d
	}
	ws := words(req.Tool)
	reads := len(ws) > 0 && (readVerbs[ws[0]] || (len(ws) > 1 && readVerbs[ws[1]]))
	has := func(set map[string]bool) bool {
		for _, w := range ws {
			if set[w] {
				return true
			}
		}
		return false
	}
	switch {
	case removes(req.Tool):
		return dangerDestroys
	case len(peopleIn(req.Input)) > 0 && !reads, has(costVerbs) && !reads, has(sendVerbs) && !reads:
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
	case "click":
		return dangerSends, true // see plainClick
	case "press_key":
		if movesOnly[strings.ToLower(text("key"))] {
			return "", true
		}
		return dangerSends, true // a page can read each letter, and Enter sends
	case "type":
		return dangerSends, true // a page can read what is typed before anybody submits it
	}
	return dangerSends, true // fill_form, file_upload, evaluate, run_code, …; a page also sees hover and resize
}

// makesThings are harmless programs that still write something.
var makesThings = map[string]bool{"mkdir": true, "touch": true, "tee": true, "pdftotext": true}

// OnlyReads reports whether a shell line can do nothing but look: every part
// of it is a program known to read, and nothing is written, sent or run.
func OnlyReads(line string) bool {
	if strings.TrimSpace(line) == "" || commandDanger(line, nil, 0) != "" {
		return false
	}
	parts, unsafe := SplitCommand(line)
	if unsafe {
		return false
	}
	for _, part := range parts {
		w, _ := withoutSettings(shellWords(part))
		if len(w) == 0 {
			continue
		}
		name := programName(w[0])
		if script, ok := shellScript(name, w[1:]); ok {
			if !OnlyReads(script) {
				return false
			}
			continue
		}
		if makesThings[name] || !harmless[name] && name != "sed" && name != "git" {
			return false
		}
		if name == "git" {
			if a := gitArgs(w[1:]); len(a) == 0 || a[0].text == "add" || a[0].text == "commit" || a[0].text == "branch" && len(a) > 1 {
				return false
			}
		}
	}
	return true
}

// OnlyLooks reports whether a program by itself starts nothing and opens only
// the files that it is given.
func OnlyLooks(name string) bool { return harmless[name] || name == "sed" }

// OpensShell reports whether a line starts a shell or an interpreter that
// waits for input: what is typed into it later could not be checked.
func OpensShell(line string) bool {
	parts, _ := SplitCommand(line)
	if len(parts) != 1 {
		return false
	}
	w := strings.Fields(parts[0])
	if len(w) == 0 {
		return false
	}
	switch path.Base(w[0]) {
	case "sh", "bash", "zsh", "dash", "fish", "ksh", "python", "python3", "node", "ruby", "perl", "php", "irb", "ipython":
		for _, a := range w[1:] {
			if !strings.HasPrefix(a, "-") || strings.HasPrefix(a, "-c") || strings.HasPrefix(a, "-e") || strings.HasPrefix(a, "-p") || a == "--version" || a == "-V" || a == "--help" || strings.HasSuffix(a, "c") && !strings.HasPrefix(a, "--") {
				return false
			}
		}
		return true
	}
	return false
}
