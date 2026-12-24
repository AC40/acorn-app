package approvals

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// shellWord is a word of a command as the program gets it.
type shellWord struct {
	text string
	// complex: a part of it is only known when the shell runs (${x:-…}, $'…',
	// $((…))). A plain $NAME is not: it stands in text as it is written.
	complex bool
	// splits: it can become several words of any kind: braces, or a variable
	// without quotes.
	splits bool
	// glob: it becomes the names of the files that fit. fixed: they all start
	// with the letters in front of the first sign, so that none is an option.
	glob, fixed bool
	// variable: it starts with a variable. holds: there is one in it.
	variable, holds bool
}

// anything: the word can become an option.
func (w shellWord) anything() bool {
	return w.complex || w.splits || w.variable || w.glob && !w.fixed || w.holds && strings.HasPrefix(w.text, "-")
}

// shellWords splits a simple command (a part of SplitCommand) into its words,
// without quotes and without redirections. Redirections that write are found
// by SplitCommand.
func shellWords(part string) []shellWord {
	var out []shellWord
	var w shellWord
	var b strings.Builder
	in, quoted, skip := false, false, false
	end := func() {
		if in {
			w.text = b.String()
			if !skip {
				out = append(out, w)
			}
			skip = false
		}
		w, in, quoted = shellWord{}, false, false
		b.Reset()
	}
	rs := []rune(part)
	at := func(i int) rune {
		if i < len(rs) {
			return rs[i]
		}
		return 0
	}
	name := func(r rune) bool {
		return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("?!#*@$-", r)
	}
	dollar := func(i int, inQuotes bool) {
		// The home folder is one word that starts with a slash, and so is the
		// current folder in quotes. (Setting one of them is not harmless.)
		rest := string(rs[i+1 : min(len(rs), i+7)])
		is := func(n string) bool {
			if strings.HasPrefix(rest, "{"+n+"}") {
				return true
			}
			after, ok := strings.CutPrefix(rest, n)
			return ok && (after == "" || !name(rune(after[0])) || after[0] == '-' || after[0] == '*')
		}
		if known := is("HOME") || inQuotes && is("PWD"); !known {
			w.holds = true
			w.variable = w.variable || b.Len() == 0
			w.splits = w.splits || !inQuotes
		}
		switch n := at(i + 1); {
		case n == '{':
			j := i + 2
			for ; j < len(rs) && (rs[j] == '_' || rs[j] >= '0' && rs[j] <= '9' || rs[j] >= 'a' && rs[j] <= 'z' || rs[j] >= 'A' && rs[j] <= 'Z'); j++ {
			}
			w.complex = w.complex || at(j) != '}' || j == i+2
		case n == '(' || n == '\'' || n == '"' || n == '[':
			w.complex = true
		}
		in = true
	}
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			end()
		case c == '\\':
			i++
			if at(i) == '\n' {
				continue
			}
			if i < len(rs) {
				b.WriteRune(rs[i])
			}
			in, quoted = true, true
		case c == '\'':
			in, quoted = true, true
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				b.WriteRune(rs[i])
			}
		case c == '"':
			in, quoted = true, true
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				switch {
				case rs[i] == '\\' && strings.ContainsRune("$`\"\\\n", at(i+1)):
					i++
					if rs[i] != '\n' {
						b.WriteRune(rs[i])
					}
				case rs[i] == '`':
					w.complex = true
				case rs[i] == '$':
					if n := at(i + 1); n != '"' && (name(n) || n == '{' || n == '(' || n == '[') {
						dollar(i, true)
					}
					b.WriteRune('$')
				default:
					b.WriteRune(rs[i])
				}
			}
		case c == '$' && (name(at(i+1)) || strings.ContainsRune("{('\"[", at(i+1))) && at(i+1) != 0:
			dollar(i, false)
			b.WriteRune('$')
		case c == '`':
			w.complex, in = true, true
		case c == '<' || c == '>':
			if in && !quoted && strings.Trim(b.String(), "0123456789") == "" {
				in = false // the number of a stream
			}
			end()
			for i+1 < len(rs) && strings.ContainsRune("<>&|", rs[i+1]) {
				i++
			}
			skip = true
		case c == '*' || c == '?' || c == '[' && strings.ContainsRune(restOfWord(rs[i:]), ']'):
			if !w.glob {
				w.glob, w.fixed = true, b.Len() > 0 && !w.variable && !strings.HasPrefix(b.String(), "-")
			}
			in = true
			b.WriteRune(c)
		case c == '{':
			rest := restOfWord(rs[i:])
			w.splits = w.splits || strings.Contains(rest, ",") || strings.Contains(rest, "..")
			in = true
			b.WriteRune(c)
		default:
			in = true
			b.WriteRune(c)
		}
	}
	end()
	return out
}

