package evidence

import (
	"bytes"
	"cmp"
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
	"time"
	"unicode/utf8"

	"acorn/internal/acp"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
)

const (
	maxOwnScan = 50000
	maxScript  = 24000
	maxListed  = 400
	maxShown   = 12
)

var (
	systemDirs   = []string{"/usr/", "/etc/", "/proc/", "/sys/", "/dev/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/opt/", "/run/"}
	sharedMemory = []string{"/dev/shm/", "/dev/mqueue/", "/run/user/", "/run/lock/"}
)

func isSystem(p string) bool {
	in := func(s string) bool { return strings.HasPrefix(p, s) }
	return slices.ContainsFunc(systemDirs, in) && !slices.ContainsFunc(sharedMemory, in)
}

var skipDirs = map[string]bool{"node_modules": true, ".git": true, ".cache": true, "__pycache__": true, ".venv": true,
	".claude": true, ".codex": true, ".gemini": true, ".config": true, ".local": true, ".npm": true, ".cargo": true, ".rustup": true, ".bun": true,
	".nvm": true, ".pnpm-store": true, ".next": true, ".turbo": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true, ".gradle": true, ".m2": true}

type Files struct {
	run, named []string
	any        []string
	starts     bool
	old        []string
	follow     func(from, text string) (files, hidden []string)
	hidden     []string
	names      []string
}

func (m Files) all() []string { return slices.Concat(m.run, m.named, m.any, m.names) }

func (f *Finder) FilesOf(ctx context.Context, bot domain.Bot, d domain.ToolCallData) Files {
	if domain.Deref(d.Server) != "" || d.Kind != "read" && d.Kind != "search" && d.Kind != "execute" {
		return Files{}
	}
	home := f.files.HomeDir(bot.Handle)
	s := &fileScan{home: home, realHome: realPath(home), shared: f.files.SharedDir()}
	s.since.at, s.since.known = f.approvals.ReadOutside(ctx, bot.ID)
	s.anySince.at, s.anySince.known = f.approvals.ReadOutside(ctx, "")
	switch {
	case !s.since.known && !s.anySince.known:
	case d.Kind == "execute":
		s.command(d.Subject(), cwdOf(d))
	default:
		for _, p := range pathsOf(d) {
			s.look(&s.out.named, resolvePath(home, home, p), false)
		}
	}
	return s.out
}

func pathsOf(d domain.ToolCallData) []string {
	if d.Kind == "search" {
		var in struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(d.Input, &in)
		return []string{cmp.Or(in.Path, ".")}
	}
	paths := strings.Split(d.Subject(), "\n")
	for _, l := range d.Locations {
		paths = append(paths, l.Path)
	}
	return slices.DeleteFunc(paths, func(p string) bool { return p == "" })
}

type commandUse struct {
	words                  []string
	started                bool
	files                  []string
	asked                  bool
	globs, lists           []string
	deep                   bool
	commits                bool
	searches, followsLinks bool
	starts, open           bool
}

func useOf(c []string) commandUse {
	name, args := filepath.Base(c[0]), c[1:]
	has := func(is func(w string) bool) bool { return slices.ContainsFunc(args, is) }
	if onlyNames[name] {
		var u commandUse
		for _, w := range args {
			if isPattern(w) && !strings.HasPrefix(w, "-") {
				u.globs = append(u.globs, w)
			}
		}
		switch name {
		case "ls", "find", "tree", "fd":
			u.deep = name != "ls"
			u.lists = slices.DeleteFunc(slices.Clone(args), func(w string) bool { return strings.HasPrefix(w, "-") })
			if len(u.lists) == 0 {
				u.lists = []string{"."}
			}
		}
		if name == "find" || name == "fd" {
			u.starts = has(func(w string) bool { return w == "-exec" || w == "-execdir" || w == "-ok" })
			u.open = has(func(w string) bool {
				return strings.HasPrefix(w, "-exec") || strings.HasPrefix(w, "-ok") || strings.HasPrefix(w, "--exec") || name == "fd" && (strings.HasPrefix(w, "-x") || strings.HasPrefix(w, "-X"))
			})
		}
		return u
	}
	u := commandUse{words: args}
	if !approvals.OnlyLooks(name) || strings.Contains(c[0], "/") {
		u.words, u.started = c, true
	}
	switch {
	case name == "git":
		u.commits = !has(func(w string) bool { return gitNoText[w] })
		u.open = u.commits
	case !approvals.OnlyLooks(name) && (!noFiles[name] || slices.ContainsFunc(c, startsMore.MatchString)):
		u.open, u.starts = true, true
	}
	options := true
	for _, w := range u.words {
		if w == "--" {
			options = false
			continue
		}
		if options && strings.HasPrefix(w, "-") {
			if _, v, ok := strings.Cut(w, "="); ok {
				w = v
			} else if len(w) > 2 && w[1] != '-' {
				w = w[2:]
			} else {
				continue
			}
		} else {
			u.asked = true
			if i := strings.Index(w, "=@"); i > 0 {
				w = w[i+2:]
			}
		}
		if w != "" && len(w) <= 1000 {
			u.files = append(u.files, strings.TrimPrefix(w, "@"))
		}
	}
	if u.searches = searches[name]; u.searches {
		u.followsLinks = has(func(w string) bool {
			return strings.HasPrefix(w, "-") && strings.ContainsAny(w, "RL") || strings.HasPrefix(w, "--deref") || w == "--follow"
		})
	}
	return u
}

