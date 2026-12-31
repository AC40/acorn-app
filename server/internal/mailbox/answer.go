package mailbox

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/emersion/go-imap"
)

const (
	maxNesting = 200
	maxSection = 1000
)

type literal struct {
	size   int64
	pieces [][]byte
}

type valueKind int

const (
	valueText valueKind = iota
	valueNil
	valueList
	valueLiteral
)

type value struct {
	kind valueKind
	text string
}
type answer struct {
	in       []byte
	at       int
	literals []literal
	code     bool

	done   [][]byte
	out    []byte
	head   []value
	count  int
	most   int
	badKey bool
}

func (a *answer) write() ([][]byte, error) {
	a.out = append(a.out, "* "...)
	sound := a.values(0, 0)
	if a.count > a.most {
		return nil, errTooMuch
	}
	if !sound || !a.useful() {
		return nil, nil
	}
	return append(a.done, append(a.out, "\r\n"...)), nil
}

func writeStatus(tag, kind string, text []byte) []byte {
	head := tag + " " + kind + " "
	text = bytes.TrimLeft(text, " ")
	if !bytes.HasPrefix(text, []byte("[")) {
		return slicesOf(head, text, "\r\n")
	}
	a := &answer{in: text[1:], code: true, most: maxValues}
	a.out = append(a.out, "["...)
	if !a.values(']', 0) || len(a.head) == 0 || a.head[0].kind != valueText || a.head[0].text == "" {
		return slicesOf(head+" ", text, "\r\n")
	}
	return slicesOf(head+string(a.out)+"] ", bytes.TrimLeft(text[1+a.at:], " "), "\r\n")
}

func (a *answer) values(end byte, depth int) bool {
	for i := 0; ; i++ {
		for a.at < len(a.in) && a.in[a.at] == ' ' {
			a.at++
		}
		if a.at == len(a.in) {
			return end == 0
		}
		c := a.in[a.at]
		if end != 0 && c == end {
			a.at++
			return true
		}
		if i > 0 {
			a.out = append(a.out, ' ')
		}
		v, ok := a.value(c, depth)
		if !ok {
			return false
		}
		if depth == 0 && len(a.head) < 4 {
			a.head = append(a.head, v)
		}
		if depth == 1 && i%2 == 0 && v.kind == valueText && !soundKey(v.text) {
			a.badKey = true
		}
	}
}

func (a *answer) value(c byte, depth int) (v value, ok bool) {
	if a.count++; a.count > a.most {
		return v, false
	}
	switch c {
	case ')', '\r', '\n':
		return v, false
	case '(':
		if depth >= maxNesting {
			return v, false
		}
		a.at++
		a.out = append(a.out, '(')
		ok = a.values(')', depth+1)
		a.out = append(a.out, ')')
		return value{kind: valueList}, ok
	case '{':
		return value{kind: valueLiteral}, a.literal()
	case '"':
		v.text, ok = a.quoted()
	default:
		if v.text, ok = a.atom(); v.text == "NIL" {
			a.out = append(a.out, v.text...)
			return value{kind: valueNil}, ok
		}
	}
	a.quote(v.text)
	return v, ok
}

func (a *answer) quote(s string) {
	a.out = append(a.out, '"')
	for i := range len(s) {
		if s[i] == '"' || s[i] == '\\' {
			a.out = append(a.out, '\\')
		}
		a.out = append(a.out, s[i])
	}
	a.out = append(a.out, '"')
}

func (a *answer) literal() bool {
	line, _, more := bytes.Cut(a.in[a.at:], []byte("\n"))
	_, start, ok := literalAtEnd(line)
	if !more || !ok || start != 0 || len(a.literals) == 0 {
		return false
	}
	l := a.literals[0]
	a.at, a.literals = a.at+len(line)+1, a.literals[1:]
	a.out = append(strconv.AppendInt(append(a.out, '{'), l.size, 10), "}\r\n"...)
	a.done = append(append(a.done, a.out), l.pieces...)
	a.out = nil
	return true
}

func (a *answer) quoted() (string, bool) {
	var b strings.Builder
	for a.at++; a.at < len(a.in); a.at++ {
		c := a.in[a.at]
		switch c {
		case '"':
			a.at++
			return b.String(), true
		case '\r', '\n':
			return "", false
		case '\\':
			if a.at+1 < len(a.in) && (a.in[a.at+1] == '"' || a.in[a.at+1] == '\\') {
				a.at++
				c = a.in[a.at]
			}
		}
		b.WriteByte(c)
	}
	return "", false
}

func (a *answer) atom() (string, bool) {
	start, open := a.at, 0
	for ; a.at < len(a.in); a.at++ {
		switch c := a.in[a.at]; {
		case c == '\r' || c == '\n':
			return "", false
		case open > 0 && c == ']':
			open--
		case c == '[' && (open > 0 || a.code || namesSection(a.in[start:a.at])):
			open++
		case open > 0:
		case c == ' ' || c == '(' || c == ')' || c == ']' && a.code:
			return string(a.in[start:a.at]), a.at > start
		}
	}
	return string(a.in[start:]), open == 0
}

func namesSection(word []byte) bool {
	return bytes.EqualFold(word, []byte("BODY")) || bytes.EqualFold(word, []byte("BODY.PEEK")) || bytes.EqualFold(word, []byte("BINARY"))
}

var sectionName = regexp.MustCompile(`^[^\[\]{}]*\[[^\[\]{}]*\][^\[\]{}]*$`)

func soundKey(key string) bool {
	return !strings.ContainsAny(key, "[]") || len(key) <= maxSection && sectionName.MatchString(key)
}

func (a *answer) useful() bool {
	is := func(i int, k valueKind) bool { return i < len(a.head) && a.head[i].kind == k }
	if !is(0, valueText) {
		return false
	}
	if _, err := imap.ParseNumber(a.head[0].text); err == nil {
		if !is(1, valueText) {
			return false
		}
		switch strings.ToUpper(a.head[1].text) {
		case "EXISTS", "RECENT", "EXPUNGE":
			return true
		case "FETCH":
			return is(2, valueList) && !a.badKey
		}
		return false
	}
	switch strings.ToUpper(a.head[0].text) {
	case "CAPABILITY", "SEARCH":
		return true
	case "FLAGS":
		return is(1, valueList)
	case "LIST":
		return is(1, valueList) && (is(3, valueText) || is(3, valueLiteral))
	}
	return false
}

func literalAtEnd(line []byte) (size int64, start int, ok bool) {
	if !bytes.HasSuffix(line, []byte("}")) {
		return 0, 0, false
	}
	start = bytes.LastIndexByte(line, '{')
	if start < 0 {
		return 0, 0, false
	}
	digits := strings.TrimSuffix(string(line[start+1:len(line)-1]), "+")
	n, err := strconv.ParseUint(digits, 10, 62)
	return int64(n), start, err == nil
}
