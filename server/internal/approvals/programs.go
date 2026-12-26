package approvals

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// programs are those that only read or only touch the bot's own folder and
// cannot start others or reach the network, each with the words behind it that
// keep it so.
var programs = func() map[string]func([]shellWord) bool {
	out := map[string]func([]shellWord) bool{
		"cd": notNearRoot, "grep": notNearRoot, "egrep": notNearRoot, "fgrep": notNearRoot, "diff": notNearRoot, "command": commandLooks,
		"find": known(findLooks), "test": known(testLooks), "[": known(testLooks), "printf": known(printfLooks), "xxd": known(xxdLooks),
		"pdftotext": known(pdftotextLooks), "sed": known(sedLooks), "set": known(setLooks), "ps": known(psLooks), "rg": known(rgLooks), "git": known(gitLooks),
	}
	for _, name := range strings.Fields(`ls cat head tail wc cut tr stat du df pwd echo cal true false basename dirname realpath readlink which type
		whoami id uname jq cmp comm paste column nl tac rev fold fmt md5sum sha256sum sha1sum cksum od strings seq sleep uptime free
		mkdir touch pdfinfo bc expr nproc`) {
		out[name] = plainWords
	}
	for name, r := range flagRules {
		out[name] = known(r.covers)
	}
	for _, name := range []string{"less", "more"} {
		out[name] = known(pagerLooks(flagRules[name]))
	}
	return out
}()

// OnlyLooks reports whether a program by itself starts nothing and opens only
// the files that it is given.
func OnlyLooks(name string) bool { return programs[name] != nil && name != "git" }

// plainWords is for programs that may get any word, as long as it is known what
// the shell makes of it.
func plainWords(args []shellWord) bool {
	return !slices.ContainsFunc(args, func(a shellWord) bool { return a.complex })
}

// known is for programs that are harmless only with the right words: none may
// become several.
func known(looks func([]shellWord) bool) func([]shellWord) bool {
	return func(args []shellWord) bool {
		return !slices.ContainsFunc(args, func(a shellWord) bool { return a.complex || a.splits }) && looks(args)
	}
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
}

var gitRules = map[string]func([]shellWord) bool{
	"status": anyWords, "log": anyWords, "diff": anyWords, "show": anyWords, "blame": anyWords, "rev-parse": anyWords, "ls-files": anyWords,
	"describe": anyWords, "shortlog": anyWords, "add": anyWords, "commit": anyWords,
	"grep": flagRule{short: "ivnwcloLhHEFPGqWpz0", valued: "eABCm", operands: -1,
		long: []string{"ignore-case", "invert-match", "word-regexp", "line-number", "column", "count", "files-with-matches", "files-without-match", "name-only", "extended-regexp", "fixed-strings", "perl-regexp", "cached", "untracked", "and", "or", "not", "all-match", "heading", "break", "show-function", "function-context", "color", "no-color", "max-depth", "max-count"}}.covers,
	"tag":    orList(flagRule{short: "ln", operands: 0, long: []string{"list", "sort", "contains", "merged", "points-at", "format", "column"}}, "--list", "-l"),
	"branch": orList(flagRule{short: "arviq", operands: 0, long: []string{"list", "all", "remotes", "verbose", "show-current", "contains", "no-contains", "merged", "no-merged", "sort", "format", "points-at", "color", "no-color", "column", "ignore-case"}}, "--list"),
	"remote": func(args []shellWord) bool {
		return len(args) == 0 || len(args) == 1 && args[0].text == "-v" || len(args) == 2 && args[0].text == "get-url" && !args[1].glob
	},
	"stash": func(args []shellWord) bool { return len(args) == 1 && args[0].text == "list" },
}

// anyWords is for the commands of Git that have too many options to list. The
// ones that write or start something are known (gitWrites).
func anyWords([]shellWord) bool { return true }

// orList also takes "--list" and its other spellings in front: only then the
// words behind it are patterns, and no new names.
func orList(r flagRule, list ...string) func([]shellWord) bool {
	return func(args []shellWord) bool {
		if len(args) > 0 && slices.Contains(list, args[0].text) {
			return !slices.ContainsFunc(args[1:], func(a shellWord) bool { return strings.HasPrefix(a.text, "-") })
		}
		return r.covers(args)
	}
}

var gitWrites = []string{"--output", "--ext-diff", "--textconv", "--open-files-in-pager"}