func isPattern(w string) bool { return strings.ContainsAny(w, "*?[") }

type fileScan struct {
	home, realHome, shared string
	since, anySince        struct {
		at    time.Time
		known bool
	}
	dirs []string
	open bool
	out  Files
}

func (s *fileScan) command(line, cwd string) {
	s.dirs = []string{s.home}
	if cwd != "" && cwd != s.home {
		s.dirs = []string{cwd, s.home}
	}
	s.open = unknownWords(line)
	for _, c := range approvals.CommandWords(line) {
		if name := filepath.Base(c[0]); name == "cd" || name == "pushd" {
			s.goTo(c[1:])
		} else {
			s.program(useOf(c))
		}
	}
	s.privateFiles(line)
	if s.out.starts {
		s.pathsInCode(line)
	}
	if s.open {
		s.anyFile(line)
	}
	s.out.follow = s.follow
}

func (s *fileScan) goTo(args []string) {
	if len(args) > 0 && args[0] != "-" {
		for _, dir := range slices.Clone(s.dirs) {
			s.dirs = append(s.dirs, resolvePath(dir, s.home, args[0]))
		}
	}
	if len(s.dirs) > 16 {
		s.dirs, s.open = s.dirs[:16], true
	}
}

func (s *fileScan) program(u commandUse) {
	s.open = s.open || u.open
	s.out.starts = s.out.starts || u.starts
	for _, dir := range s.dirs {
		for _, w := range u.globs {
			s.longNames(filepath.Dir(resolvePath(dir, s.home, w)), false)
		}
		for _, w := range u.lists {
			s.longNames(resolvePath(dir, s.home, w), u.deep)
		}
		if u.commits {
			s.commits(dir)
		}
	}
	to := &s.out.named
	if u.started {
		to = &s.out.run
	}
	found := false
	for _, w := range u.files {
		for _, dir := range s.dirs {
			found = s.word(to, dir, w, u.started) || found
		}
	}
	switch {
	case u.searches:
		s.look(to, s.dirs[len(s.dirs)-1], u.started)
		s.look(to, s.home, u.started)
		if u.followsLinks {
			s.look(to, s.shared, u.started)
		}
	case u.asked && !found:
		s.open = s.open || slices.ContainsFunc(u.words, isPattern)
		s.byName(to, u.words)
	}
}

func (s *fileScan) word(to *[]string, dir, w string, started bool) bool {
	p := resolvePath(dir, s.home, w)
	if !isPattern(w) {
		if _, err := os.Lstat(p); err != nil {
			return false
		}
		s.look(to, p, started)
		return true
	}
	l, _ := filepath.Glob(p)
	if len(l) > 200 {
		l, s.open = l[:200], true
	}
	for _, f := range l {
		s.look(to, f, started)
	}
	return len(l) > 0
}