// restOfWord is the text up to the next space that has no backslash. In
// quotes there can be more of the word: that is why callers only look for
// signs whose absence is common.
func restOfWord(rs []rune) string {
	quote := rune(0)
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; {
		case c == '\\' && quote != '\'':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == ' ' || c == '\t' || c == '\n':
			return string(rs[:i])
		}
	}
	return string(rs)
}

// standardDirs hold the programs of the system. A program elsewhere is
// whatever somebody put there, also when it is called "ls".
var standardDirs = []string{"/bin", "/usr/bin", "/usr/local/bin", "/sbin", "/usr/sbin", "/opt/homebrew/bin"}

// programName is the name of a program of the system, "" for anything else.
func programName(w shellWord) string {
	if w.complex || w.splits || w.glob || w.variable || strings.Contains(w.text, "/") && (path.Clean(w.text) != w.text || !slices.Contains(standardDirs, path.Dir(w.text))) {
		return ""
	}
	return path.Base(w.text)
}

// flagRule lists the options a program may get and stay harmless. What is
// not in it can write a file or start a program, or is not known here.
type flagRule struct {
	// short are the letters that may stand after one dash; valued are those
	// that take a value, in the same word or the next.
	short, valued string
	// alone: a letter with a value must be the last one of its word, or have
	// a number behind it. The program does not read the rest as its value.
	alone bool
	// optional are letters that may have a value, only in the same word.
	optional string
	// long options, without the dashes. A longer spelling (--color=always) is
	// covered.
	long []string
	// operands is the most other words it may get, -1 for any number.
	operands int
}

