package channels

import (
	"html"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/mailbox"
)

var (
	receivedLine = regexp.MustCompile(`(?im)^received:`)
	brackets     = regexp.MustCompile(`\([^()]*\)`)
	zohoServer   = regexp.MustCompile(`(?i)^\s*[\w.-]+\.zoho(mail|cloud|mailcloud)?\.(com|eu|in|com\.au|jp|ca|uk|sa)\s*$`)
	dmarcPass    = regexp.MustCompile(`(?i)^\s*dmarc\s*=\s*pass\b.*\sheader\.from\s*=\s*([^\s;]+)`)
)

// senderChecked reports whether Zoho has checked that a mail comes from the
// domain in its From address. Anybody can write a From address, and also a
// line that says "checked": only the lines that Zoho put on top count, above
// the first Received line.
func senderChecked(raw, from string) bool {
	at := receivedLine.FindStringIndex(raw)
	if at == nil {
		return false
	}
	_, domain, _ := strings.Cut(from, "@")
	for _, v := range mailbox.HeaderMap([]byte(raw[:at[0]]))["Authentication-Results"] {
		if strings.Contains(v, `"`) {
			continue // a quoted address of the sender can hold any text
		}
		parts := strings.Split(brackets.ReplaceAllString(v, " "), ";")
		if !zohoServer.MatchString(parts[0]) {
			continue
		}
		for _, p := range parts[1:] {
			if m := dmarcPass.FindStringSubmatch(p); m != nil && strings.EqualFold(m[1], domain) {
				return true
			}
		}
	}
	return false
}

var addrRe = regexp.MustCompile(`[A-Za-z0-9._%+\-=!#$&'*/?^{|}~]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// addressesIn finds the email addresses in header values (lowercase).
func addressesIn(values ...string) []string {
	var out []string
	for _, v := range values {
		v = html.UnescapeString(v)
		if list, err := mail.ParseAddressList(v); err == nil {
			for _, a := range list {
				out = append(out, strings.ToLower(a.Address))
			}
			continue
		}
		for _, m := range addrRe.FindAllString(v, -1) {
			out = append(out, strings.ToLower(strings.Trim(m, ".")))
		}
	}
	return out
}

// matchesAddress reports whether addr matches one of the patterns: an
// address (case-insensitive) or a glob such as "bot+*@example.com".
func matchesAddress(addr string, patterns []string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	// bot+news@example.com also counts as bot@example.com.
	base := addr
	if at := strings.LastIndexByte(addr, '@'); at > 0 {
		if plus := strings.IndexByte(addr[:at], '+'); plus > 0 {
			base = addr[:plus] + addr[at:]
		}
	}
	for _, p := range patterns {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if p == addr || p == base || (strings.ContainsAny(p, "*?") && approvals.Glob(p, addr)) {
			return true
		}
	}
	return false
}

func anyMatches(addrs, patterns []string) bool {
	return slices.ContainsFunc(addrs, func(a string) bool { return matchesAddress(a, patterns) })
}
