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

type WebAddresses struct {
	Hosts   []string
	Unclear string
}

func ReadWebAddresses(args json.RawMessage) WebAddresses {
	var a WebAddresses
	if len(bytes.TrimSpace(args)) == 0 {
		return a
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	if err := a.read(dec, plainName); err != nil {
		a.unclear(string(args))
	} else if _, err := dec.Token(); err != io.EOF {
		a.unclear(string(args))
	}
	slices.Sort(a.Hosts)
	a.Hosts = slices.Compact(a.Hosts)
	return a
}

type nameKind int

const (
	plainName nameKind = iota
	siteName
	urlName
)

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
			of := kind
			if v == '{' {
				name, err := dec.Token()
				if err != nil {
					return err
				}
				if of = kindOfName(name.(string)); of == plainName && kind != plainName {
					of = siteName
				}
			}
			if err := a.read(dec, of); err != nil {
				return err
			}
		}
		_, err = dec.Token()
	}
	return err
}

var (
	withScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)
	webScheme  = regexp.MustCompile(`(?i)^https?:`)
	notWeb     = regexp.MustCompile(`(?i)^(mailto|tel|about|urn):`)
)

func (a *WebAddresses) text(s string, kind nameKind) {
	spaces := strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	switch {
	case s == "", notWeb.MatchString(s):
		return
	case kind == plainName && (spaces || !webScheme.MatchString(s)):
		return
	case spaces, strings.Contains(s, `\`):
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
		return
	case webScheme.MatchString(s):
		a.unclear(s)
		return
	case strings.HasPrefix(s, "//"):
		s = s[2:]
	case strings.ContainsAny(s[:1], "/?#"):
		return
	}
	u, err := url.Parse("https://" + s)
	switch {
	case kind == siteName && err != nil && strings.Contains(s, "://"):
		a.unclear(s)
	case kind == siteName:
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
