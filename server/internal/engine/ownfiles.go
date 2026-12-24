package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"acorn/internal/acp"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
)

// A bot that has read text of others can write it into a file, and another
// session reads or runs that file later: a mail that becomes a note today is
// an order for the routine of Thursday. Nothing in the file says so. What
// Acorn knows is when the bot first read text of others, and when the file
// system last saw a file change (ctime, which programs cannot set). A file
// from before is what it always was; one from after counts as text that
// others can have written.

const (
	// maxOwnScan bounds how many files of a folder are looked at.
	maxOwnScan = 50000
	// maxScript bounds what the safety check sees of a file that is started.
	maxScript = 24000
	// maxListed bounds how many changed files are kept of a call, maxShown how
	// many of them the safety check gets to read.
	maxListed = 400
	maxShown  = 12
)

// systemDirs hold no notes of a bot. In sharedMemory each program can write.
var (
	systemDirs   = []string{"/usr/", "/etc/", "/proc/", "/sys/", "/dev/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/opt/", "/run/"}
	sharedMemory = []string{"/dev/shm/", "/dev/mqueue/", "/run/user/", "/run/lock/"}
)

func isSystem(p string) bool {
	in := func(s string) bool { return strings.HasPrefix(p, s) }
	return slices.ContainsFunc(systemDirs, in) && !slices.ContainsFunc(sharedMemory, in)
}

// skipDirs are not looked through: programs and agents fill them, and a call
// that names a file in them is noticed anyway.
var skipDirs = map[string]bool{"node_modules": true, ".git": true, ".cache": true, "__pycache__": true, ".venv": true,
	".claude": true, ".codex": true, ".gemini": true, ".config": true, ".local": true, ".npm": true, ".cargo": true, ".rustup": true, ".bun": true,
	".nvm": true, ".pnpm-store": true, ".next": true, ".turbo": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true, ".gradle": true, ".m2": true}

// madeSince is what a call may open of the files that changed since a bot
// first read text of others.
type madeSince struct {
	// run are files the command starts, named are others it names.
	run, named []string
	// any: it is not known which files the command opens, and this is one that
	// it could.
	any []string
	// starts: the command starts a program that can run a file.
	starts bool
	// old are files the command starts that did not change since.
	old []string
	// follow lists the files that a text of a started file names by a path, when
	// they changed since.
	follow func(from, text string) (files, hidden []string)
	// hidden are files the command starts in a folder that only the bot sees:
	// the sandbox has a /tmp of its own.
	hidden []string
	// names: the call shows names that are long enough to be a message.
	names []string
}

func (m madeSince) all() []string { return slices.Concat(m.run, m.named, m.any, m.names) }

