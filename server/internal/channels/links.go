package channels

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

type link struct {
	label       string
	destination string
	end         int
}

var (
	schemeRe    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]+:\S`)
	linkTitleRe = regexp.MustCompile(`^(.*\S)\s+(?:"[^"]*"|'[^']*'|\([^()]*\))$`)
	spacesRe    = regexp.MustCompile(`\s`)
)

func parseLink(r []rune, i int) (link, bool) {
	closing := closingBracket(r, i)
	if closing < 0 || closing+1 >= len(r) || r[closing+1] != '(' {
		return link{}, false
	}
	destination, end, ok := parseDestination(r, closing+2)
	if !ok {
		return link{}, false
	}
	return link{label: strings.TrimSpace(string(r[i+1 : closing])), destination: destination, end: end}, true
}

func (l link) telegram() string {
	if address, ok := mailAddress(l.destination); ok {
		return l.withMailAddress(address)
	}
	if !telegramOpens(l.destination) {
		return l.labelHTML()
	}
	href := spacesRe.ReplaceAllString(l.destination, "%20")
	return `<a href="` + html.EscapeString(href) + `">` + l.labelHTML() + "</a>"
}

func (l link) labelHTML() string {
	if l.label == "" {
		return html.EscapeString(l.destination)
	}
	return formatInline(l.label, true)
}

func (l link) withMailAddress(address string) string {
	if l.label == "" || strings.Contains(strings.ToLower(l.label), strings.ToLower(address)) {
		return html.EscapeString(address)
	}
	return l.labelHTML() + " (" + html.EscapeString(address) + ")"
}

func telegramOpens(destination string) bool {
	d := strings.ToLower(destination)
	return strings.HasPrefix(d, "https://") || strings.HasPrefix(d, "http://") || strings.HasPrefix(d, "tg://")
}

func mailAddress(destination string) (string, bool) {
	scheme, rest, _ := strings.Cut(destination, ":")
	if !strings.EqualFold(scheme, "mailto") {
		return "", false
	}
	address, _, _ := strings.Cut(rest, "?")
	if decoded, err := url.PathUnescape(address); err == nil {
		address = decoded
	}
	return address, strings.Contains(address, "@")
}

func parseDestination(r []rune, start int) (destination string, end int, ok bool) {
	balanced, first := closingParens(r, start)
	spaced := ""
	for _, closing := range []int{balanced, first} {
		if closing < 0 {
			continue
		}
		d := cleanDestination(string(r[start:closing]))
		if !schemeRe.MatchString(d) {
			continue
		}
		if !spacesRe.MatchString(d) {
			return d, closing + 1, true
		}
		if spaced == "" {
			spaced, end = d, closing+1
		}
	}
	return spaced, end, spaced != ""
}

func endOfDestination(r []rune, closingBracket int) (int, bool) {
	start := closingBracket + 2
	if start >= len(r) || r[closingBracket] != ']' || r[start-1] != '(' || unicode.IsSpace(r[start]) {
		return 0, false
	}
	_, end, ok := parseDestination(r, start)
	return end, ok
}

func cleanDestination(s string) string {
	s = strings.TrimSpace(s)
	if m := linkTitleRe.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
		s = s[1 : len(s)-1]
	}
	return unescapeParens.Replace(s)
}

var unescapeParens = strings.NewReplacer(`\(`, "(", `\)`, ")", `\_`, "_", `\*`, "*", `\&`, "&")

func closingParens(r []rune, start int) (balanced, first int) {
	first = -1
	depth := 0
	for j := start; j < len(r); j++ {
		switch r[j] {
		case '\\':
			j++
		case '(':
			depth++
		case ')':
			if first < 0 {
				first = j
			}
			if depth == 0 {
				return j, first
			}
			depth--
		}
	}
	return -1, first
}

func closingBracket(r []rune, open int) int {
	depth := 0
	for j := open; j < len(r); j++ {
		switch r[j] {
		case '\\':
			j++
		case '`':
			n := run(r, j, '`')
			if end := findRun(r, j+n, '`', n); end >= 0 {
				j = end + n - 1
			} else {
				j += n - 1
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func beforeCutLink(r []rune, cut int) int {
	for i := 0; i < cut; i++ {
		if r[i] != '[' {
			continue
		}
		l, ok := parseLink(r, i)
		if !ok {
			continue
		}
		if l.end > cut && strings.TrimFunc(string(r[:i]), unicode.IsSpace) != "" {
			return i
		}
		i = l.end - 1
	}
	return cut
}
