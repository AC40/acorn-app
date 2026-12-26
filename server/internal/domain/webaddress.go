package domain

import (
	"bytes"
	"encoding/json"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// WebAddresses are the websites that the arguments of a tool name.
type WebAddresses struct {
	// Hosts are their names, sorted.
	Hosts []string
	// Unclear is a value that stands where an address belongs and that nobody
	// can read as one, "" when there is none. Whoever has to know where a call
	// goes refuses it.
	Unclear string
}

// ReadWebAddresses looks through all arguments of a tool, however deep: each
// value that is a web address as a whole counts, and under a name that is about
// addresses ("startUrls", "page_url", "website") also one without https://. A
// text with an address in it does not count.
func ReadWebAddresses(args json.RawMessage) WebAddresses {
	var a WebAddresses
	if len(bytes.TrimSpace(args)) == 0 {
		return a
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	// Read piece by piece and not into a map: of two values with the same name
	// a map keeps one, and the program that gets the call may take the other.
	if err := a.read(dec, plainName); err != nil {
		a.unclear(string(args))
	} else if _, err := dec.Token(); err != io.EOF {
		a.unclear(string(args))
	}
	slices.Sort(a.Hosts)
	a.Hosts = slices.Compact(a.Hosts)
	return a
}

// nameKind says what the name of an argument promises about its value.
type nameKind int

const (
	plainName nameKind = iota
	siteName           // often a website: "website", "page", "domain"
	urlName            // always an address: "url", "href"
)

// siteNames leaves out "domains": a search tool names there where it looks, and
// opens none of them.
var siteNames = []string{"link", "links", "website", "websites", "site", "page", "address", "domain", "host", "hostname", "origin"}

func kindOfName(name string) nameKind {
	words := nameWords(name)
	for _, w := range words {
		w = strings.TrimSuffix(w, "s")
		if strings.HasSuffix(w, "url") || strings.HasSuffix(w, "uri") || strings.HasSuffix(w, "href") {
			return urlName
		}
	}
	if len(words) > 0 && slices.Contains(siteNames, words[len(words)-1]) {
		return siteName
	}
	return plainName
}

// nameWords splits "startUrls", "page_url" and "Target-URL" into small words.
func nameWords(name string) []string {
	var b strings.Builder
	small := false
	for _, r := range name {
		if unicode.IsUpper(r) && small {
			b.WriteByte(' ')
		}
		small = unicode.IsLower(r) || unicode.IsDigit(r)
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			r = ' '
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.Fields(b.String())
}

// read takes the next value of dec, which stands under a name of that kind.
func (a *WebAddresses) read(dec *json.Decoder, kind nameKind) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch v := tok.(type) {
	case string:
		a.text(strings.TrimSpace(v), kind)
	case json.Delim:
		for dec.More() {
			of := kind // a list holds more of the same
			if v == '{' {
				name, err := dec.Token()
				if err != nil {
					return err
				}
				if of = kindOfName(name.(string)); of == plainName && kind != plainName {
					of = siteName // {"url": {"value": "example.com"}}
				}
			}
			if err := a.read(dec, of); err != nil {
				return err
			}
		}
		_, err = dec.Token() // the end of the list or the object
	}
	return err
}

var (
	withScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)
	webScheme  = regexp.MustCompile(`(?i)^https?:`)
	// notWeb are addresses that open no website.
	notWeb = regexp.MustCompile(`(?i)^(mailto|tel|about|urn):`)
)

func (a *WebAddresses) text(s string, kind nameKind) {
	spaces := strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	switch {
	case s == "", notWeb.MatchString(s):
		return
	case kind == plainName && (spaces || !webScheme.MatchString(s)):
		return
	case spaces, strings.Contains(s, `\`): // two addresses, or one that each program reads in its own way
		if kind == urlName || webScheme.MatchString(s) {
			a.unclear(s)
		}
		return
	case withScheme.MatchString(s):
		u, err := url.Parse(s)
		switch {
		case err != nil:
			a.unclear(s)
		case webScheme.MatchString(s) && u.Hostname() == "":
			a.unclear(s)
		case webScheme.MatchString(s) || strings.ContainsAny(u.Hostname(), ".:"):
			a.Hosts = append(a.Hosts, u.Hostname())
		}
		return // "notion://page/1" is a thing of the program itself
	case webScheme.MatchString(s): // "https:example.com": some browsers open it
		a.unclear(s)
		return
	case strings.HasPrefix(s, "//"):
		s = s[2:]
	case strings.ContainsAny(s[:1], "/?#"):
		return // a path of the program's own website
	}
	u, err := url.Parse("https://" + s)
	switch {
	case kind == siteName && err != nil && strings.Contains(s, "://"): // "view-source:https://example.com"
		a.unclear(s)
	case kind == siteName:
		// "Main street 5" and "ann@example.com" are no websites.
		if err != nil || u.User != nil {
			return
		}
		_, named := CleanHost(u.Hostname())
		if _, err := netip.ParseAddr(u.Hostname()); named || err == nil {
			a.Hosts = append(a.Hosts, u.Hostname())
		}
	case err != nil || u.Hostname() == "":
		a.unclear(s)
	default:
		a.Hosts = append(a.Hosts, u.Hostname())
	}
}

func (a *WebAddresses) unclear(s string) {
	if a.Unclear == "" {
		a.Unclear = Truncate(s, 200)
	}
}