var flagRules = map[string]flagRule{
	"sort": {short: "bdfghiMnRrVcCmsuz", valued: "kSTt", operands: -1,
		long: []string{"ignore-leading-blanks", "dictionary-order", "ignore-case", "general-numeric-sort", "human-numeric-sort", "month-sort", "numeric-sort", "random-sort", "reverse", "sort", "version-sort", "check", "merge", "key", "stable", "buffer-size", "field-separator", "parallel", "unique", "zero-terminated"}},
	"uniq": {short: "cdDiuz", valued: "fsw", operands: 1,
		long: []string{"count", "repeated", "all-repeated", "skip-fields", "group", "ignore-case", "skip-chars", "unique", "zero-terminated", "check-chars"}},
	"tree": {short: "adflxDFgpshuiACNqrtUvcSnJX", valued: "LPIT", alone: true, operands: -1,
		long: []string{"dirsfirst", "noreport", "prune", "gitignore", "matchdirs", "ignore-case", "du", "si", "sort", "filelimit", "timefmt", "charset", "inodes", "device", "filesfirst", "fromfile", "metafirst"}},
	"yq": {short: "rejMNPCc0", valued: "op", operands: -1,
		long: []string{"raw-output", "output-format", "input-format", "null-input", "no-colors", "colors", "unwrapScalar", "prettyPrint", "compact-output", "exit-status", "arg", "argjson"}},
	"less": {short: "NSRFXniIeEsgGmMrVq", operands: -1, long: []string{"LINE-NUMBERS", "chop-long-lines", "RAW-CONTROL-CHARS", "quit-if-one-screen", "no-init"}},
	"more": {short: "dlfpcsu", operands: -1, long: []string{}},
	"fd": {short: "HIEuosgipaLl0Fq1", valued: "deEtcSj", operands: -1,
		long: []string{"hidden", "no-ignore", "unrestricted", "case-sensitive", "ignore-case", "glob", "regex", "fixed-strings", "absolute-path", "list-details", "follow", "full-path", "print0", "max-depth", "min-depth", "exact-depth", "exclude", "type", "extension", "size", "changed-within", "changed-before", "owner", "color", "threads", "max-results", "quiet", "strip-cwd-prefix", "base-directory", "and", "relative-path"}},
	"file":     {short: "bikLhNnpPrsz0", valued: "F", operands: -1, long: []string{"brief", "mime", "mime-type", "mime-encoding", "keep-going", "dereference", "no-pad"}},
	"date":     {short: "uR", valued: "drf", optional: "I", operands: -1, long: []string{"date", "utc", "iso-8601", "rfc-3339", "rfc-email", "reference", "universal"}},
	"hostname": {short: "sfdiIA", operands: 0, long: []string{"short", "fqdn", "long", "domain", "ip-address", "all-ip-addresses"}},
	"zcat":     {short: "f", operands: -1, long: []string{}},
	"git grep": {short: "ivnwcloLhHEFPGqWpz0", valued: "eABCm", operands: -1,
		long: []string{"ignore-case", "invert-match", "word-regexp", "line-number", "column", "count", "files-with-matches", "files-without-match", "name-only", "extended-regexp", "fixed-strings", "perl-regexp", "cached", "untracked", "and", "or", "not", "all-match", "heading", "break", "show-function", "function-context", "color", "no-color", "max-depth", "max-count"}},
	"git tag":  {short: "ln", operands: 0, long: []string{"list", "sort", "contains", "merged", "points-at", "format", "column"}},
	"git diff": gitLook, "git log": gitLook, "git show": gitLook, "git shortlog": gitLook, "git blame": gitLook,
	"git branch": {short: "arviq", operands: 0, long: []string{"list", "all", "remotes", "verbose", "show-current", "contains", "no-contains", "merged", "no-merged", "sort", "format", "points-at", "color", "no-color", "column", "ignore-case"}},
}

// gitLook has no list of options: Git has too many. The ones that write or
// start something are known (gitWrites).
var gitLook = flagRule{operands: -1}

var gitWrites = []string{"--output", "--ext-diff", "--textconv", "--open-files-in-pager"}

// findLooks are the parts of a find expression that only look.
var findLooks = map[string]bool{"name": true, "iname": true, "path": true, "ipath": true, "wholename": true, "iwholename": true, "regex": true, "iregex": true, "regextype": true,
	"lname": true, "ilname": true, "type": true, "xtype": true, "maxdepth": true, "mindepth": true, "mtime": true, "mmin": true, "ctime": true, "cmin": true, "atime": true, "amin": true,
	"newer": true, "newermt": true, "newerct": true, "anewer": true, "cnewer": true, "size": true, "empty": true, "print": true, "print0": true, "printf": true, "ls": true, "prune": true,
	"not": true, "o": true, "or": true, "a": true, "and": true, "L": true, "H": true, "P": true, "E": true, "s": true, "x": true, "user": true, "group": true, "uid": true, "gid": true, "perm": true, "depth": true, "d": true,
	"follow": true, "xdev": true, "mount": true, "true": true, "false": true, "quit": true, "links": true, "inum": true, "samefile": true, "readable": true, "writable": true, "executable": true,
	"nouser": true, "nogroup": true, "daystart": true, "noleaf": true, "used": true, "fstype": true, "O1": true, "O2": true, "O3": true, "O0": true}