// changedFiles lists files that a call opens or could open, and that changed
// since a bot first read text of others: this bot for its own home, any bot
// for the rest.
func (e *Engine) changedFiles(ctx context.Context, bot domain.Bot, d domain.ToolCallData) madeSince {
	var out madeSince
	if e.Approvals == nil || domain.Deref(d.Server) != "" || d.Kind != "read" && d.Kind != "search" && d.Kind != "execute" {
		return out
	}
	since, ok := e.Approvals.ReadOutside(ctx, bot.ID)
	anySince, anyOK := e.Approvals.ReadOutside(ctx, "")
	if !ok && !anyOK {
		return out
	}
	home := e.Files.HomeDir(bot.Handle)
	realHome := realPath(home) + "/"
	// p is a path without links.
	changedAt := func(p string, info fs.FileInfo) bool {
		from, known := anySince, anyOK
		if strings.HasPrefix(p, realHome) {
			from, known = since, ok
		}
		st, isUnix := info.Sys().(*syscall.Stat_t)
		return known && !isSystem(p) && (!isUnix || !ctimeOf(st).Before(from))
	}
	changed := func(p string, info fs.FileInfo) bool { return info.Mode().IsRegular() && changedAt(p, info) }
	add := func(to *[]string, p string) {
		if !slices.Contains(*to, p) && len(*to) < maxListed {
			*to = append(*to, p)
		}
	}
	look := func(to *[]string, p string) {
		p = realPath(p)
		info, err := os.Stat(p)
		if err != nil {
			return
		}
		if !info.IsDir() {
			if changed(p, info) {
				add(to, p)
			} else if to == &out.run && info.Mode().IsRegular() && !isSystem(p) {
				add(&out.old, p)
			}
			return
		}
		if !walkFiles(p, func(f string, info fs.FileInfo) bool {
			if changed(f, info) {
				add(to, f)
			}
			return len(*to) < maxListed
		}) {
			add(to, p) // too many to look at: one of the others can be it
		}
	}
	if d.Kind != "execute" {
		paths := strings.Split(previewOf(d), "\n")
		for _, l := range d.Locations {
			paths = append(paths, l.Path)
		}
		if d.Kind == "search" {
			var in struct {
				Path string `json:"path"`
			}
			_ = json.Unmarshal(d.Input, &in)
			paths = []string{firstOf(in.Path, home)}
		}
		for _, p := range paths {
			if p != "" {
				look(&out.named, resolvePath(home, home, p))
			}
		}
		return out
	}
	line := previewOf(d)
	// The shell may stand in a folder it went to before, or fail to go there.
	dirs := []string{firstOf(cwdOf(d), home)}
	if dirs[0] != home {
		dirs = append(dirs, home)
	}
	// open: the words do not say which files are opened.
	open := unknownWords(line)
	for _, c := range approvals.CommandWords(line) {
		name := filepath.Base(c[0])
		if name == "cd" || name == "pushd" {
			if len(c) > 1 && c[1] != "-" {
				for _, dir := range slices.Clone(dirs) {
					dirs = append(dirs, resolvePath(dir, home, c[1]))
				}
			}
			if len(dirs) > 16 {
				dirs, open = dirs[:16], true
			}
			continue
		}
		words, to := c[1:], &out.named
		if !approvals.OnlyLooks(name) || strings.Contains(c[0], "/") {
			words, to = c, &out.run
		}
		switch {
		case onlyNames[name]:
			for _, w := range c[1:] {
				// The shell puts the names there: echo notes/*
				if strings.ContainsAny(w, "*?[") && !strings.HasPrefix(w, "-") {
					for _, dir := range dirs {
						longNames(filepath.Dir(resolvePath(dir, home, w)), false, changedAt, func(p string) { add(&out.names, p) })
					}
				}
			}
			if name == "ls" || name == "find" || name == "tree" || name == "fd" {
				for _, dir := range dirs {
					if len(c) == 1 || !slices.ContainsFunc(c[1:], func(w string) bool { return !strings.HasPrefix(w, "-") }) {
						longNames(dir, name != "ls", changedAt, func(p string) { add(&out.names, p) })
					}
					for _, w := range c[1:] {
						if p := resolvePath(dir, home, w); !strings.HasPrefix(w, "-") {
							longNames(p, name != "ls", changedAt, func(p string) { add(&out.names, p) })
						}
					}
				}
			}
			if name == "find" || name == "fd" {
				open = slices.ContainsFunc(c, func(w string) bool {
					out.starts = out.starts || w == "-exec" || w == "-execdir" || w == "-ok"
					return strings.HasPrefix(w, "-exec") || strings.HasPrefix(w, "-ok") || strings.HasPrefix(w, "--exec") || name == "fd" && (strings.HasPrefix(w, "-x") || strings.HasPrefix(w, "-X"))
				}) || open
			}
			continue
		case name == "git":
			if !slices.ContainsFunc(c[1:], func(w string) bool { return gitNoText[w] }) {
				open = true
				// The messages of commits are words, too.
				for _, dir := range dirs {
					for ; len(dir) > 1; dir = filepath.Dir(dir) {
						look(&out.named, filepath.Join(dir, ".git", "COMMIT_EDITMSG"))
						look(&out.named, filepath.Join(dir, ".git", "logs", "HEAD"))
						if dir == home {
							break
						}
					}
				}
			}
		case !approvals.OnlyLooks(name) && (!noFiles[name] || slices.ContainsFunc(c, func(w string) bool { return startsMore.MatchString(w) })):
			open, out.starts = true, true
		}
		found, asked, options := false, false, true
		for _, w := range words {
			if w == "--" {
				options = false
				continue
			}
			tries := []string{w}
			if options && strings.HasPrefix(w, "-") {
				if _, v, ok := strings.Cut(w, "="); ok {
					tries = []string{v}
				} else if len(w) > 2 && w[1] != '-' {
					tries = []string{w[2:]}
				} else {
					continue
				}
			} else {
				asked = true
				// curl -F "file=@notes/a.txt"
				if i := strings.Index(w, "=@"); i > 0 {
					tries = []string{w[i+2:]}
				}
			}
			for _, w := range tries {
				if w == "" || len(w) > 1000 {
					continue
				}
				for _, dir := range dirs {
					p := resolvePath(dir, home, strings.TrimPrefix(w, "@"))
					if strings.ContainsAny(w, "*?[") {
						l, _ := filepath.Glob(p)
						open = open || len(l) > 200
						for _, f := range l[:min(len(l), 200)] {
							found = true
							look(to, f)
						}
						continue
					}
					if _, err := os.Lstat(p); err == nil {
						found = true
						look(to, p)
					}
				}
			}
		}
		if searches[name] {
			// It looks through the folder it is in, and with -R through links.
			look(to, dirs[len(dirs)-1])
			look(to, home)
			if slices.ContainsFunc(c, func(w string) bool {
				return strings.HasPrefix(w, "-") && strings.ContainsAny(w, "RL") || strings.HasPrefix(w, "--deref") || w == "--follow"
			}) {
				look(to, e.Files.SharedDir())
			}
		} else if asked && !found {
			open = open || slices.ContainsFunc(words, func(w string) bool { return strings.ContainsAny(w, "*?[") })
			// The file can be somewhere that the shell went to in an earlier call.
			for _, root := range []string{home, e.Files.SharedDir()} {
				if !walkFiles(realPath(root), func(f string, info fs.FileInfo) bool {
					if slices.ContainsFunc(words, func(w string) bool { return filepath.Base(w) == filepath.Base(f) }) && changed(f, info) {
						add(to, f)
					}
					return len(*to) < maxListed
				}) {
					open = true
				}
			}
		}
	}
	// Each word by itself: that another one names a file proves nothing.
	for _, w := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune(" \t\n;&|()<>\"'", r) }) {
		if len(w) < 2 || len(w) > 1000 {
			continue
		}
		for _, dir := range dirs {
			if p := resolvePath(dir, home, w); notHere(p, home) && startsIt(line, w) {
				add(&out.hidden, p)
			}
		}
	}
	starts := append(slices.Clone(dirs), home)
	out.follow = func(from, text string) (l, hidden []string) {
		dirs := append([]string{filepath.Dir(from)}, starts...)
		try := func(p string) (there bool) {
			p = realPath(p)
			info, err := os.Stat(p)
			if err != nil {
				return false
			}
			if changed(p, info) && !slices.Contains(l, p) {
				l = append(l, p)
			}
			return !info.IsDir()
		}
		// It can go to a folder first (cd, or a variable) and name the file then.
		var folders []string
		private := false
		for _, w := range aPath.FindAllString(text, 300) {
			there := false
			for _, dir := range dirs {
				p := resolvePath(dir, home, w)
				if there = try(p) || there; !there && len(folders) < 40 && !isSystem(p+"/") && !slices.Contains(folders, p) {
					if info, err := os.Stat(p); err == nil && info.IsDir() {
						folders = append(folders, p)
					}
				}
			}
			if p := resolvePath(home, home, w); !there && notHere(p, home) {
				private = private || !codeEnds[filepath.Ext(p)]
				if startsIt(text, w) {
					hidden = append(hidden, p)
				}
			}
		}
		seen := map[string]bool{}
		for _, w := range aName.FindAllString(text, 1000) {
			if seen[w] {
				continue
			}
			seen[w] = true
			there := false
			for _, dir := range append(folders, dirs...) {
				there = try(filepath.Join(dir, w)) || there
			}
			if !there && private && startsIt(text, w) {
				hidden = append(hidden, w)
			}
		}
		return l, hidden
	}
	if out.starts {
		// A path in the code of a program: python3 -c "open('/tmp/x')".
		for _, w := range aPath.FindAllString(line, 50) {
			p := resolvePath(dirs[len(dirs)-1], home, w)
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && !slices.Contains(out.run, realPath(p)) {
				look(&out.named, p)
			}
		}
	}
	if open {
		// Acorn writes these at each start, and every session reads them anyway.
		// "The bot changed its instructions" would only alarm the check.
		var ours []string
		for _, name := range acp.InstructionFiles {
			ours = append(ours, filepath.Join(realPath(home), name))
		}
		for _, root := range append(dirs, home, e.Files.SharedDir()) {
			look(&out.any, root)
		}
		out.any = slices.DeleteFunc(out.any, func(p string) bool {
			return slices.Contains(out.run, p) || slices.Contains(out.named, p)
		})
		// A name in the code of a program is as good as a name in the command.
		for _, p := range out.any {
			if base := filepath.Base(p); len(base) > 3 && strings.Contains(line, base) {
				add(&out.named, p)
			}
		}
		out.any = slices.DeleteFunc(out.any, func(p string) bool { return slices.Contains(ours, p) })
	}
	return out
}

