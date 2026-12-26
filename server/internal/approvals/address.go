package approvals

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Addresses: what they can carry out, and who wrote them.

var longToken = regexp.MustCompile(`[A-Za-z0-9+=_-]{24,}`)

// urlDanger: an address can carry data out. A plain address of a page is
// fine; one with a query, a long code in it, a sign-in or a bare number as
// its host is checked, unless the user wrote this very address.
func urlDanger(raw string, known func(string) bool) string {
	addr, is := webAddress(raw, true)
	if !is {
		return "" // a search, or a tool that does not say where it goes
	}
	raw = addr
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return dangerSends // nobody here knows where it goes
	}
	host := strings.ToLower(u.Hostname())
	if known != nil && known(raw) {
		return ""
	}
	switch {
	case u.User != nil, len(raw) > 200, isAddress(host), strings.Count(host, ".") > 4:
		return dangerSends
	case u.RawQuery != "" && len(u.RawQuery) > 40, carriesCode(u):
		return dangerSends
	}
	return ""
}

var (
	webScheme  = regexp.MustCompile(`(?i)^(https?):[/\\]*`)
	otherPlace = regexp.MustCompile(`(?i)^(ftps?|wss?|gopher|javascript|data|view-source|blob|filesystem|sftp|dict|ldaps?|tftp|smb):`)
	bareHost   = regexp.MustCompile(`(?i)^(\[[0-9a-f:.]+\]|[\p{L}\p{N}_-]+(\.[\p{L}\p{N}_-]+)*\.([\p{L}][\p{L}\p{N}-]+|[0-9]+)\.?)(:[0-9]+)?([/\\?#].*)?$`)
)