// strictWords are the harmless programs that are only so with the right words.
var strictWords = map[string]bool{"set": true, "ps": true, "find": true, "test": true, "[": true, "printf": true, "rg": true, "xxd": true, "pdftotext": true, "sed": true, "git": true}

func init() {
	for name := range flagRules {
		strictWords[name] = true
	}
}

var (
	testOperators = map[string]bool{"]": true, "=": true, "==": true, "!=": true, "<": true, ">": true, "-a": true, "-o": true,
		"-eq": true, "-ne": true, "-lt": true, "-le": true, "-gt": true, "-ge": true, "-nt": true, "-ot": true, "-ef": true}
	xxdFlags    = map[string]bool{"-a": true, "-b": true, "-C": true, "-e": true, "-E": true, "-i": true, "-p": true, "-ps": true, "-plain": true, "-u": true}
	xxdNumber   = regexp.MustCompile(`^-[cglso](0x[0-9a-fA-F]+|[0-9]+)$`)
	plainNumber = regexp.MustCompile(`^[+-]?(0x[0-9a-fA-F]+|[0-9]+)$`)
	digits      = regexp.MustCompile(`^[0-9]+$`)
	printfName  = regexp.MustCompile(`%[-+ #0-9.*'hlLjtz]*n`)
	lessStart   = regexp.MustCompile(`^\+([0-9]+|[GF]|/[^!|\n]*)$`)
)

