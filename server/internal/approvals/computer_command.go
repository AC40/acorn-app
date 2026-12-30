package approvals

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
)

type hiddenCall struct {
	Request
	path     string
	mentions string
	guess    bool
	tree     bool
}

var (
	runsScript = oldTool{"computer_applescript", "Run AppleScript", domain.ToolClass{Effect: domain.RunsCode}}
	readsFile  = oldTool{"computer_read_file", "Read a file", domain.ToolClass{Effect: domain.Reads}}
	writesFile = oldTool{"computer_write_file", "Write a file", domain.ToolClass{Effect: domain.Controls}}

	readers = nameSet(`cat head tail less more bat nl tac rev cut sort uniq sed awk gawk grep egrep fgrep rg ag strings xxd od hexdump base64 jq yq plutil textutil
		pdftotext cp mv scp rsync tar zip gzip gunzip zcat bzcat ditto dd diff cmp comm paste fold fmt column source . view vi vim nano pbcopy qlmanage mdcat iconv openssl
		wc shasum md5 md5sum sha256sum cksum split csplit expand unexpand look join tr pr`)
	writers = nameSet(`tee cp mv ln install rsync scp touch dd truncate ditto tar unzip zip gzip gunzip rm rmdir mkdir sponge patch vi vim nano plutil textutil split csplit chmod chown`)
	onlySay = nameSet(`ls echo printf cd pushd popd pwd stat test [ [[ which type file du df true false exit kill osascript`)
	deep    = nameSet(`tar zip rsync ditto rg ag find fd`)
	canDeep = nameSet(`grep egrep fgrep cp scp rm chmod chown diff wc mv`)
	seeks   = nameSet(`grep egrep fgrep rg ag`)

	goesDeep    = regexp.MustCompile(`^(-[A-Za-z]*[rRa][A-Za-z]*|--recursive|--archive)$`)
	givesSearch = regexp.MustCompile(`^(-[A-Za-z]*[ef]|--regexp|--file)`)
	fileWord    = `((?:"[^"]*"|'[^']*'|\\.|[^<>&|;()\s"'\\])+)`
	readFrom    = regexp.MustCompile(`(?:^|[^<])<\s*` + fileWord)
	writeInto   = regexp.MustCompile(`>[>|&]?\s*` + fileWord)
	hereWord    = regexp.MustCompile(`<<<\s*` + fileWord)
	hereStart   = regexp.MustCompile(`<<-?\s*['"\\]?(\w+)['"]?[^\n]*\n`)
	inHome      = regexp.MustCompile(`(?i)(?:\$HOME|\$\{HOME\}|/Users/[^/\s]+)(/|$|\s)`)
	homeSign    = regexp.MustCompile(`^(?:\$HOME|\$\{HOME\})(/|$)`)
	usersHome   = regexp.MustCompile(`(?i)^/Users/([^/]+)(/.*)?$`)
	brackets    = regexp.MustCompile(`\[[^\]/]*\]`)
	braces      = regexp.MustCompile(`\{[^}]*\}`)
)

func nameSet(names string) map[string]bool {
	out := map[string]bool{}
	for _, n := range strings.Fields(names) {
		out[n] = true
	}
	return out
}

