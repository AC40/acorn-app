package diag

import (
	"fmt"
	"log/slog"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

type showing int

const (
	hidden showing = iota
	cleanedText
	onlyIDEnd
)

var showingOf = map[string]showing{
	"id": onlyIDEnd, "bot": onlyIDEnd, "task": onlyIDEnd, "turn": onlyIDEnd, "item": onlyIDEnd, "routine": onlyIDEnd,
	"meeting": onlyIDEnd, "channel": onlyIDEnd, "account": onlyIDEnd, "work": onlyIDEnd, "safety": onlyIDEnd,
	"err": cleanedText, "error": cleanedText, "panic": cleanedText, "reason": cleanedText,
	"request": cleanedText, "agent": cleanedText, "model": cleanedText, "brain": cleanedText, "kind": cleanedText, "type": cleanedText, "state": cleanedText, "status": cleanedText, "code": cleanedText, "cause": cleanedText,
	"trigger": cleanedText, "method": cleanedText, "route": cleanedText, "version": cleanedText, "from": cleanedText, "to": cleanedText, "bytes": cleanedText, "ms": cleanedText, "times": cleanedText, "detailed": cleanedText,
}

const maxValue = 300

var private = []struct {
	find *regexp.Regexp
	put  func(found string) string
}{
	{regexp.MustCompile(`\[secret:[^\]]*\]`), always("[secret]")},
	{regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"?|`[^`]*`?|“[^”]*”?|«[^»]*»?|(?:^|[\\s(=:\\[])'[^']*'?"), always(" […]")},
	{regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S*`), always("[address]")},
	{regexp.MustCompile(`\S+@[\w-]+(?:\.[\w-]+)*`), always("[address]")},
	{regexp.MustCompile(`(?:^|[\s(=:,\[])(?:~|[A-Za-z]:)?[/\\][^\s/\\:,;)\]][^:,;)\]\n]*`), always(" [path]")},
	{regexp.MustCompile(`\b[0-9a-zA-Z_+/=-]{20,}\b`), longToken},
	{regexp.MustCompile(`\blookup [^\s:]+`), always("lookup [name]")},
	{regexp.MustCompile(`\bvalid for [^\n]+`), always("valid for [name]")},
	{regexp.MustCompile(`\[[^\[\]\s]+\]:\d+`), always("[address]")},
	{regexp.MustCompile(`[0-9A-Fa-f.]*:[0-9A-Fa-f.]*:[0-9A-Fa-f.:]*(?:%\w+)?`), addressV6},
	{regexp.MustCompile(`(?i)\b(?:[0-9a-f]{1,4}:){3,}[0-9a-f]{1,4}\b`), always("[address]")},
	{regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`), always("[address]")},
	{regexp.MustCompile(`(?i)\b[\w-]+(?:\.[\w-]+)*\.[a-z][\w-]*\b(?::\d+)?`), always("[name]")},
	{regexp.MustCompile(`\blocalhost(?::\d+)?\b`), always("[address]")},
	{regexp.MustCompile(`\+?\b\d[\d ()/-]{5,}\d\b`), always("[number]")},
	{regexp.MustCompile(`\s+`), always(" ")},
}

func always(put string) func(string) string { return func(string) string { return put } }

const maxWord = 19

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
	asID  = regexp.MustCompile(`^(?:\d{8}-\d{6}-\w+)$`)
)

type Cleaner struct {
	secrets func(string) string
	names   *regexp.Regexp
}

func NewCleaner(secrets func(string) string, names []string) *Cleaner {
	c := &Cleaner{secrets: secrets}
	var parts []string
	for _, n := range names {
		if n = strings.TrimSpace(n); len([]rune(n)) >= 3 {
			parts = append(parts, regexp.QuoteMeta(n))
		}
	}
	slices.SortStableFunc(parts, func(a, b string) int { return len(b) - len(a) })
	if len(parts) > 0 {
		// Letters of any script count as a part of a word; \b knows only ASCII.
		c.names = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])(?:` + strings.Join(parts, "|") + `)($|[^\p{L}\p{N}])`)
	}
	return c
}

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
	case showingOf[a.Key] == hidden:
		return "[hidden]"
	case a.Value.Kind() != slog.KindString:
		return a.Value.String()
	case a.Key == "route":
		return a.Value.String()
	}
	raw := a.Value.String()
	if showingOf[a.Key] == onlyIDEnd {
		if s := c.Text(raw); idEnd.MatchString(s) {
			return s
		} else if asID.MatchString(raw) {
			return raw
		}
		return "[hidden]"
	}
	return c.Text(raw)
}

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