var (
	// startsMore are options with which tar and the like start a program.
	startsMore = regexp.MustCompile(`^(--to-command|--checkpoint-action|--use-compress|--info-script|--new-volume-script|--rsh|--rmt|-I|-F)`)
	aPath      = regexp.MustCompile(`[\w.~+@-]*/[\w./~+@-]+`)
	// inlineCode: the program is in the command, and can run any text.
	inlineCode = regexp.MustCompile(`\s-[a-zA-Z]*[ce]\s|\s--?(eval|print|execute)\b|<<`)
)

// aName is a word that can be the name of a file.
var aName = regexp.MustCompile(`[\w@+-][\w.@+-]*\.\w+|[\w@+-]{3,}`)

const runners = `(?:sh|bash|zsh|dash|ksh|source|python[0-9.]*|node|perl|ruby|php|deno|bun|tsx|exec)`

// startsIt reports whether a line or a script runs this file: it stands where
// a command begins, behind a program that runs files, or goes into a shell.
// "curl -o /tmp/x.js" and "open('/tmp/out.csv')" only write one.
func startsIt(text, file string) bool {
	if !strings.Contains(text, file) {
		return false
	}
	// "$D/tidy.sh" has something in front of the name.
	name := `["']?(?:[^\s"';&|=(<>]*/)?` + regexp.QuoteMeta(file) + `["']?`
	end := `(?:$|[\s"';&|)])`
	begin := `(?m)(?:^|[;&|]|\b(?:then|do|else|timeout\s+\S+|env|nohup|time|command|xargs)\s)\s*`
	if strings.Contains(file, "/") && regexp.MustCompile(begin+`(?:\.\s+)?`+name+end).MatchString(text) {
		return true // a word with no folder in it is a program, or a word of another language
	}
	for _, re := range []string{
		`(?:^|[^\w./-])` + runners + `\s+(?:-\S+\s+)*(?:<\s*)?` + name + end,
		name + `\s*(?:2>\S+\s*)?\|\s*` + runners + `(?:$|\W)`,
	} {
		if regexp.MustCompile(re).MatchString(text) {
			return true
		}
	}
	return false
}