func behindCommand(req Request) []hiddenCall {
	line := req.Preview
	if line == "" {
		line = req.Title
	}
	var out []hiddenCall
	dir, dirs := "/Users/me", []string{"/Users/me"}
	addPath := func(old oldTool, word, dir string, guess, tree bool) {
		out = append(out, hiddenCall{Request: oldRequest(req, old, map[string]any{"path": word}), path: absolute(word, dir), guess: guess, tree: tree})
	}
	var scripts, said []string
	runs, unsure := false, false
	passesOn := slices.ContainsFunc([]string{"xargs", "$(", "`", "read "}, func(s string) bool { return strings.Contains(line, s) })
	eachCommand(line, func(words []string) {
		name, args := path.Base(words[0]), words[1:]
		if assignment.MatchString(words[0]) {
			_, value, _ := strings.Cut(words[0], "=")
			addPath(readsFile, value, dir, true, false)
			addPath(writesFile, value, dir, true, false)
			return
		}
		if _, ok := scriptBehind(args); ok && (shells[name] || name == "fish") || wordsBefore[words[0]] {
			return
		}
		reads, writes, guess, looks := readers[name], writers[name], false, onlySay[name]
		if (name == "sed" || name == "perl") && slices.ContainsFunc(args, func(w string) bool { return strings.HasPrefix(w, "-i") || strings.HasPrefix(w, "--in-place") }) {
			writes = true
		}
		switch _, starts := starters[name]; {
		case name == "osascript":
			runs = true
			scripts = append(scripts, scriptIn(args))
		case name == "echo", name == "printf":
			said = append(said, saidBy(args)...)
		case name == "cd" || name == "pushd":
			to := "~"
			if rest := afterOptions(args, nil); len(rest) > 0 {
				to = rest[0]
			}
			dir = absolute(to, dir)
			dirs = append(dirs, dir)
		case name == "xargs":
			if rest := afterOptions(args, starters[name]); len(rest) > 0 {
				for old, does := range map[*oldTool]bool{&readsFile: readers[path.Base(rest[0])], &writesFile: writers[path.Base(rest[0])]} {
					if does {
						out = append(out, hiddenCall{Request: oldRequest(req, *old, map[string]any{"path": line})})
					}
				}
			}
			return
		case name == "find":
			if i := slices.IndexFunc(args, func(w string) bool { return strings.HasPrefix(w, "-exec") || strings.HasPrefix(w, "-ok") }); i >= 0 && i+1 < len(args) {
				reads, writes = readers[path.Base(args[i+1])], writers[path.Base(args[i+1])]
			}
			writes = writes || slices.Contains(args, "-delete")
			looks = !reads && !writes && !slices.ContainsFunc(args, func(w string) bool { return strings.HasPrefix(w, "-exec") || strings.HasPrefix(w, "-ok") })
		case starts:
			return
		}
		if looks && !passesOn {
			return
		}
		if !reads && !writes {
			reads, writes, guess, unsure = true, true, true, true
		}
		tree, given := deep[name] || canDeep[name] && slices.ContainsFunc(args, goesDeep.MatchString), 0
		add := func(word string, guess bool) {
			if reads {
				addPath(readsFile, word, dir, guess, tree)
			}
			if writes {
				addPath(writesFile, word, dir, guess, tree)
			}
		}
		for _, w := range args {
			key, value, set := strings.Cut(w, "=")
			switch {
			case set && (key == "if" || key == "of"):
				add(value, guess)
			case strings.HasPrefix(w, "-"):
				if i := strings.IndexAny(w, "/~$"); i > 0 {
					add(w[i:], true)
				}
			case given == 0 && seeks[name] && !slices.ContainsFunc(args, givesSearch.MatchString):
				given++
			default:
				given++
				add(w, guess)
				if set {
					add(value, true)
				}
			}
		}
		if tree && (given == 0 || given == 1 && seeks[name]) {
			add(".", true)
		}
	})
	for old, find := range map[*oldTool]*regexp.Regexp{&readsFile: readFrom, &writesFile: writeInto} {
		for _, m := range find.FindAllStringSubmatch(line, -1) {
			file := noQuotes.Replace(m[1])
			if file == "" || file == "/dev/null" || file == "-" || digits.MatchString(file) {
				continue
			}
			for _, d := range dirs {
				addPath(*old, file, d, false, false)
			}
		}
	}
	if unsure {
		text := inHome.ReplaceAllString(noQuotes.Replace(line), "~$1")
		for _, old := range []oldTool{readsFile, writesFile} {
			out = append(out, hiddenCall{Request: oldRequest(req, old, map[string]any{"path": line}), mentions: text, guess: true})
		}
	}
	if runs {
		for _, script := range slices.Concat([]string{line}, scripts, said, hereTexts(line)) {
			if script = strings.TrimSpace(script); script != "" {
				r := oldRequest(req, runsScript, map[string]any{"script": script})
				r.Title = line
				out = append(out, hiddenCall{Request: r})
			}
		}
	}
	return out
}

func (h hiddenCall) heldBy(r domain.ApprovalRule) bool {
	switch {
	case r.Action == domain.ActionAllow:
		return h.allowedBy(r)
	case r.Match.Pattern == "":
		return !h.guess && onlyOldName(r) && plainMatches(r, h.Request)
	case plainMatches(r, h.Request):
		return true
	case h.path == "" && h.mentions == "":
		return false
	}
	pattern := r.Match.Pattern
	r.Match.Pattern = ""
	return plainMatches(r, h.Request) && (h.under(tilde(pattern), tilde(h.path), r.Match.Exact) || h.under(pattern, h.path, r.Match.Exact))
}

func (h hiddenCall) under(pattern, file string, exact bool) bool {
	fixed := pattern
	if i := strings.IndexAny(pattern, "*?"); i >= 0 && !exact {
		fixed = pattern[:i]
	}
	fixed = strings.ToLower(fixed)
	named := strings.HasPrefix(fixed, "~/") && len(fixed) > 2 || strings.HasPrefix(fixed, "/") && len(fixed) > 1
	if h.mentions != "" {
		return named && mentions(strings.ToLower(h.mentions), strings.TrimSuffix(fixed, "/"))
	}
	if h.tree && named && strings.HasPrefix(fixed, strings.TrimSuffix(strings.ToLower(file), "/")+"/") {
		return true
	}
	of := globSigns(pattern)
	if exact {
		of = []rune(strings.ToLower(pattern))
	}
	return globsMeet(of, wordSigns(file)) || globsMeet(of, wordSigns(file+"/"))
}