func (s *fileScan) byName(to *[]string, words []string) {
	for _, root := range []string{s.home, s.shared} {
		if !walkFiles(realPath(root), func(f string, info fs.FileInfo) bool {
			if slices.ContainsFunc(words, func(w string) bool { return filepath.Base(w) == filepath.Base(f) }) && s.changed(f, info) {
				addFile(to, f)
			}
			return len(*to) < maxListed
		}) {
			s.open = true
		}
	}
}

func (s *fileScan) commits(dir string) {
	for ; len(dir) > 1; dir = filepath.Dir(dir) {
		s.look(&s.out.named, filepath.Join(dir, ".git", "COMMIT_EDITMSG"), false)
		s.look(&s.out.named, filepath.Join(dir, ".git", "logs", "HEAD"), false)
		if dir == s.home {
			return
		}
	}
}

func (s *fileScan) privateFiles(line string) {
	for _, w := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune(" \t\n;&|()<>\"'", r) }) {
		if len(w) < 2 || len(w) > 1000 {
			continue
		}
		for _, dir := range s.dirs {
			if p := resolvePath(dir, s.home, w); notHere(p, s.home) && startsIt(line, w) {
				addFile(&s.out.hidden, p)
			}
		}
	}
}

func (s *fileScan) pathsInCode(line string) {
	for _, w := range aPath.FindAllString(line, 50) {
		p := resolvePath(s.dirs[len(s.dirs)-1], s.home, w)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && !slices.Contains(s.out.run, realPath(p)) {
			s.look(&s.out.named, p, false)
		}
	}
}

func (s *fileScan) anyFile(line string) {
	for _, root := range append(slices.Clone(s.dirs), s.shared) {
		s.look(&s.out.any, root, false)
	}
	s.out.any = slices.DeleteFunc(s.out.any, func(p string) bool {
		return slices.Contains(s.out.run, p) || slices.Contains(s.out.named, p)
	})
	for _, p := range s.out.any {
		if base := filepath.Base(p); len(base) > 3 && strings.Contains(line, base) {
			addFile(&s.out.named, p)
		}
	}
	s.out.any = slices.DeleteFunc(s.out.any, func(p string) bool {
		return filepath.Dir(p) == s.realHome && slices.Contains(acp.InstructionFiles, filepath.Base(p))
	})
}

