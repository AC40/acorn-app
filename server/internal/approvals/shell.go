package approvals

import (
	"strings"
	"unicode"
)

// shellLine is a line of bash, read once for everybody who judges it.
type shellLine struct {
	// parts are the simple commands between ;, &, &&, |, |&, || and the ends of
	// lines, as they are written, without comments. Rules are compared with them.
	parts []string
	// commands are the words of each command, without redirections. What stands in
	// parentheses is a command of its own.
	commands [][]shellWord
	// unsafe: an allow rule must not cover the line. It has a command
	// substitution ($( ), backticks, <( ), >( )), a subshell or parentheses, a
	// here-document, a redirection that writes a file (anything but /dev/null;
	// >&N, N>&M and >&- only duplicate or close descriptors), an unclosed quote,
	// or a ${…} with quotes or other expansions in it. When the reader is unsure,
	// it says unsafe.
	unsafe bool
}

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

func texts(words []shellWord) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = w.text
	}
	return out
}

// readShell reads a line the way bash does: with single, double and ANSI-C
// ($'…') quotes, backslashes and comments.
func readShell(line string) shellLine {
	r := shellReader{rs: []rune(line), out: shellLine{unsafe: oddSigns(line)}}
	for r.i < len(r.rs) {
		r.next()
	}
	r.endPart()
	return r.out
}

