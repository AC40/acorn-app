package botfile

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// Kinds of private things in a text.
const (
	KindSecret  = "secret"
	KindMail    = "mail"
	KindPhone   = "phone"
	KindAddress = "address"
	KindServer  = "server"
)

// rule finds one kind of private thing. The last group of re is the thing.
type rule struct {
	kind string
	re   *regexp.Regexp
	is   func(string) bool // nil = always
}

// keyShapes are secrets that are known by their form; they are never an
// accident, so they are looked for in the files of skills too.
var keyShapes = []rule{
	{KindSecret, regexp.MustCompile(`(-----BEGIN [A-Z ]*PRIVATE KEY-----(?s:.*?)(?:-----END [A-Z ]*PRIVATE KEY-----|\z))`), nil},
	{KindSecret, regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|glpat-[\w-]{16,}|xox[abeprs]-[\w-]{10,}|AKIA[0-9A-Z]{16}|AIza[\w-]{30,}|lin_api_\w{20,}|(?:sk|rk|pk)_live_\w{16,}|eyJ[\w-]{10,}\.[\w-]{10,}\.[\w-]{5,})`), nil},
	{KindSecret, regexp.MustCompile(`://[^/\s:@]+:([^/\s@]{3,})@`), nil},
}

var privateRules = append(keyShapes[:len(keyShapes):len(keyShapes)],
	rule{KindSecret, regexp.MustCompile(`(?i)[?&][\w-]*(?:token|key|sig|signature|secret|password|auth|code)=([^&\s"'<>)]{6,})`), nil},
	rule{KindSecret, regexp.MustCompile("(?i)(?:password|passwort|kennwort|passcode|passphrase|pin|token|api[ _-]?key|secret|schlüssel)[\"'`*]*\\s*(?:is|ist|lautet|:|=)\\s*[\"'“„`*]*([^\\s\"'”“`,;]{4,})"), looksRandom},
	rule{KindSecret, regexp.MustCompile(`([A-Za-z0-9+_=-]{32,})`), mixed},
	rule{KindMail, regexp.MustCompile(`([\p{L}0-9._%+-]+@[\p{L}0-9-]+(?:\.[\p{L}0-9-]+)*\.\p{L}{2,})`), nil},
	rule{KindServer, regexp.MustCompile(`(?i)\b((?:[a-z0-9-]+\.)+(?:ts\.net|fritz\.box|local|internal|lan|home\.arpa)(?::\d+)?)\b`), nil},
	rule{KindServer, regexp.MustCompile(`\b((?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)(?::\d+)?)\b`), nil},
	rule{KindPhone, regexp.MustCompile(`(?:^|[^\p{L}\d.+])((?:\+|00)[1-9][\d ()/.-]{6,}\d|0\d{2,5}[ /-]{1,3}\d[\d /-]{3,}\d)`), func(s string) bool { return digits(s) >= 8 && digits(s) <= 15 }},
	rule{KindAddress, regexp.MustCompile(`(?:^|[^\p{L}])(\p{Lu}[\p{L}.-]*(?:straße|strasse|str\.|weg|platz|allee|gasse|ring|damm|ufer|chaussee)\s+\d{1,4}\s?[a-z]?)(?:$|[^\p{L}\d])`), nil},
	rule{KindAddress, regexp.MustCompile(`(?:^|[^\p{L}])((?:\p{Lu}[\p{L}-]*\s+){1,2}(?:Straße|Strasse|Str\.|Weg|Platz|Allee|Gasse|Ring|Damm|Ufer)\s+\d{1,4}\s?[a-z]?)(?:$|[^\p{L}\d])`), nil},
	rule{KindAddress, regexp.MustCompile(`(?:^|[^\p{L}\d])(\d{1,5}\s+(?:\p{Lu}[\p{L}'.-]*\s+){1,3}(?:Street|St|Avenue|Ave|Road|Rd|Lane|Ln|Drive|Dr|Boulevard|Blvd|Court|Ct|Square|Terrace))(?:$|[^\p{L}])`), nil},
)

func digits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// looksRandom tells "hunter2" from "stored in the vault". A reference to a
// stored secret is what the text should have.
func looksRandom(s string) bool {
	if strings.HasPrefix(s, "{{") || strings.HasPrefix(s, "$") || strings.HasPrefix(s, "[") || strings.HasPrefix(s, "<") {
		return false
	}
	s = strings.TrimRight(s, ".!?)*")
	return len(s) >= 4 && strings.ContainsFunc(s, func(r rune) bool { return unicode.IsDigit(r) || strings.ContainsRune("!#$%&*?@^~+", r) })
}

// mixed: letters and digits in no order a word or a name has.
func mixed(s string) bool {
	return digits(s) >= 4 && strings.ContainsFunc(s, unicode.IsLetter) && strings.Count(s, "-") < 6
}

// placeholders stand where something was taken out.
var placeholders = map[string]string{
	KindSecret: "[secret]", KindMail: "[mail address]", KindPhone: "[phone number]", KindAddress: "[address]", KindServer: "[server address]",
}

type hit struct{ kind, text string }

// inspect returns the text without what the rules find, and what that is.
func inspect(text string, rules []rule) (string, []hit) {
	var hits []hit
	for _, r := range rules {
		var b strings.Builder
		at := 0
		for _, m := range r.re.FindAllStringSubmatchIndex(text, -1) {
			from, to := m[len(m)-2], m[len(m)-1]
			if from < at || r.is != nil && !r.is(text[from:to]) {
				continue
			}
			hits = append(hits, hit{r.kind, text[from:to]})
			b.WriteString(text[at:from])
			b.WriteString(placeholders[r.kind])
			at = to
		}
		if at > 0 {
			text = b.String() + text[at:]
		}
	}
	return text, hits
}

// shown is a hit as it may be sent to a client: a secret only by its start.
func (h hit) shown() string {
	s := strings.Join(strings.Fields(h.text), " ")
	if h.kind == KindSecret {
		if strings.HasPrefix(s, "-----BEGIN") {
			return "a private key"
		}
		return domain.Truncate(s, min(4, len([]rune(s))/3))
	}
	return domain.Truncate(s, 80)
}

// lineEnds are the other ways to end a line. They show.
var lineEnds = strings.NewReplacer("\r\n", "\n", "\u2028", "\n", "\u2029", "\n")

// visible takes characters out of a text that do not show: with them a file
// could say more to a bot than the user can read. Persian and the scripts of
// India need one joiner between letters.
func visible(s string) (string, bool) {
	s = lineEnds.Replace(s)
	out := approvals.Unhide(s, func(last, r rune) string {
		joins := r == '\u200c' || r == '\u200d'
		if joins && unicode.In(last, unicode.L, unicode.M) && !unicode.Is(unicode.Latin, last) {
			return string(r)
		}
		return ""
	})
	return out, out != s
}

// HoldsSecret says whether a text looks like it has a password or a key in it.
func HoldsSecret(text string) bool {
	_, hits := inspect(text, privateRules)
	return slices.ContainsFunc(hits, func(h hit) bool { return h.kind == KindSecret })
}