// staysHarmless reports whether a harmless program stays so with these words
// after its name.
func staysHarmless(name string, args []shellWord) bool {
	for _, a := range args {
		if a.complex {
			return false
		}
		// What the shell makes of this word is not known here. A program that
		// takes any word and stays harmless may get it; the others not.
		if a.splits && strictWords[name] {
			return false
		}
	}
	text := func(i int) string { return args[i].text }
	switch name {
	case "find":
		for _, a := range args {
			switch {
			case a.anything():
				return false
			case strings.HasPrefix(a.text, "-") && len(a.text) > 1 && !findLooks[a.text[1:]] && strings.Trim(a.text[1:], "0123456789") != "":
				return false
			}
		}
		return true
	case "test", "[", "printf":
		// -v and -R take a name, and bash runs what stands in a[$(…)].
		if name == "printf" {
			return len(args) == 0 || !args[0].anything() && !strings.HasPrefix(text(0), "-v") && !printfName.MatchString(text(0)) // %n puts a number into a name
		}
		for i, a := range args {
			if a.glob && !a.fixed || a.holds && strings.HasPrefix(a.text, "-") || a.variable && i+1 < len(args) && !testOperators[text(i+1)] {
				return false
			}
			if a.text == "-v" || a.text == "-R" {
				return false
			}
		}
		return true
	case "xxd":
		// It reads "-ac" as "-a": only the spellings that are known. Its
		// second file is written.
		files := 0
		for i := 0; i < len(args); i++ {
			switch t := text(i); {
			case args[i].anything(), args[i].glob:
				return false
			case xxdFlags[t] || xxdNumber.MatchString(t):
			case slices.Contains([]string{"-c", "-cols", "-g", "-groupsize", "-l", "-len", "-s", "-seek", "-o"}, t):
				i++
				if i < len(args) && !plainNumber.MatchString(text(i)) {
					return false
				}
			case strings.HasPrefix(t, "-") && t != "-":
				return false
			default:
				files++
			}
		}
		return files <= 1
	case "less", "more":
		for _, a := range args {
			if strings.HasPrefix(a.text, "+") && !lessStart.MatchString(a.text) {
				return false // less +!command, less +sfile
			}
		}
	case "pdftotext":
		// Its second file is written. A text file next to it is what the
		// program is for; another name can replace anything.
		files := 0
		for i := 0; i < len(args); i++ {
			switch t := text(i); {
			case args[i].anything(), args[i].glob:
				return false
			case len(t) > 1 && t[0] == '-':
				if slices.Contains([]string{"-f", "-l", "-r", "-x", "-y", "-W", "-H", "-enc", "-eol", "-fixed", "-colspacing"}, t) {
					i++
				}
			default:
				if files++; files > 1 && t != "-" && !strings.HasSuffix(strings.ToLower(t), ".txt") {
					return false
				}
			}
		}
		return true
	case "sed":
		return sedLooks(args)
	case "set":
		// History can run a line that is only a text here (set -H).
		for i := 0; i < len(args); i++ {
			switch t := text(i); {
			case args[i].anything() || args[i].glob:
				return false
			case setFlags.MatchString(t):
			case (t == "-o" || t == "+o" || t == "-euo" || t == "-eo") && i+1 < len(args) && setNames[text(i+1)]:
				i++
			default:
				return false
			}
		}
		return true
	case "ps":
		return psLooks(args)
	case "cd", "grep", "egrep", "fgrep", "rg", "diff":
		// From the root of the disk, each file of each program can be reached.
		if slices.ContainsFunc(args, func(a shellWord) bool { return nearRoot(a.text) }) {
			return false
		}
		return name != "rg" || rgLooks(args)
	case "command":
		return len(args) == 2 && (text(0) == "-v" || text(0) == "-V") && !args[1].anything() && !args[1].glob
	case "git":
		args = gitArgs(args)
		if len(args) == 0 || !harmlessGit[args[0].text] {
			return false
		}
		text = func(i int) string { return args[i].text }
		if args[0].anything() || args[0].glob {
			return false
		}
		for _, a := range args[1:] {
			if a.anything() {
				return false
			}
			for _, bad := range gitWrites {
				// Git takes a shorter spelling, too.
				flag, _, _ := strings.Cut(a.text, "=")
				if strings.HasPrefix(flag, bad) || len(flag) > 4 && strings.HasPrefix(bad, flag) {
					return false
				}
			}
		}
		switch text(0) {
		case "branch", "tag", "grep":
			// Only with this word the others are patterns, and no new names.
			if len(args) > 1 && (text(1) == "--list" || text(0) == "tag" && text(1) == "-l") {
				return !slices.ContainsFunc(args[2:], func(a shellWord) bool { return strings.HasPrefix(a.text, "-") })
			}
			return flagRules["git "+text(0)].covers(args[1:])
		case "remote":
			return len(args) == 1 || len(args) == 2 && text(1) == "-v" || len(args) == 3 && text(1) == "get-url" && !args[2].glob
		case "stash":
			return len(args) == 2 && text(1) == "list"
		}
		return true
	}
	if r, ok := flagRules[name]; ok {
		return r.covers(args)
	}
	return true
}

var (
	setFlags = regexp.MustCompile(`^[-+][eux]+$`)
	setNames = map[string]bool{"errexit": true, "nounset": true, "pipefail": true, "xtrace": true}

	psForm   = regexp.MustCompile(`^(aux|auxw+|ax|axu|-e|-ef|-A|-f|-ax|-aux|(-p [0-9]+(,[0-9]+)*|-e|-A)? ?(-o FIELDS)?|-eo FIELDS|-Ao FIELDS|axo FIELDS)( --sort=[-+]?[a-z%]+| --forest| --no-headers)*$`)
	psFields = regexp.MustCompile(`^((pid|ppid|user|comm|args|cmd|etime|etimes|time|stat|%cpu|%mem|pcpu|pmem|rss|vsz|start|lstart|nlwp|tty)=?,?)+$`)

	// aSetting is a word in front of a command that only changes how times
	// and letters look.
	aSetting = regexp.MustCompile(`^(TZ|LANG|LC_[A-Z]+)=[A-Za-z0-9_+:,-]*([./][A-Za-z0-9_+-]+)*$`)
	aVersion = map[string]bool{"node": true, "npm": true, "pnpm": true, "bun": true, "deno": true, "python": true, "python3": true, "pip": true, "pip3": true, "uv": true, "ruby": true, "go": true, "java": true, "gcc": true, "make": true, "docker": true, "ffmpeg": true, "git": true, "gh": true}
)

