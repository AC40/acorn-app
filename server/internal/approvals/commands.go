package approvals

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
)

// What the commands of a line do: what they start, what a deny rule finds in
// them, whether they are harmless, and what a card warns of.

// wordsBefore stand in front of a command and change nothing about it.
var wordsBefore = map[string]bool{"if": true, "then": true, "elif": true, "else": true, "do": true, "while": true, "until": true,
	"!": true, "{": true, "time": true, "coproc": true, "": true}

// starters are programs that start the command behind them, with those of
// their options that take the next word along.
var starters = map[string][]string{
	"sudo": {"-u", "-g", "-h", "-p", "-C", "-D", "-R", "-T", "-U", "-r", "-t"}, "doas": {"-u", "-C"},
	"env": {"-u", "-C", "-S"}, "nohup": nil, "command": nil, "exec": {"-a"}, "builtin": nil, "setsid": nil,
	"nice": {"-n"}, "ionice": {"-c", "-n", "-p"}, "time": {"-f", "-o"}, "timeout": {"-s", "-k"}, "stdbuf": {"-i", "-o", "-e"},
	"xargs": {"-n", "-I", "-P", "-L", "-d", "-a", "-s", "-E"}, "watch": {"-n"}, "caffeinate": {"-t", "-w"},
}

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\[[^\]]*\])?\+?=`)

// maxDepth bounds commands inside commands.
const maxDepth = 4

// eachCommand shows visit every command that a line starts, as words without
// quotes: "sudo -u x git push" as it is, and then "git push"; also those behind
// a shell word or an assignment, in "bash -c '…'", in eval and in $(…).
func eachCommand(line string, visit func(words []string)) { eachCommandIn(line, 0, visit) }

func eachCommandIn(line string, depth int, visit func(words []string)) {
	if depth > maxDepth {
		return
	}
	for _, in := range substitutions(line) {
		eachCommandIn(in, depth+1, visit)
	}
	for _, c := range readShell(line).commands {
		for words := texts(c); len(words) > 0; {
			visit(words)
			name := path.Base(words[0])
			if shells[name] || name == "fish" {
				if script, ok := scriptBehind(words[1:]); ok {
					eachCommandIn(script, depth+1, visit)
				}
				break
			}
			if name == "eval" {
				eachCommandIn(strings.Join(words[1:], " "), depth+1, visit)
				break
			}
			if wordsBefore[words[0]] || assignment.MatchString(words[0]) {
				words = words[1:]
				continue
			}
			valued, ok := starters[name]
			if !ok || name == "command" && len(words) > 1 && (words[1] == "-v" || words[1] == "-V") {
				break // command -v only says where a program is
			}
			words = afterOptions(words[1:], valued)
			if name == "timeout" && len(words) > 0 {
				words = words[1:] // the time
			}
		}
	}
}

// afterOptions skips the options of a program.
func afterOptions(words, valued []string) []string {
	for len(words) > 0 && strings.HasPrefix(words[0], "-") {
		w := words[0]
		words = words[1:]
		if w == "--" {
			break
		}
		if slices.Contains(valued, w) && len(words) > 0 {
			words = words[1:]
		}
	}
	return words
}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "ash": true}

// scriptBehind is the text behind -c, in any of its spellings: shellScript knows
// only the ones that are surely harmless.
func scriptBehind(args []string) (string, bool) {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "+") {
			return "", false // a file
		}
		if !strings.HasPrefix(a, "--") && strings.Contains(a, "c") && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

// shellScript is the script in `sh -c "…"`: only for exactly this form, and
// only when the shell in front of it changes nothing in the script.
func shellScript(name string, args []shellWord) (string, bool) {
	if !shells[name] || len(args) != 2 || args[0].text != "-c" && args[0].text != "-lc" {
		return "", false
	}
	s := args[1]
	return s.text, !s.complex && !s.splits && !s.glob && !s.holds && strings.TrimSpace(s.text) != ""
}

// substitutions are the commands inside $(…), <(…), >(…) and backticks, also in
// double quotes. In single quotes they are only text.
func substitutions(line string) []string {
	var out []string
	rs := []rune(line)
	single, double := false, false
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; {
		case single:
			single = c != '\''
		case c == '\\':
			i++
		case c == '\'' && !double:
			single = true
		case c == '"':
			double = !double
		case c == '`':
			end := i + 1
			for end < len(rs) && rs[end] != '`' {
				end++
			}
			out = append(out, string(rs[i+1:end]))
			i = end
		case (c == '$' || !double && (c == '<' || c == '>')) && i+1 < len(rs) && rs[i+1] == '(':
			depth, end := 1, i+2
			for ; end < len(rs) && depth > 0; end++ {
				switch rs[end] {
				case '(':
					depth++
				case ')':
					depth--
				}
			}
			stop := end
			if depth == 0 {
				stop--
			}
			out = append(out, string(rs[i+2:stop]))
			i = end - 1
		}
	}
	return out
}