func gitLooks(args []shellWord) bool {
	args = gitArgs(args)
	if len(args) == 0 || args[0].anything() || args[0].glob {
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
	looks := gitRules[args[0].text]
	return looks != nil && looks(args[1:])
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

// findParts are the parts of a find expression that only look.
var findParts = map[string]bool{"name": true, "iname": true, "path": true, "ipath": true, "wholename": true, "iwholename": true, "regex": true, "iregex": true, "regextype": true,
	"lname": true, "ilname": true, "type": true, "xtype": true, "maxdepth": true, "mindepth": true, "mtime": true, "mmin": true, "ctime": true, "cmin": true, "atime": true, "amin": true,
	"newer": true, "newermt": true, "newerct": true, "anewer": true, "cnewer": true, "size": true, "empty": true, "print": true, "print0": true, "printf": true, "ls": true, "prune": true,
	"not": true, "o": true, "or": true, "a": true, "and": true, "L": true, "H": true, "P": true, "E": true, "s": true, "x": true, "user": true, "group": true, "uid": true, "gid": true, "perm": true, "depth": true, "d": true,
	"follow": true, "xdev": true, "mount": true, "true": true, "false": true, "quit": true, "links": true, "inum": true, "samefile": true, "readable": true, "writable": true, "executable": true,
	"nouser": true, "nogroup": true, "daystart": true, "noleaf": true, "used": true, "fstype": true, "O1": true, "O2": true, "O3": true, "O0": true}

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

func findLooks(args []shellWord) bool {
	return !slices.ContainsFunc(args, func(a shellWord) bool {
		return a.anything() || strings.HasPrefix(a.text, "-") && len(a.text) > 1 && !findParts[a.text[1:]] && strings.Trim(a.text[1:], "0123456789") != ""
	})
}

// testLooks: -v and -R take a name, and bash runs what stands in a[$(…)].
func testLooks(args []shellWord) bool {
	for i, a := range args {
		if a.glob && !a.fixed || a.holds && strings.HasPrefix(a.text, "-") || a.variable && i+1 < len(args) && !testOperators[args[i+1].text] {
			return false
		}
		if a.text == "-v" || a.text == "-R" {
			return false
		}
	}
	return true
}

// printfLooks: -v takes a name as test does, and %n puts a number into one.
func printfLooks(args []shellWord) bool {
	return len(args) == 0 || !args[0].anything() && !strings.HasPrefix(args[0].text, "-v") && !printfName.MatchString(args[0].text)
}

// xxdLooks: xxd reads "-ac" as "-a", so only the spellings that are known. Its
// second file is written.
func xxdLooks(args []shellWord) bool {
	files := 0
	for i := 0; i < len(args); i++ {
		switch t := args[i].text; {
		case args[i].anything(), args[i].glob:
			return false
		case xxdFlags[t] || xxdNumber.MatchString(t):
		case slices.Contains([]string{"-c", "-cols", "-g", "-groupsize", "-l", "-len", "-s", "-seek", "-o"}, t):
			i++
			if i < len(args) && !plainNumber.MatchString(args[i].text) {
				return false
			}
		case strings.HasPrefix(t, "-") && t != "-":
			return false
		default:
			files++
		}
	}
	return files <= 1
}

// pagerLooks: less +!command starts one, less +sfile writes one.
func pagerLooks(r flagRule) func([]shellWord) bool {
	return func(args []shellWord) bool {
		return r.covers(args) && !slices.ContainsFunc(args, func(a shellWord) bool {
			return strings.HasPrefix(a.text, "+") && !lessStart.MatchString(a.text)
		})
	}
}

// pdftotextLooks: the second file is written. A text file next to it is what
// the program is for; another name can replace anything.
func pdftotextLooks(args []shellWord) bool {
	files := 0
	for i := 0; i < len(args); i++ {
		switch t := args[i].text; {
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
}

// setLooks: history can run a line that is only a text here (set -H).
func setLooks(args []shellWord) bool {
	for i := 0; i < len(args); i++ {
		switch t := args[i].text; {
		case args[i].anything() || args[i].glob:
			return false
		case setFlags.MatchString(t):
		case (t == "-o" || t == "+o" || t == "-euo" || t == "-eo") && i+1 < len(args) && setNames[args[i+1].text]:
			i++
		default:
			return false
		}
	}
	return true
}

func commandLooks(args []shellWord) bool {
	return plainWords(args) && len(args) == 2 && (args[0].text == "-v" || args[0].text == "-V") && !args[1].anything() && !args[1].glob
}

// notNearRoot: from the root of the disk, each file of each program can be
// reached.
func notNearRoot(args []shellWord) bool {
	return plainWords(args) && !slices.ContainsFunc(args, func(a shellWord) bool { return nearRoot(a.text) })
}

func rgLooks(args []shellWord) bool {
	return notNearRoot(args) && !slices.ContainsFunc(args, func(a shellWord) bool {
		return a.anything() || strings.HasPrefix(a.text, "--pre") || strings.HasPrefix(a.text, "--hostname-bin")
	})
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