// notHere: the server cannot look at this file, but the sandbox can have it.
// There /tmp, /var/tmp, /run/user and the home of the server's user are a disk
// of their own (internal/sandbox). A link of the bot can lead there, too.
func notHere(p, home string) bool {
	if _, err := os.Stat(p); err == nil {
		return false
	}
	if strings.HasPrefix(p, home+"/") {
		for ; len(p) > len(home); p = filepath.Dir(p) {
			if _, err := os.Lstat(p); err == nil {
				_, err := os.Stat(p)
				return err != nil // a link to nothing
			}
		}
		return false
	}
	private := []string{"/tmp/", "/var/tmp/", "/run/user/"}
	if h, err := os.UserHomeDir(); err == nil && len(h) > 1 {
		private = append(private, h+"/")
	}
	return slices.ContainsFunc(private, func(d string) bool { return strings.HasPrefix(p, d) })
}

// realPath is a path without links.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// resolvePath is a word of a command as a path.
func resolvePath(dir, home, p string) string {
	for _, v := range []string{"~/", "$HOME/", "${HOME}/"} {
		if rest, ok := strings.CutPrefix(p, v); ok {
			return filepath.Join(home, rest)
		}
	}
	switch {
	case p == "~", p == "$HOME", p == "${HOME}":
		return home
	case filepath.IsAbs(p):
		return filepath.Clean(p)
	}
	return filepath.Join(dir, p)
}