// psLooks: ps shows the environment of other programs, with their secrets,
// for the letter e without a dash. When it does not understand its words, it
// reads all of them that way. So only whole calls are known here.
func psLooks(args []shellWord) bool {
	var l []string
	for _, a := range args {
		if a.anything() || a.glob {
			return false
		}
		if psFields.MatchString(a.text) {
			l = append(l, "FIELDS")
		} else {
			l = append(l, a.text)
		}
	}
	return psForm.MatchString(strings.Join(l, " "))
}

// nearRoot: a path that is the root of the disk, or so many steps up that it
// can be.
func nearRoot(p string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(p, func(r rune) bool { return strings.ContainsRune("{,}", r) }), func(p string) bool {
		p = path.Clean(p)
		return p == "/" || strings.HasSuffix(p, "../../..")
	})
}

func rgLooks(args []shellWord) bool {
	return !slices.ContainsFunc(args, func(a shellWord) bool {
		return a.anything() || strings.HasPrefix(a.text, "--pre") || strings.HasPrefix(a.text, "--hostname-bin")
	})
}

// gitArgs leaves out the options in front of the name of the command that
// change nothing but the folder.
func gitArgs(args []shellWord) []shellWord {
	for len(args) > 0 {
		switch {
		case args[0].text == "--no-pager" || args[0].text == "--no-optional-locks":
			args = args[1:]
		case args[0].text == "-C" && len(args) > 1 && !args[1].anything() && !args[1].glob:
			args = args[2:]
		default:
			return args
		}
	}
	return args
}

// isShell are the programs that run what stands in a word.
func isShell(name string) bool {
	switch name {
	case "sh", "bash", "zsh", "dash", "ksh":
		return true
	}
	return false
}

// shellScript is the script in `sh -c "…"`: only for exactly this form, and
// only when the shell in front of it changes nothing in the script.
func shellScript(name string, args []shellWord) (string, bool) {
	if !isShell(name) || len(args) != 2 || args[0].text != "-c" && args[0].text != "-lc" {
		return "", false
	}
	if s := args[1]; s.complex || s.splits || s.glob || s.holds || strings.TrimSpace(s.text) == "" {
		return "", false
	}
	return args[1].text, true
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

func (r flagRule) covers(args []shellWord) bool {
	operands := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch t := a.text; {
		case a.anything(), a.glob && r.operands >= 0:
			return false
		case t == "--":
			if i > 0 && strings.HasPrefix(args[i-1].text, "--") && !strings.Contains(args[i-1].text, "=") {
				return false // it can be the value of the option before
			}
			operands += len(args) - i - 1
			i = len(args)
		case strings.HasPrefix(t, "--"):
			flag, _, _ := strings.Cut(t[2:], "=")
			if !slices.Contains(r.long, flag) {
				return false
			}
		case len(t) > 1 && t[0] == '-':
			for j, c := range t[1:] {
				if strings.ContainsRune(r.optional, c) {
					break
				}
				if strings.ContainsRune(r.valued, c) {
					if j == len(t)-2 {
						i++ // the next word is its value
						if i < len(args) && (args[i].anything() || args[i].glob) {
							return false
						}
					} else if r.alone && !digits.MatchString(t[j+2:]) {
						return false
					}
					break
				}
				if !strings.ContainsRune(r.short, c) && (c < '0' || c > '9') {
					return false
				}
			}
		default:
			operands++
		}
	}
	return r.operands < 0 || operands <= r.operands
}

