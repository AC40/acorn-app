package approvals

import (
	"strings"
	"unicode"
)

type shellLine struct {
	parts    []string
	commands [][]shellWord
	unsafe   bool
}

type shellWord struct {
	text            string
	complex         bool
	splits          bool
	glob, fixed     bool
	variable, holds bool
}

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

	part  strings.Builder
	words []shellWord
	redir redirection

	in, quoted, brace bool
	from              int
	word              shellWord
	text              strings.Builder
}

func (r *shellReader) at(n int) rune {
	if r.i+n < len(r.rs) {
		return r.rs[r.i+n]
	}
	return 0
}

func (r *shellReader) take(n int) {
	for ; n > 0 && r.i < len(r.rs); n-- {
		r.part.WriteRune(r.rs[r.i])
		r.i++
	}
}

func (r *shellReader) next() {
	switch c, n := r.at(0), r.at(1); {
	case c == '\\' && n == '\n':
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
	case c == '(', c == ')':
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

func (r *shellReader) keep() {
	if r.i < len(r.rs) {
		r.text.WriteRune(r.rs[r.i])
		r.take(1)
	}
}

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

func nameSign(r rune) bool {
	return nameLetter(r) || strings.ContainsRune("?!#*@$-", r)
}

func nameLetter(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

func (r *shellReader) dollar(inQuotes bool) {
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
		r.dropWord()
	}
	r.endWord()
	if r.redir != redirNone {
		r.out.unsafe = true
	}
	c := r.at(0)
	r.take(1)
	if c == '<' {
		r.redir = redirRead
		switch r.at(0) {
		case '<':
			r.take(1)
			if r.at(0) == '<' {
				r.take(1)
			} else {
				r.out.unsafe = true
			}
		case '>':
			r.take(1)
			r.redir = redirWrite
		case '&':
			r.take(1)
			r.redir = redirDup
		}
		return
	}
	r.redir = redirWrite
	if c == '&' {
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
		if w.text == "[" {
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
		r.out.unsafe = true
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

func safeRedirTarget(r redirection, w string) bool {
	switch r {
	case redirRead:
		return !strings.ContainsAny(w, "$`{*?[") && !bashSocket.MatchString(noQuotes.Replace(w))
	case redirWrite:
		return w == "/dev/null"
	default:
		return w == "/dev/null" || w == "-" || digits.MatchString(strings.TrimSuffix(w, "-"))
	}
}