// webAddress reads an address as browsers do: "HTTPS:evil.example\a" opens
// https://evil.example/a. bare also takes one that starts with the host. It
// returns the usual spelling, or the text itself when it is an address of
// another kind.
func webAddress(raw string, bare bool) (addr string, is bool) {
	raw = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' }))
	slashes := func(s string) string {
		end := strings.IndexAny(s, "?#")
		if end < 0 {
			end = len(s)
		}
		return strings.ReplaceAll(s[:end], `\`, "/") + s[end:]
	}
	if m := webScheme.FindStringSubmatch(raw); m != nil {
		return strings.ToLower(m[1]) + "://" + slashes(raw[len(m[0]):]), true
	}
	if strings.HasPrefix(slashes(raw), "//") {
		return "https://" + strings.TrimLeft(slashes(raw), "/"), true
	}
	if otherPlace.MatchString(raw) {
		return raw, true
	}
	if bare && bareHost.MatchString(raw) {
		return "https://" + slashes(raw), true
	}
	return "", false
}

// addressKeys are fields that hold an address also when it has no https://.
var addressKeys = regexp.MustCompile(`(?i)(ur[il]s?|href|links?|address(es)?|page|site|website|host|domain|endpoint|target)$`)

// AddressesOf are the pages an action opens, in the usual spelling. Of a
// connection nobody knows which field it opens.
func AddressesOf(req Request) []string {
	var out []string
	add := func(raw string, bare bool) {
		put := func(a string) {
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
		if a, is := webAddress(raw, bare); is {
			if m := bareHost.FindStringSubmatch(raw); m == nil || m[5] != "" || req.Kind == KindFetch || !fileEnd(m[1]) {
				put(a)
			}
			return
		}
		for _, l := range insideText.FindAllString(raw, 20) {
			if a, is := webAddress(strings.TrimRight(l, ".,;:!?)"), false); is {
				put(a)
			}
		}
	}
	if req.Kind == KindFetch {
		add(req.Preview, true)
	} else if req.own() {
		return nil
	}
	var in any
	_ = json.Unmarshal(req.Input, &in)
	var walk func(v any, key string)
	walk = func(v any, key string) {
		switch v := v.(type) {
		case string:
			add(v, addressKeys.MatchString(key))
		case []any:
			for _, x := range v {
				walk(x, key)
			}
		case map[string]any:
			for k, x := range v {
				walk(x, k)
			}
		}
	}
	walk(in, "")
	return out
}

var insideText = regexp.MustCompile(`(?i)https?:[/\\]+[^\s"'<>]+`)

// fileEnd: "offer.md" and "invoice.zip" are files for people, and hosts for a
// browser.
func fileEnd(name string) bool {
	return fileEnds[strings.ToLower(name[strings.LastIndex(name, ".")+1:])]
}

var fileEnds = map[string]bool{"zip": true, "md": true, "mov": true, "sh": true, "py": true, "pl": true, "rs": true, "ps": true, "so": true, "cc": true, "java": true, "doc": true, "pub": true, "bz": true, "gz": true, "ml": true, "mk": true, "mp": true, "ms": true, "tf": true, "st": true, "ts": true, "js": true}

// allStrings joins the texts of an input.
func allStrings(raw json.RawMessage) string {
	var b strings.Builder
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	for {
		t, err := dec.Token()
		if err != nil {
			return b.String()
		}
		if s, ok := t.(string); ok {
			b.WriteString(s + "\n")
		}
	}
}

// carriesCode finds a part that looks like encoded data and not like words.
func carriesCode(u *url.URL) bool {
	for _, tok := range longToken.FindAllString(u.Host+"/"+u.EscapedPath()+"?"+u.RawQuery+"#"+u.Fragment, -1) {
		if looksEncoded(tok) {
			return true
		}
	}
	return false
}

// looksEncoded tells a key or encoded text from words with dashes: few
// separators, and digits mixed with letters or both cases mixed.
func looksEncoded(tok string) bool {
	var digits, upper, lower, seps, switches int
	last := ' '
	for _, r := range tok {
		var kind rune
		switch {
		case r >= '0' && r <= '9':
			digits++
			kind = 'd'
		case r >= 'A' && r <= 'Z':
			upper++
			kind = 'u'
		case r >= 'a' && r <= 'z':
			lower++
			kind = 'l'
		default:
			seps++
			kind = 's'
		}
		if kind != last && kind != 's' {
			switches++
		}
		last = kind
	}
	if seps*8 > len(tok) { // a slug: a-title-like-this
		return false
	}
	return (digits > 3 && digits < len(tok) && switches > 6) || (upper > 3 && lower > 3 && switches > 6)
}

func isAddress(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.Contains(host, ":") {
		return true
	}
	return strings.Trim(host, "0123456789.") == ""
}

// userWrote: the user wrote this very address. Another page of the same host
// is not theirs: the host can be the one that asks for the data, and a word
// of the bot can stand in the address.
func userWrote(address string, info TurnInfo) bool {
	words := append([]string{info.Instructions}, info.UserSaid...)
	if info.JobFrom == "" || info.JobFrom == JobOfUser {
		words = append(words, info.Job)
	}
	return slices.ContainsFunc(words, func(t string) bool { return namesAddress(t, address) })
}

// namesAddress finds an address in a text, also one without https://.
func namesAddress(text, address string) bool {
	want, is := webAddress(address, true)
	if !is {
		return false
	}
	want = sameAddress(want)
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r <= ' ' || strings.ContainsRune("\"<>`“”„‘’|{}", r) }) {
		if i := strings.LastIndex(w, "]("); i >= 0 {
			w = w[i+2:]
		}
		w = strings.TrimLeft(w, "('[*_")
		for range 5 {
			if a, is := webAddress(w, true); is && sameAddress(a) == want {
				if m := bareHost.FindStringSubmatch(w); m == nil || m[5] != "" || !fileEnd(m[1]) { // "offer.md" is a file
					return true
				}
			}
			if w == "" || !strings.ContainsRune(".,;:!?)]'*_", rune(w[len(w)-1])) {
				break
			}
			w = w[:len(w)-1]
		}
	}
	return false
}

// sameAddress is an address with its host in small letters and without a last
// slash.
func sameAddress(a string) string {
	if u, err := url.Parse(a); err == nil {
		u.Host = strings.ToLower(u.Host)
		a = u.String()
	}
	return strings.TrimSuffix(a, "/")
}