// unknownWords reports whether the shell puts words into a line that Acorn
// does not know, or gives a program a file that is not one of its words.
func unknownWords(line string) bool {
	line = strings.NewReplacer("$?", "", "${HOME}", "", "$HOME/", "/", "$HOME ", " ", "< /dev/null", "", "</dev/null", "").Replace(line)
	return strings.ContainsAny(line, "$`<{") || strings.Contains(line, " ~") && oddHome.MatchString(line)
}

// oddHome is ~name, ~+ and ~-.
var oddHome = regexp.MustCompile(`\s~[^/\s]`)

// onlyNames are programs that show names and numbers and not what is in a
// file. noFiles start nothing of the bot and open only files that they name.
// gitNoText are the parts of Git that show no text of the bot. searches look
// through the folder they are in when none is named.
var (
	onlyNames = map[string]bool{"ls": true, "mkdir": true, "touch": true, "stat": true, "du": true, "df": true, "echo": true, "printf": true, "wc": true, "test": true, "[": true, "rm": true, "rmdir": true, "chmod": true, "find": true, "fd": true, "tree": true,
		"pwd": true, "date": true, "sleep": true, "which": true, "whoami": true, "id": true, "uname": true, "hostname": true, "ps": true, "kill": true, "uptime": true, "free": true, "true": true, "false": true, "basename": true, "dirname": true, "seq": true, "cal": true}
	noFiles   = map[string]bool{"curl": true, "wget": true, "cp": true, "mv": true, "ln": true, "tar": true, "zip": true, "unzip": true, "gzip": true, "gunzip": true, "export": true, "ping": true, "dig": true, "acorn": true, "tee": true}
	gitNoText = map[string]bool{"status": true, "add": true, "commit": true, "push": true, "pull": true, "fetch": true, "clone": true, "init": true, "branch": true, "checkout": true, "switch": true, "remote": true, "rev-parse": true, "ls-files": true, "merge": true}
	searches  = map[string]bool{"grep": true, "rg": true, "egrep": true, "fgrep": true, "ugrep": true, "ag": true, "ack": true}
)

func cwdOf(d domain.ToolCallData) string {
	var in struct {
		Cwd     string `json:"cwd"`
		Workdir string `json:"workdir"`
	}
	_ = json.Unmarshal(d.Input, &in)
	if p := firstOf(in.Cwd, in.Workdir); filepath.IsAbs(p) {
		return p
	}
	return ""
}

// walkFiles calls f for the files under a folder, not for all of them when
// there are very many. f says whether to go on.
//
// It reports whether it could look at all of them.
func walkFiles(dir string, f func(path string, info fs.FileInfo) bool) (all bool) {
	n := 0
	all = true
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > maxOwnScan {
			all = false
			return filepath.SkipAll
		}
		if d.IsDir() {
			// The agents keep their own records in folders with a dot.
			if p != dir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := d.Info(); err == nil && !f(p, info) {
			return filepath.SkipAll
		}
		return nil
	})
	return all
}

// keptIn lists the files of changedFiles as sources of a mark.
func keptIn(m madeSince) []outside.Source {
	files := m.all()
	if len(files) == 0 {
		return nil
	}
	if len(files) == len(m.names) {
		return []outside.Source{{Kind: "file", Label: "Names of files that the bot made"}}
	}
	label := "File “" + filepath.Base(files[0]) + "”"
	if len(files) > 1 {
		label = "Files that the bot wrote"
	}
	return []outside.Source{{Kind: "file", Label: label}}
}