// sedLooks reports whether a sed call only prints: no file is written and
// none of its commands starts a program.
func sedLooks(args []shellWord) bool {
	scripts, files := []string{}, 0
	for i := 0; i < len(args); i++ {
		t := args[i].text
		switch {
		case args[i].anything(), args[i].holds && (files == 0 || i > 0 && args[i-1].text == "-e"), args[i].glob && files == 0:
			return false
		case t == "--expression" && i+1 < len(args):
			i++
			scripts = append(scripts, args[i].text)
		case strings.HasPrefix(t, "--expression="):
			scripts = append(scripts, t[len("--expression="):])
		case t == "--quiet", t == "--silent", t == "--regexp-extended", t == "--separate", t == "--null-data", t == "--unbuffered":
		case strings.HasPrefix(t, "--"):
			return false
		case len(t) > 1 && t[0] == '-':
			for j, c := range t[1:] {
				if c == 'e' {
					if rest := t[j+2:]; rest != "" {
						scripts = append(scripts, rest)
					} else if i+1 < len(args) {
						i++
						scripts = append(scripts, args[i].text)
					}
					break
				}
				if !strings.ContainsRune("nErsuz", c) {
					return false
				}
			}
		default:
			files++
			if files == 1 && len(scripts) == 0 {
				scripts = append(scripts, t)
			}
		}
	}
	return !slices.ContainsFunc(scripts, func(s string) bool { return !sedScriptLooks(s) })
}

// The forms of a sed script that are known to only print: p, d and q with or
// without an address, and s with a simple pattern, one after the other. Sed
// has many ways to write a script, and each reading of my own differed from
// it somewhere. All other scripts go to the check.
var sedForms = func() *regexp.Regexp {
	// text is a pattern or a replacement up to the sign d. Sets in [ ] may
	// hold only plain signs, and no escape that makes another sign.
	text := func(d string) string {
		plain := strings.ReplaceAll("A-Za-z0-9 _.,:;=@%+*!?()-", d, "")
		return `(?:[^` + `\\\n\[` + regexp.QuoteMeta(d) + `]|\\[^\ncdox]|\[\^?(?:[` + plain + `]|\[:[a-z]+:\])+\])*`
	}
	addr := `(?:[0-9]+|\$|/` + text("/") + `/)`
	addrs := `(?:` + addr + `(?:, ?` + addr + `)?!?\s*)?`
	var s []string
	for _, d := range []string{"/", "|", "#", ","} {
		s = append(s, `s`+regexp.QuoteMeta(d)+text(d)+regexp.QuoteMeta(d)+text(d)+regexp.QuoteMeta(d)+`[gpiI0-9]*`)
	}
	one := addrs + `(?:[pdq=]|` + strings.Join(s, "|") + `)`
	some := one + `(?:\s*[;\n]\s*` + one + `)*\s*;?\s*`
	line := `(?:` + one + `|` + addrs + `\{\s*` + some + `\})`
	return regexp.MustCompile(`^\s*` + line + `(?:\s*[;\n]\s*` + line + `)*\s*;?\s*$`)
}()

func sedScriptLooks(s string) bool { return len(s) < 2000 && sedForms.MatchString(s) }

// CommandWords splits a shell line into its commands and these into words,
// without quotes, also those of `sh -c "…"`.
func CommandWords(line string) [][]string { return commandWords(line, 0) }

func commandWords(line string, depth int) (out [][]string) {
	parts, _ := SplitCommand(line)
	for _, part := range parts {
		var ws []string
		words := shellWords(part)
		if rest, ok := withoutSettings(words); ok {
			words = rest
		}
		for _, w := range words {
			ws = append(ws, w.text)
		}
		if len(ws) == 0 {
			continue
		}
		if script, ok := shellScript(path.Base(ws[0]), words[1:]); ok && depth < 3 {
			out = append(out, commandWords(script, depth+1)...)
			continue
		}
		out = append(out, ws)
	}
	return out
}
