package diag

import (
	"fmt"
	"log/slog"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// shown are the keys of log lines whose values may be read by others. It is a
// list of what is allowed, not of what is secret: a key somebody adds later
// stays hidden until it is looked at.
var shown = map[string]bool{
	// what went wrong
	"err": true, "error": true, "panic": true, "reason": true,
	// which one: only the end of an id is shown
	"id": true, "bot": true, "task": true, "turn": true, "item": true, "routine": true, "meeting": true, "channel": true,
	"account": true, "work": true, "request": true, "safety": true,
	// words and numbers of the program
	"agent": true, "model": true, "brain": true, "kind": true, "type": true, "state": true, "status": true, "code": true, "cause": true,
	"trigger": true, "method": true, "route": true, "version": true, "from": true, "to": true, "bytes": true, "ms": true, "times": true, "detailed": true,
}

// ids are the keys that hold an id and nothing else.
var ids = map[string]bool{"id": true, "bot": true, "task": true, "turn": true, "item": true, "routine": true, "meeting": true,
	"channel": true, "account": true, "work": true, "safety": true}

// maxValue bounds one value: an error can hold a whole answer.
const maxValue = 300

// The order matters: what stands in quotes goes first, because it can hold
// everything else.
var private = []struct {
	find *regexp.Regexp
	put  func(found string) string
}{
	{regexp.MustCompile(`\[secret:[^\]]*\]`), always("[secret]")}, // the name of a secret is private, too
	{regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"?|`[^`]*`?|“[^”]*”?|«[^»]*»?|(?:^|[\\s(=:\\[])'[^']*'?"), always(" […]")},
	{regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S*`), always("[address]")},
	{regexp.MustCompile(`\S+@[\w-]+(?:\.[\w-]+)*`), always("[address]")},
	// A path can hold spaces: it ends where Go ends it, at a colon.
	{regexp.MustCompile(`(?:^|[\s(=:,\[])(?:~|[A-Za-z]:)?[/\\][^\s/\\:,;)\]][^:,;)\]\n]*`), always(" [path]")},
	{regexp.MustCompile(`\b[0-9a-zA-Z_+/=-]{20,}\b`), longToken},
	// A computer at home has a name without a dot. Go says it in these places.
	{regexp.MustCompile(`\blookup [^\s:]+`), always("lookup [name]")},
	{regexp.MustCompile(`\bvalid for [^\n]+`), always("valid for [name]")},
	{regexp.MustCompile(`\[[^\[\]\s]+\]:\d+`), always("[address]")}, // only an address needs these brackets
	{regexp.MustCompile(`[0-9A-Fa-f.]*:[0-9A-Fa-f.]*:[0-9A-Fa-f.:]*(?:%\w+)?`), addressV6},
	{regexp.MustCompile(`(?i)\b(?:[0-9a-f]{1,4}:){3,}[0-9a-f]{1,4}\b`), always("[address]")}, // of a network card
	{regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`), always("[address]")},
	{regexp.MustCompile(`(?i)\b[\w-]+(?:\.[\w-]+)*\.[a-z][\w-]*\b(?::\d+)?`), always("[name]")},
	{regexp.MustCompile(`\blocalhost(?::\d+)?\b`), always("[address]")},
	{regexp.MustCompile(`\+?\b\d[\d ()/-]{5,}\d\b`), always("[number]")},
	{regexp.MustCompile(`\s+`), always(" ")},
}

func always(put string) func(string) string { return func(string) string { return put } }

// maxWord is the longest word that is no key.
const maxWord = 19

// longToken: a key looks like a long word. With a slash in it, it can also be
// the name of a model or of a type, but those do not mix large and small
// letters with digits, and each part of them is short.
func longToken(s string) string {
	if strings.ContainsAny(s, "0123456789") && strings.ToLower(s) != s && strings.ToUpper(s) != s {
		return "[removed]"
	}
	parts := strings.Split(s, "/")
	for i, p := range parts {
		if len(p) > maxWord {
			parts[i] = "[removed]"
		}
	}
	return strings.Join(parts, "/")
}

// addressV6 leaves a clock time as it is: that is no address. A dot or a colon
// of the sentence can stand on both sides of an address.
func addressV6(s string) string {
	first := len(s) - len(strings.TrimLeft(s, ".:"))
	last := len(strings.TrimRight(s, ".:"))
	for i := 0; i <= first; i++ {
		for j := len(s); j >= max(i, last); j-- {
			if _, err := netip.ParseAddr(s[i:j]); err == nil {
				return s[:i] + "[address]" + s[j:]
			}
		}
	}
	return s
}

var (
	ulid  = regexp.MustCompile(`\b[0-7][0-9A-HJKMNP-TV-Z]{25}\b`)
	idEnd = regexp.MustCompile(`^#[0-9A-Z]{6}$`)
	asID  = regexp.MustCompile(`^(?:\d{8}-\d{6}-\w+)$`) // a backup: its time and kind
)

// Cleaner takes out what is private.
type Cleaner struct {
	secrets func(string) string
	names   *regexp.Regexp
}

// NewCleaner: secrets replaces the values of secrets; names are words of this
// server that nobody else must see (its host, its user, its bots).
func NewCleaner(secrets func(string) string, names []string) *Cleaner {
	c := &Cleaner{secrets: secrets}
	var parts []string
	for _, n := range names {
		if n = strings.TrimSpace(n); len([]rune(n)) >= 3 {
			parts = append(parts, regexp.QuoteMeta(n))
		}
	}
	// The longest first: a name can begin with another name.
	slices.SortStableFunc(parts, func(a, b string) int { return len(b) - len(a) })
	if len(parts) > 0 {
		// Letters of any script count as a part of a word; \b knows only ASCII.
		c.names = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])(?:` + strings.Join(parts, "|") + `)($|[^\p{L}\p{N}])`)
	}
	return c
}

// Text cleans text the program or somebody else has written.
func (c *Cleaner) Text(s string) string {
	if c.secrets != nil {
		s = c.secrets(s)
	}
	s = ulid.ReplaceAllStringFunc(s, func(id string) string { return "#" + id[len(id)-6:] })
	for _, p := range private {
		s = p.find.ReplaceAllStringFunc(s, p.put)
	}
	if c.names != nil {
		// Twice: two names side by side share the space between them.
		s = c.names.ReplaceAllString(s, "${1}[name]${2}")
		s = c.names.ReplaceAllString(s, "${1}[name]${2}")
	}
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxValue {
		s = string(r[:maxValue]) + "…"
	}
	return s
}

func (c *Cleaner) value(a slog.Attr) string {
	switch {
	case !shown[a.Key]:
		return "[hidden]"
	case a.Value.Kind() != slog.KindString:
		return a.Value.String()
	case a.Key == "route": // a pattern of this program
		return a.Value.String()
	}
	raw := a.Value.String()
	if ids[a.Key] {
		if s := c.Text(raw); idEnd.MatchString(s) {
			return s
		} else if asID.MatchString(raw) {
			return raw
		}
		return "[hidden]"
	}
	return c.Text(raw)
}

// line is a cleaned line of the log.
func (c *Cleaner) line(e entry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s", e.at.UTC().Format("01-02 15:04:05"), e.level, c.Text(e.msg))
	for _, a := range e.attrs {
		if a.Value.Kind() == slog.KindString && a.Value.String() == "" {
			continue
		}
		fmt.Fprintf(&b, " %s=%s", a.Key, c.value(a))
	}
	return b.String()
}