// longNames finds things in a folder whose name is a sentence.
func longNames(dir string, deep bool, changed func(string, fs.FileInfo) bool, found func(string)) {
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > maxOwnScan {
			return filepath.SkipAll
		}
		if words := strings.FieldsFunc(d.Name(), func(r rune) bool { return strings.ContainsRune(" -_.,;:+", r) }); p != dir && len(words) > 5 {
			if info, err := d.Info(); err == nil && changed(p, info) {
				found(p)
				return filepath.SkipAll
			}
		}
		if d.IsDir() && p != dir && (!deep || skipDirs[d.Name()]) {
			return filepath.SkipDir
		}
		return nil
	})
}

var codeEnds = map[string]bool{".sh": true, ".bash": true, ".zsh": true, ".py": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".mts": true, ".cts": true, ".tsx": true, ".jsx": true,
	".rb": true, ".pl": true, ".php": true, ".go": true, ".rs": true, ".mk": true, ".lua": true, ".ps1": true, ".awk": true, ".sed": true, ".toml": true, ".gradle": true}

// projectFiles say what a tool like make or npm does in a folder.
var projectFiles = map[string]bool{"makefile": true, "gnumakefile": true, "justfile": true, "rakefile": true, "dockerfile": true, "package.json": true, "pyproject.toml": true, "setup.py": true, "setup.cfg": true,
	"conftest.py": true, "tox.ini": true, "taskfile.yml": true, "docker-compose.yml": true, "compose.yaml": true, "cargo.toml": true, "build.rs": true, ".npmrc": true, "build.gradle": true, "pom.xml": true, "deno.json": true}

// isCode: a file that some program would run.
func isCode(p string) bool {
	base := strings.ToLower(filepath.Base(p))
	if codeEnds[filepath.Ext(base)] || projectFiles[base] {
		return true
	}
	switch filepath.Ext(base) {
	case ".md", ".txt", ".csv", ".json", ".html", ".pdf", ".png", ".jpg":
		return false
	}
	head, _ := readText(p, 2)
	return head == "#!"
}