// oddSigns: bash takes a backslash at the end of a line out before it reads
// anything else, so that "$\⏎(" is "$(". And a control character is a letter
// for bash, but looks like a space or like nothing here. The reader does not
// follow that; such a line is not harmless.
func oddSigns(line string) bool {
	return strings.Contains(line, "\\\n") || strings.ContainsFunc(line, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

type shellReader struct {
	rs  []rune
	i   int
	out shellLine

	part  strings.Builder // the part so far, as it is written
	words []shellWord     // of the command so far
	redir redirection     // it waits for its target

	// The word so far. from is where it starts in part.
	in, quoted, brace bool
	from              int
	word              shellWord
	text              strings.Builder
}

// at is the sign n places further on, 0 behind the end.
func (r *shellReader) at(n int) rune {
	if r.i+n < len(r.rs) {
		return r.rs[r.i+n]
	}
	return 0
}

// take goes on by n signs, which belong to the part.
func (r *shellReader) take(n int) {
	for ; n > 0 && r.i < len(r.rs); n-- {
		r.part.WriteRune(r.rs[r.i])
		r.i++
	}
}

func (r *shellReader) next() {
	switch c, n := r.at(0), r.at(1); {
	case c == '\\' && n == '\n': // the word goes on in the next line
		r.take(2)
	case c == ' ', c == '\t':
		r.endWord()
		r.take(1)
	case c == '&' && n == '>', c == '>', c == '<':
		r.redirect()
	case c == ';', c == '\n':
		r.endPart()
		r.i++
	case c == '|', c == '&':
		r.endPart()
		r.i++
		if n == c || c == '|' && n == '&' {
			r.i++
		}
	case c == '(', c == ')': // subshells, substitutions, functions, arrays
		r.out.unsafe = true
		r.endCommand()
		r.redir = redirNone
		r.take(1)
	case c == '#' && !r.in:
		for r.i < len(r.rs) && r.rs[r.i] != '\n' {
			r.i++
		}
	default:
		if !r.in {
			r.in, r.from = true, r.part.Len()
		}
		r.letter(c, n)
	}
}

// letter reads a sign, or a text in quotes, that belongs to a word.
func (r *shellReader) letter(c, n rune) {
	switch c {
	case '\\':
		r.quoted = true
		r.take(1)
		r.keep()
	case '\'':
		r.take(1)
		r.quote('\'')
	case '"':
		r.take(1)
		r.doubleQuote()
	case '$':
		if n != 0 && (nameSign(n) || strings.ContainsRune("{('\"[", n)) {
			r.dollar(false)
		}
		switch n {
		case '\'':
			r.take(2)
			r.quote('\\')
		case '"':
			r.take(1)
		default:
			r.keep()
		}
	case '`':
		r.out.unsafe, r.word.complex = true, true
		r.take(1)
	case '*', '?', '[':
		if !r.word.glob {
			r.word.glob, r.word.fixed = true, r.text.Len() > 0 && !r.word.variable && !strings.HasPrefix(r.text.String(), "-")
		}
		r.keep()
	case '{':
		r.brace = true
		r.keep()
	default:
		r.keep()
	}
}

// keep puts the next sign into the word as it is.
func (r *shellReader) keep() {
	if r.i < len(r.rs) {
		r.text.WriteRune(r.rs[r.i])
		r.take(1)
	}
}

// quote reads up to the next single quote. escape is the sign that takes the
// next one along: a backslash in $'…', and none in '…', where the closing quote
// itself stands for it.
func (r *shellReader) quote(escape rune) {
	r.quoted = true
	for r.i < len(r.rs) {
		switch r.at(0) {
		case '\'':
			r.take(1)
			return
		case escape:
			r.keep()
		}
		r.keep()
	}
	r.out.unsafe = true
}

func (r *shellReader) doubleQuote() {
	r.quoted = true
	for r.i < len(r.rs) {
		switch c, n := r.at(0), r.at(1); {
		case c == '"':
			r.take(1)
			return
		case c == '\\' && n == '\n':
			r.take(2)
		case c == '\\' && strings.ContainsRune("$`\"\\", n):
			r.take(1)
			r.keep()
		case c == '`':
			r.out.unsafe, r.word.complex = true, true
			r.take(1)
		case c == '$':
			if nameSign(n) || n == '{' || n == '(' || n == '[' {
				r.dollar(true)
			}
			r.keep()
		default:
			r.keep()
		}
	}
	r.out.unsafe = true
}

// nameSign: the sign can stand behind a $ and belong to it.
func nameSign(r rune) bool {
	return nameLetter(r) || strings.ContainsRune("?!#*@$-", r)
}

func nameLetter(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// dollar notes what the expansion that starts here means for the word.
func (r *shellReader) dollar(inQuotes bool) {
	// The home folder is one word that starts with a slash, and so is the
	// current folder in quotes. (Setting one of them is not harmless.)
	rest := r.rs[r.i+1 : min(len(r.rs), r.i+7)]
	is := func(name string) bool {
		if strings.HasPrefix(string(rest), "{"+name+"}") {
			return true
		}
		after, ok := strings.CutPrefix(string(rest), name)
		return ok && (after == "" || !nameSign([]rune(after)[0]) || after[0] == '-' || after[0] == '*')
	}
	if known := is("HOME") || inQuotes && is("PWD"); !known {
		r.word.holds = true
		r.word.variable = r.word.variable || r.text.Len() == 0
		r.word.splits = r.word.splits || !inQuotes
	}
	switch n := r.at(1); n {
	case '{':
		j := 2
		for nameLetter(r.at(j)) {
			j++
		}
		r.word.complex = r.word.complex || r.at(j) != '}' || j == 2
		for r.at(j) != '}' {
			if c := r.at(j); c == 0 || strings.ContainsRune("'\"\\`$\n", c) {
				r.out.unsafe = true
				break
			}
			j++
		}
	case '(':
		r.out.unsafe, r.word.complex = true, true
	case '\'', '"', '[':
		r.word.complex = true
	}
}

func (r *shellReader) redirect() {
	if r.in && !r.quoted && r.redir == redirNone && strings.Trim(r.text.String(), "0123456789") == "" {
		r.dropWord() // the number of a stream
	}
	r.endWord()
	if r.redir != redirNone {
		r.out.unsafe = true // two operators in a row
	}
	c := r.at(0)
	r.take(1)
	if c == '<' {
		r.redir = redirRead
		switch r.at(0) {
		case '<':
			r.take(1)
			if r.at(0) == '<' { // here-string: a word follows
				r.take(1)
			} else {
				r.out.unsafe = true // here-document: its lines are not commands
			}
		case '>': // opens the file for writing, too
			r.take(1)
			r.redir = redirWrite
		case '&':
			r.take(1)
			r.redir = redirDup
		}
		return
	}
	r.redir = redirWrite
	if c == '&' { // &> and &>>
		r.take(1)
		if r.at(0) == '>' {
			r.take(1)
		}
		return
	}
	if n := r.at(0); n == '>' || n == '|' {
		r.take(1)
	}
	if r.at(0) == '&' {
		r.take(1)
		r.redir = redirDup
	}
}

func (r *shellReader) dropWord() {
	r.in, r.quoted, r.brace, r.word = false, false, false, shellWord{}
	r.text.Reset()
}

func (r *shellReader) endWord() {
	if !r.in {
		return
	}
	if r.redir != redirNone {
		if !safeRedirTarget(r.redir, r.part.String()[r.from:]) {
			r.out.unsafe = true
		}
		r.redir = redirNone
	} else {
		w := r.word
		w.text = r.text.String()
		if w.text == "[" { // the program
			w.glob = false
		}
		w.splits = w.splits || r.brace && (strings.Contains(w.text, ",") || strings.Contains(w.text, ".."))
		r.words = append(r.words, w)
	}
	r.dropWord()
}

func (r *shellReader) endCommand() {
	r.endWord()
	if len(r.words) > 0 {
		r.out.commands = append(r.out.commands, r.words)
		r.words = nil
	}
}

func (r *shellReader) endPart() {
	r.endCommand()
	if r.redir != redirNone {
		r.out.unsafe = true // redirection without a target
		r.redir = redirNone
	}
	if p := strings.TrimSpace(r.part.String()); p != "" {
		r.out.parts = append(r.out.parts, p)
	}
	r.part.Reset()
}

type redirection int

const (
	redirNone redirection = iota
	redirRead
	redirWrite
	redirDup
)

// safeRedirTarget reports whether a redirection to a word, as it is written,
// is harmless: reads, /dev/null, and descriptor duplication (>&2, 2>&1, >&-,
// 2>&1-).
func safeRedirTarget(r redirection, w string) bool {
	switch r {
	case redirRead:
		// Bash opens a connection for /dev/tcp/host/port.
		return !strings.ContainsAny(w, "$`{*?[") && !bashSocket.MatchString(noQuotes.Replace(w))
	case redirWrite:
		return w == "/dev/null"
	default:
		return w == "/dev/null" || w == "-" || digits.MatchString(strings.TrimSuffix(w, "-"))
	}
}
