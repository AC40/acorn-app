package channels

import (
	"html"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/approvals"
)

var addrRe = regexp.MustCompile(`[A-Za-z0-9._%+\-=!#$&'*/?^{|}~]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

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

func matchesAddress(addr string, patterns []string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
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