// startsWhat reports whether a line is, or starts, what a deny or an ask rule
// means. An allow rule never looks here: it stays with the exact words.
func startsWhat(line string, is func(command string) bool) bool {
	if is(line) || slices.ContainsFunc(readShell(line).parts, is) {
		return true
	}
	found := false
	eachCommand(line, func(words []string) {
		base := append([]string{path.Base(words[0])}, words[1:]...)
		found = found || is(strings.Join(words, " ")) || is(strings.Join(base, " "))
	})
	return found
}

// CommandWords splits a shell line into its commands and these into words,
// without quotes, also those of `sh -c "…"`.
func CommandWords(line string) [][]string { return commandWords(line, 0) }

func commandWords(line string, depth int) (out [][]string) {
	for _, words := range readShell(line).commands {
		if rest, ok := withoutSettings(words); ok {
			words = rest
		}
		if len(words) == 0 {
			continue
		}
		if script, ok := shellScript(path.Base(words[0].text), words[1:]); ok && depth < maxDepth {
			out = append(out, commandWords(script, depth+1)...)
			continue
		}
		out = append(out, texts(words))
	}
	return out
}

// interpreters read commands from the keyboard when they get no file.
var interpreters = map[string]bool{"fish": true, "python": true, "python3": true, "node": true, "ruby": true, "perl": true, "php": true, "irb": true, "ipython": true}

// OpensShell reports whether a line starts a shell or an interpreter that
// waits for input: what is typed into it later could not be checked.
func OpensShell(line string) bool {
	if l := readShell(line); len(l.parts) != 1 || strings.Contains(l.parts[0], "<") {
		return false
	}
	opens := false
	eachCommand(line, func(words []string) {
		name := path.Base(words[0])
		opens = opens || (shells[name] || interpreters[name]) && !slices.ContainsFunc(words[1:], func(a string) bool {
			return !strings.HasPrefix(a, "-") || strings.HasPrefix(a, "-c") || strings.HasPrefix(a, "-e") || strings.HasPrefix(a, "-p") || a == "--version" || a == "-V" || a == "--help" || strings.HasSuffix(a, "c") && !strings.HasPrefix(a, "--")
		})
	})
	return opens
}

// --- harm ---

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

var dangerRank = map[string]int{"": 0, dangerCode: 1, dangerSetup: 2, dangerDestroys: 3, dangerSends: 4, dangerSecret: 5}