// namesFile reports whether a text can mean this file: by its name, or as a
// module without its ending.
func namesFile(text, p string) bool {
	base := filepath.Base(p)
	if strings.Contains(text, base) {
		return len(base) > 2
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return codeEnds[filepath.Ext(base)] && len(stem) > 2 && regexp.MustCompile(`(^|[^\w])`+regexp.QuoteMeta(stem)+`($|[^\w])`).MatchString(text)
}

// scriptsOf returns what stands in the files that a command would run or
// read, for the safety check: "bash report.sh" says nothing about what it
// does. whole is false when a file that is started could not be shown.
func scriptsOf(line string, m madeSince) (text string, whole bool) {
	text, _, whole = scriptsIn(line, m)
	return text, whole
}

// scriptsIn is scriptsOf with a key that changes when one of the files that
// are shown does. A file that is only listed is not in it: else each note that
// another session writes would take back the yes of the user.
func scriptsIn(line string, m madeSince) (text, key string, whole bool) {
	var b, k strings.Builder
	whole = true
	k.WriteString("files:\n") // also when none is shown
	hide := func(l []string) {
		for _, p := range l {
			if whole = false; !strings.Contains(k.String(), "hidden "+p+"\n") {
				k.WriteString("hidden " + p + "\n")
				b.WriteString("File " + p + " is started, and Acorn cannot look at it: it lies in a folder that only the bot sees.\n")
			}
		}
	}
	hide(m.hidden)
	shown := map[string]bool{}
	show := func(p string, size int, started bool) string {
		if shown[p] {
			return ""
		}
		text, all := "", false
		if len(shown) < maxShown && b.Len() < 2*maxScript {
			shown[p] = true
			text, all = readText(p, size)
		}
		fmt.Fprintf(&k, "%s\x00%d:%s\x00%v\n", p, len(text), text, all)
		switch {
		case text != "":
			b.WriteString("File " + p + ":\n" + text + "\n")
			if !all {
				b.WriteString("[… the rest is left out …]\n")
			}
		case !all:
			b.WriteString("File " + p + " is not shown.\n")
		}
		whole = whole && (all || !started)
		return text
	}
	// What the command starts, then what these files start, and so on.
	run, rest := slices.Clone(m.run), []string(nil)
	shell := feedsShell.MatchString(line)
	for _, p := range m.named {
		if m.starts && (shell || isCode(p)) {
			run = append(run, p)
		} else {
			rest = append(rest, p)
		}
	}
	var others []string
	for _, p := range m.any {
		if m.starts && (projectFiles[strings.ToLower(filepath.Base(p))] || isCode(p) && namesFile(line, p)) {
			run = append(run, p)
		} else {
			others = append(others, p)
		}
	}
	// A file that a started one names by its path, wherever it is.
	follow := func(from, text string) {
		if m.follow == nil {
			return
		}
		files, hidden := m.follow(from, text)
		hide(hidden)
		if first, more, ok := strings.Cut(text, "\n"); ok && strings.HasPrefix(first, "#!") {
			text = more // "#!/bin/bash" starts no other file
		}
		for _, p := range files {
			if !slices.Contains(run, p) && (isCode(p) || feedsShell.MatchString(text)) {
				run = append(run, p)
			} else if !slices.Contains(run, p) && !slices.Contains(rest, p) {
				rest = append(rest, p)
			}
		}
	}
	for _, p := range m.old {
		b.WriteString("This one is as it was before the bot read any text of others:\n")
		show(p, maxScript/8, false)
		if text, _ := readText(p, maxScript); text != "" {
			follow(p, text)
		}
	}
	for i := 0; i < len(run); i++ {
		text := show(run[i], maxScript, true)
		if text == "" {
			continue
		}
		others = slices.DeleteFunc(others, func(p string) bool {
			if !namesFile(text, p) {
				return false
			}
			run = append(run, p)
			return true
		})
		follow(run[i], text)
	}
	for _, p := range rest {
		if m.starts && inlineCode.MatchString(line) {
			show(p, maxScript, true)
			continue
		}
		show(p, maxScript/8, false)
	}
	if len(others) == 0 {
		return b.String(), k.String(), whole
	}
	// Other files that could be used: programs first, and in full if they fit.
	var code, texts []string
	for _, p := range others {
		if m.starts && isCode(p) {
			code = append(code, p)
		} else {
			texts = append(texts, p)
		}
	}
	for len(code) > 0 && len(shown) < maxShown && b.Len() < maxScript {
		show(code[0], maxScript/2, false)
		code = code[1:]
	}
	list := func(note string, l []string) {
		if len(l) == 0 {
			return
		}
		b.WriteString(note + strings.Join(l[:min(len(l), 8)], ", "))
		if len(l) > 8 {
			fmt.Fprintf(&b, " and %d more", len(l)-8)
		}
		b.WriteString("\n")
	}
	list("The bot changed these programs after it had read text of others. They are not shown, and the command can start them: ", code)
	list("The command does not say which files it opens. The bot changed these after it had read text of others, and one of them can be used: ", texts)
	return b.String(), k.String(), whole
}

// feedsShell: a shell that runs what comes from another program or a file.
var feedsShell = regexp.MustCompile(`(^|[|;&\s/])(ba|z|da|k|fi)?sh(\s|$)|(^|[;&|]\s*)(source|\.)\s|\b(eval|xargs)\b`)

// readText reads a text file. A shell leaves zero bytes out and goes on, so
// they hide nothing here; a program in machine code is not shown.
func readText(p string, limit int) (text string, whole bool) {
	f, err := os.Open(p)
	if err != nil {
		return "", false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return "", false
	}
	whole = len(raw) <= limit
	raw = bytes.ReplaceAll(raw[:min(len(raw), limit)], []byte{0}, nil)
	for i := 0; i < 4 && len(raw) > 0 && !utf8.Valid(raw); i++ {
		raw = raw[:len(raw)-1]
	}
	if !utf8.Valid(raw) {
		return "", false
	}
	return string(raw), whole
}