func (h hiddenCall) allowedBy(r domain.ApprovalRule) bool {
	if h.path == "" || r.Match.Pattern == "" {
		return h.mentions == "" && plainMatches(r, h.Request)
	}
	if strings.ContainsAny(h.path, "{$`") {
		return false
	}
	r.Match.Pattern, h.Preview = tilde(r.Match.Pattern), tilde(h.path)
	return plainMatches(r, h.Request)
}

func mentions(line, name string) bool {
	for {
		i := strings.Index(line, name)
		if i < 0 {
			return false
		}
		line = line[i+len(name):]
		if line == "" || !nameLetter(rune(line[0])) {
			return true
		}
	}
}

func absolute(p, dir string) string {
	p = homeSign.ReplaceAllString(p, "~$1")
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		p = "/Users/me" + p[1:]
	case strings.HasPrefix(p, "~"):
		p = "/Users/" + p[1:]
	case !strings.HasPrefix(p, "/"):
		p = dir + "/" + p
	}
	return path.Clean(p)
}

func tilde(p string) string {
	p = homeSign.ReplaceAllString(p, "~$1")
	if m := usersHome.FindStringSubmatch(p); m != nil && !strings.EqualFold(m[1], "Shared") {
		if i := strings.IndexByte(m[1], '*'); i >= 0 {
			return "~" + m[1][i:] + m[2]
		}
		return "~" + m[2]
	}
	return p
}

const (
	anySigns = rune(-1)
	anySign  = rune(-2)
	anyName  = rune(-3)
)

func globSigns(glob string) []rune {
	out := []rune(strings.ToLower(glob))
	for i, r := range out {
		switch r {
		case '*':
			out[i] = anySigns
		case '?':
			out[i] = anySign
		}
	}
	return out
}

func wordSigns(word string) []rune {
	out := globSigns(braces.ReplaceAllString(brackets.ReplaceAllString(word, "?"), "**"))
	for i, r := range out {
		if r == anySigns && !(i > 0 && out[i-1] == anySigns) && !(i+1 < len(out) && out[i+1] == anySigns) {
			out[i] = anyName
		}
	}
	return out
}

func globsMeet(a, b []rune) bool {
	next := make([]bool, len(b)+1)
	for i := len(a); i >= 0; i-- {
		row := make([]bool, len(b)+1)
		for j := len(b); j >= 0; j-- {
			inA, inB := i < len(a), j < len(b)
			switch {
			case !inA && !inB:
				row[j] = true
			case inA && a[i] == anySigns:
				row[j] = next[j] || inB && row[j+1]
			case inB && b[j] == anySigns:
				row[j] = row[j+1] || inA && next[j]
			case inB && b[j] == anyName:
				row[j] = row[j+1] || inA && a[i] != '/' && next[j]
			case inA && inB:
				row[j] = (a[i] == b[j] || a[i] == anySign || b[j] == anySign) && next[j+1]
			}
		}
		next = row
	}
	return next[0]
}

func scriptIn(args []string) string {
	var lines []string
	for i, a := range args {
		switch {
		case i > 0 && args[i-1] == "-e":
			lines = append(lines, a)
		case strings.HasPrefix(a, "-e") && len(a) > 2:
			lines = append(lines, a[2:])
		}
	}
	return strings.Join(lines, "\n")
}

func saidBy(args []string) []string {
	text := strings.Join(afterOptions(args, nil), " ")
	return []string{text, strings.NewReplacer(`\n`, "\n", `\"`, `"`).Replace(text)}
}

func hereTexts(line string) (out []string) {
	for _, m := range hereWord.FindAllStringSubmatch(line, -1) {
		out = append(out, strings.Trim(m[1], `'"`))
	}
	for _, m := range hereStart.FindAllStringSubmatchIndex(line, -1) {
		tag, body := line[m[2]:m[3]], line[m[1]:]
		var lines []string
		for l := range strings.Lines(body) {
			if strings.TrimSpace(l) == tag {
				break
			}
			lines = append(lines, l)
		}
		out = append(out, strings.Join(lines, ""))
	}
	return out
}

func onlyScript(line string) (string, bool) {
	shell := readShell(line)
	if shell.unsafe || len(shell.commands) != 1 || len(shell.parts) != 1 || shell.parts[0] != strings.TrimSpace(line) || strings.ContainsAny(noQuoted(line), "<>") {
		return "", false
	}
	words := shell.commands[0]
	if words[0].text != "osascript" && words[0].text != "/usr/bin/osascript" || len(words) < 3 || len(words)%2 == 0 {
		return "", false
	}
	for i, w := range words {
		if w.complex || w.splits || w.glob || w.holds || w.variable || i%2 == 1 && w.text != "-e" {
			return "", false
		}
	}
	var script []string
	for i := 2; i < len(words); i += 2 {
		script = append(script, words[i].text)
	}
	return strings.Join(script, "\n"), true
}

var quotedPart = regexp.MustCompile(`'[^']*'|"(?:[^"\\]|\\.)*"`)

func noQuoted(line string) string { return quotedPart.ReplaceAllString(line, "") }