func commandDanger(line string, depth int) string {
	worst := ""
	raise := func(d string) {
		if dangerRank[d] > dangerRank[worst] {
			worst = d
		}
	}
	shell := readShell(line)
	if shell.unsafe {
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
	if plain := noQuotes.Replace(line); lastWord.MatchString(line) || rootGlob.MatchString(plain) || upGlob.MatchString(plain) {
		raise(dangerCode)
	}
	if bashSocket.MatchString(noQuotes.Replace(line)) {
		raise(dangerSends)
	}
	up, cdFrom := 0, "" // steps that cd goes up in all, and "/" when it went to a full path
	for _, words := range shell.commands {
		w, plain := withoutSettings(words)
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
		if script, ok := shellScript(name, w[1:]); ok && depth < maxDepth {
			raise(commandDanger(script, depth+1))
			continue
		}
		if aVersion[name] && len(w) == 2 && (w[1].text == "--version" || w[1].text == "-V" && strings.HasPrefix(name, "python") || w[1].text == "-v" && name == "node") {
			continue
		}
		if stays := programs[name]; stays == nil || !stays(w[1:]) {
			raise(dangerCode)
		}
	}
	return worst
}

// withoutSettings leaves out the settings in front of a command. ok is false when
// one of them can change what the command does.
func withoutSettings(w []shellWord) (rest []shellWord, ok bool) {
	ok = true
	for len(w) > 0 && strings.Contains(w[0].text, "=") && !strings.HasPrefix(w[0].text, "=") {
		ok = ok && aSetting.MatchString(w[0].text) && !w[0].complex && !w[0].splits && !w[0].glob && !w[0].holds
		w = w[1:]
	}
	return w, ok
}

// makesThings are harmless programs that still write something.
var makesThings = map[string]bool{"mkdir": true, "touch": true, "pdftotext": true}

// OnlyReads reports whether a shell line can do nothing but look: every part
// of it is a program known to read, and nothing is written, sent or run.
func OnlyReads(line string) bool {
	return strings.TrimSpace(line) != "" && commandDanger(line, 0) == "" && !slices.ContainsFunc(CommandWords(line), func(w []string) bool {
		name := path.Base(w[0])
		if name == "git" {
			a := afterOptions(w[1:], beforeSubcommand["git"])
			return len(a) == 0 || a[0] == "add" || a[0] == "commit" || a[0] == "branch" && len(a) > 1
		}
		return makesThings[name] || programs[name] == nil
	})
}

// --- warnings ---

// beforeSubcommand are the options that take the next word along and stand in
// front of the subcommand: git -C repo push.
var beforeSubcommand = map[string][]string{
	"git": {"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env"},
	"npm": {"--prefix", "-w", "--workspace", "--registry", "--userconfig"}, "pnpm": {"-C", "--dir", "-F", "--filter"}, "yarn": {"--cwd"},
	"cargo":  {"-C", "--config", "--color", "-Z"},
	"docker": {"-H", "--host", "-c", "--context", "--config", "-l", "--log-level"}, "podman": {"-c", "--connection", "--url", "--log-level"},
}

// cloudClients act on a server, and name what they do there somewhere among
// their first words.
var cloudClients = map[string]bool{"gh": true, "kubectl": true, "aws": true, "gcloud": true, "az": true, "hcloud": true, "doctl": true, "stripe": true}

var cloudDeletes = regexp.MustCompile(`^(delete|destroy|remove|terminate|purge|drain|rm|rb)(-|$)`)

var contactsOthers = map[string]bool{"curl": true, "wget": true, "ssh": true, "scp": true, "sftp": true, "ftp": true, "nc": true, "ncat": true,
	"telnet": true, "http": true, "https": true}

const (
	warnUndo       = "Can't be undone"
	warnUndoOthers = "Replaces what others may have"
)

// commandWarnings reads a shell line. It warns by what it finds and says
// nothing when it finds nothing: no warning is not a promise.
func commandWarnings(line string, add func(kind, text string)) {
	eachCommand(line, func(words []string) { warnOfCommand(path.Base(words[0]), words[1:], add) })
	up := strings.ToUpper(line)
	if strings.Contains(up, "DROP TABLE") || strings.Contains(up, "DROP DATABASE") || strings.Contains(up, "DELETE FROM") {
		add(domain.WarnIrreversible, warnUndo)
	}
}

func warnOfCommand(name string, args []string, add func(kind, text string)) {
	has := func(any ...string) bool {
		return slices.ContainsFunc(args, func(a string) bool { return slices.Contains(any, a) })
	}
	sub := ""
	if rest := afterOptions(args, beforeSubcommand[name]); len(rest) > 0 {
		sub = rest[0]
	}
	switch name {
	case "sudo", "doas":
		add(domain.WarnAdmin, "Runs with administrator rights")
	case "rm", "rmdir", "shred", "dd", "mkfs", "wipefs", "unlink", "truncate", "dropdb":
		add(domain.WarnIrreversible, warnUndo)
	case "find":
		if has("-delete", "rm") {
			add(domain.WarnIrreversible, warnUndo)
		}
	case "git":
		switch {
		case sub == "push":
			if has("--force", "-f", "--delete", "-d", "--mirror") {
				add(domain.WarnIrreversible, warnUndoOthers)
			}
			add(domain.WarnLeaves, "Leaves this computer: pushes to a Git server")
		case sub == "reset" && has("--hard"), sub == "clean" && !has("-n", "--dry-run"), (sub == "checkout" || sub == "restore") && has(".", "--"):
			add(domain.WarnIrreversible, "Throws away changes that are not committed")
		}
	case "npm", "pnpm", "yarn", "cargo", "twine", "gem":
		if sub == "publish" || sub == "upload" || sub == "push" {
			add(domain.WarnIrreversible, warnUndo)
			add(domain.WarnLeaves, "Leaves this computer: publishes a package")
		}
	case "docker", "podman":
		if sub == "push" {
			add(domain.WarnLeaves, "Leaves this computer: uploads an image")
		}
	case "terraform", "tofu", "pulumi":
		switch sub {
		case "destroy":
			add(domain.WarnIrreversible, warnUndo)
		case "apply", "up":
			add(domain.WarnCosts, "May cost money")
		}
	case "rsync":
		if slices.ContainsFunc(args, func(a string) bool { return !strings.HasPrefix(a, "-") && strings.Contains(a, ":") }) {
			add(domain.WarnLeaves, "Leaves this computer: copies to or from another machine")
		}
	case "mail", "sendmail", "mutt", "msmtp":
		add(domain.WarnSends, "Sends an email")
	}
	if cloudClients[name] && slices.ContainsFunc(args, cloudDeletes.MatchString) {
		add(domain.WarnIrreversible, warnUndo)
	}
	if name == "stripe" || (name == "hcloud" || name == "aws" || name == "gcloud" || name == "doctl") && has("create", "run-instances") {
		add(domain.WarnCosts, "May cost money")
	}
	if contactsOthers[name] || cloudClients[name] {
		text := "Leaves this computer: contacts another server"
		for _, a := range args {
			if h := hostOf(a); h != "" {
				text = "Leaves this computer: contacts " + domain.Truncate(h, 60)
				break
			}
		}
		add(domain.WarnLeaves, text)
	}
}