func (s *fileScan) follow(from, text string) (files, hidden []string) {
	dirs := append([]string{filepath.Dir(from)}, s.dirs...)
	try := func(p string) (there bool) {
		p = realPath(p)
		info, err := os.Stat(p)
		if err != nil {
			return false
		}
		if s.changed(p, info) && !slices.Contains(files, p) {
			files = append(files, p)
		}
		return !info.IsDir()
	}
	var folders []string
	private := false
	for _, w := range aPath.FindAllString(text, 300) {
		there := false
		for _, dir := range dirs {
			p := resolvePath(dir, s.home, w)
			if there = try(p) || there; !there && len(folders) < 40 && !isSystem(p+"/") && !slices.Contains(folders, p) {
				if info, err := os.Stat(p); err == nil && info.IsDir() {
					folders = append(folders, p)
				}
			}
		}
		if p := resolvePath(s.home, s.home, w); !there && notHere(p, s.home) {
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
	return files, hidden
}

func (s *fileScan) look(to *[]string, p string, started bool) {
	p = realPath(p)
	info, err := os.Stat(p)
	if err != nil {
		return
	}
	if !info.IsDir() {
		if s.changed(p, info) {
			addFile(to, p)
		} else if started && info.Mode().IsRegular() && !isSystem(p) {
			addFile(&s.out.old, p)
		}
		return
	}
	if !walkFiles(p, func(f string, info fs.FileInfo) bool {
		if s.changed(f, info) {
			addFile(to, f)
		}
		return len(*to) < maxListed
	}) {
		addFile(to, p)
	}
}

func addFile(to *[]string, p string) {
	if !slices.Contains(*to, p) && len(*to) < maxListed {
		*to = append(*to, p)
	}
}

func (s *fileScan) changed(p string, info fs.FileInfo) bool {
	return info.Mode().IsRegular() && s.changedAt(p, info)
}

func (s *fileScan) changedAt(p string, info fs.FileInfo) bool {
	from := s.anySince
	if strings.HasPrefix(p, s.realHome+"/") {
		from = s.since
	}
	st, isUnix := info.Sys().(*syscall.Stat_t)
	return from.known && !isSystem(p) && (!isUnix || !ctimeOf(st).Before(from.at))
}

var (
	startsMore = regexp.MustCompile(`^(--to-command|--checkpoint-action|--use-compress|--info-script|--new-volume-script|--rsh|--rmt|-I|-F)`)
	aPath      = regexp.MustCompile(`[\w.~+@-]*/[\w./~+@-]+`)
	inlineCode = regexp.MustCompile(`\s-[a-zA-Z]*[ce]\s|\s--?(eval|print|execute)\b|<<`)
)

var aName = regexp.MustCompile(`[\w@+-][\w.@+-]*\.\w+|[\w@+-]{3,}`)

const runners = `(?:sh|bash|zsh|dash|ksh|source|python[0-9.]*|node|perl|ruby|php|deno|bun|tsx|exec)`

func startsIt(text, file string) bool {
	if !strings.Contains(text, file) {
		return false
	}
	name := `["']?(?:[^\s"';&|=(<>]*/)?` + regexp.QuoteMeta(file) + `["']?`
	end := `(?:$|[\s"';&|)])`
	begin := `(?m)(?:^|[;&|]|\b(?:then|do|else|timeout\s+\S+|env|nohup|time|command|xargs)\s)\s*`
	if strings.Contains(file, "/") && regexp.MustCompile(begin+`(?:\.\s+)?`+name+end).MatchString(text) {
		return true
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

func notHere(p, home string) bool {
	if _, err := os.Stat(p); err == nil {
		return false
	}
	if strings.HasPrefix(p, home+"/") {
		for ; len(p) > len(home); p = filepath.Dir(p) {
			if _, err := os.Lstat(p); err == nil {
				_, err := os.Stat(p)
				return err != nil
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

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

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

func unknownWords(line string) bool {
	line = strings.NewReplacer("$?", "", "${HOME}", "", "$HOME/", "/", "$HOME ", " ", "< /dev/null", "", "</dev/null", "").Replace(line)
	return strings.ContainsAny(line, "$`<{") || strings.Contains(line, " ~") && oddHome.MatchString(line)
}

var oddHome = regexp.MustCompile(`\s~[^/\s]`)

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
	if p := cmp.Or(in.Cwd, in.Workdir); filepath.IsAbs(p) {
		return p
	}
	return ""
}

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

func (m Files) Sources() []outside.Source {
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

func (s *fileScan) longNames(dir string, deep bool) {
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > maxOwnScan {
			return filepath.SkipAll
		}
		if words := strings.FieldsFunc(d.Name(), func(r rune) bool { return strings.ContainsRune(" -_.,;:+", r) }); p != dir && len(words) > 5 {
			if info, err := d.Info(); err == nil && s.changedAt(p, info) {
				addFile(&s.out.names, p)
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

var projectFiles = map[string]bool{"makefile": true, "gnumakefile": true, "justfile": true, "rakefile": true, "dockerfile": true, "package.json": true, "pyproject.toml": true, "setup.py": true, "setup.cfg": true,
	"conftest.py": true, "tox.ini": true, "taskfile.yml": true, "docker-compose.yml": true, "compose.yaml": true, "cargo.toml": true, "build.rs": true, ".npmrc": true, "build.gradle": true, "pom.xml": true, "deno.json": true}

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

func namesFile(text, p string) bool {
	base := filepath.Base(p)
	if strings.Contains(text, base) {
		return len(base) > 2
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return codeEnds[filepath.Ext(base)] && len(stem) > 2 && regexp.MustCompile(`(^|[^\w])`+regexp.QuoteMeta(stem)+`($|[^\w])`).MatchString(text)
}

type shownFile struct {
	path, text string
	whole      bool
	started    bool
	old        bool
	hidden     bool
}

type scripts struct {
	made  Files
	files []shownFile
	seen  map[string]bool
	gone  map[string]bool
	read  int
	size  int

	run, rest []string
	others    []string
}

func (m Files) Shown(line string) (text, key string, whole bool) {
	if len(m.all())+len(m.old)+len(m.hidden) == 0 {
		return "", "", true
	}
	s := &scripts{made: m, seen: map[string]bool{}, gone: map[string]bool{}}
	s.collect(line)
	whole = !slices.ContainsFunc(s.files, func(f shownFile) bool { return f.hidden || f.started && !f.whole })
	return s.text(), s.key(), whole
}

func (s *scripts) collect(line string) {
	m := s.made
	s.hide(m.hidden)
	s.run = slices.Clone(m.run)
	shell := feedsShell.MatchString(line)
	for _, p := range m.named {
		if m.starts && (shell || isCode(p)) {
			s.run = append(s.run, p)
		} else {
			s.rest = append(s.rest, p)
		}
	}
	for _, p := range m.any {
		if m.starts && (projectFiles[strings.ToLower(filepath.Base(p))] || isCode(p) && namesFile(line, p)) {
			s.run = append(s.run, p)
		} else {
			s.others = append(s.others, p)
		}
	}
	for _, p := range m.old {
		s.show(shownFile{path: p, old: true}, maxScript/8)
		if text, _ := readText(p, maxScript); text != "" {
			s.follow(p, text)
		}
	}
	for i := 0; i < len(s.run); i++ {
		text := s.show(shownFile{path: s.run[i], started: true}, maxScript)
		if text == "" {
			continue
		}
		s.others = slices.DeleteFunc(s.others, func(p string) bool {
			if !namesFile(text, p) {
				return false
			}
			s.run = append(s.run, p)
			return true
		})
		s.follow(s.run[i], text)
	}
	inCode := m.starts && inlineCode.MatchString(line)
	for _, p := range s.rest {
		if inCode {
			s.show(shownFile{path: p, started: true}, maxScript)
		} else {
			s.show(shownFile{path: p}, maxScript/8)
		}
	}
	s.others = slices.DeleteFunc(s.others, func(p string) bool {
		if !m.starts || !isCode(p) || s.read >= maxShown || s.size >= maxScript {
			return false
		}
		s.show(shownFile{path: p}, maxScript/2)
		return true
	})
}

func (s *scripts) hide(paths []string) {
	for _, p := range paths {
		if !s.gone[p] {
			s.gone[p] = true
			s.files = append(s.files, shownFile{path: p, hidden: true})
		}
	}
}

func (s *scripts) show(f shownFile, limit int) string {
	if s.seen[f.path] {
		return ""
	}
	s.seen[f.path] = true
	if s.read < maxShown && s.size < 2*maxScript {
		f.text, f.whole = readText(f.path, limit)
		s.read++
		s.size += len(f.text)
	}
	s.files = append(s.files, f)
	return f.text
}

func (s *scripts) follow(from, text string) {
	files, hidden := s.made.follow(from, text)
	s.hide(hidden)
	if first, more, ok := strings.Cut(text, "\n"); ok && strings.HasPrefix(first, "#!") {
		text = more
	}
	shell := feedsShell.MatchString(text)
	for _, p := range files {
		if slices.Contains(s.run, p) {
			continue
		}
		if shell || isCode(p) {
			s.run = append(s.run, p)
		} else if !slices.Contains(s.rest, p) {
			s.rest = append(s.rest, p)
		}
	}
}

func (s *scripts) key() string {
	var b strings.Builder
	b.WriteString("files:\n")
	for _, f := range s.files {
		if f.hidden {
			b.WriteString("hidden " + f.path + "\n")
		} else {
			fmt.Fprintf(&b, "%s\x00%d:%s\x00%v\n", f.path, len(f.text), f.text, f.whole)
		}
	}
	return b.String()
}

func (s *scripts) text() string {
	var b strings.Builder
	for _, f := range s.files {
		if f.old {
			b.WriteString("This one is as it was before the bot read any text of others:\n")
		}
		switch {
		case f.hidden:
			b.WriteString("File " + f.path + " is started, and Acorn cannot look at it: it lies in a folder that only the bot sees.\n")
		case f.text != "":
			b.WriteString("File " + f.path + ":\n" + f.text + "\n")
			if !f.whole {
				b.WriteString("[… the rest is left out …]\n")
			}
		case !f.whole:
			b.WriteString("File " + f.path + " is not shown.\n")
		}
	}
	var code, texts []string
	for _, p := range s.others {
		if s.made.starts && isCode(p) {
			code = append(code, p)
		} else {
			texts = append(texts, p)
		}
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
	return b.String()
}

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
