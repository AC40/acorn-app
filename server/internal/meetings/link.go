package meetings

import (
	"net/url"
	"regexp"
	"strings"

	"acorn/internal/domain"
)

// Link is an address of a call.
type Link struct {
	Platform string
	URL      string
}

var linkInText = regexp.MustCompile(`https?://[^\s<>"'\\)\]}]+`)

var meetCode = regexp.MustCompile(`^/(?:[a-z]{3}-[a-z]{4}-[a-z]{3}|lookup/[A-Za-z0-9_-]+)/?$`)

// spokenCode is the part of a Google Meet address that people pass on alone.
var spokenCode = regexp.MustCompile(`^/[a-z]{3}-[a-z]{4}-[a-z]{3}`)

// ParseLink reads one address. ok is false when it is not a call.
func ParseLink(raw string) (Link, bool) {
	raw = strings.TrimRight(strings.TrimSpace(raw), ".,;:!?")
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return Link{}, false
	}
	host, path := strings.ToLower(u.Hostname()), u.Path
	under := func(d string) bool { return host == d || strings.HasSuffix(host, "."+d) }
	link := func(p string) (Link, bool) {
		u.Scheme = "https"
		return Link{p, u.String()}, true
	}
	switch {
	case host == "meet.google.com":
		if meetCode.MatchString(path) {
			return link(domain.PlatformMeet)
		}
	case under("teams.microsoft.com"), under("teams.live.com"), under("teams.microsoft.us"), under("teams.cloud.microsoft"):
		if strings.Contains(path, "/meetup-join/") || strings.HasPrefix(path, "/meet/") || strings.HasPrefix(path, "/l/meeting/") {
			return link(domain.PlatformTeams)
		}
	case under("zoom.us"), under("zoom.com"), under("zoomgov.com"):
		for _, p := range []string{"/j/", "/w/", "/s/", "/my/", "/wc/"} {
			if strings.HasPrefix(path, p) && len(path) > len(p) {
				return link(domain.PlatformZoom)
			}
		}
	case under("webex.com"):
		if strings.Contains(path, "/j.php") || strings.HasPrefix(path, "/meet/") || strings.Contains(path, "/meet/") {
			return link(domain.PlatformWebex)
		}
	case host == "app.cal.com" || host == "cal.com" || host == "meet.cal.com":
		if strings.HasPrefix(path, "/video/") && len(path) > len("/video/") {
			return link(domain.PlatformCal)
		}
	case under("daily.co"), under("whereby.com"), host == "meet.jit.si", under("around.co"), host == "app.gather.town":
		if len(path) > 1 {
			return link(domain.PlatformOther)
		}
	}
	return Link{}, false
}

// unwrap gives back the address inside a "safe link" of a mail filter.
func unwrap(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.HasSuffix(host, ".safelinks.protection.outlook.com"):
		if v := u.Query().Get("url"); v != "" {
			return v
		}
	case strings.HasSuffix(host, "google.com") && u.Path == "/url":
		if v := u.Query().Get("q"); v != "" {
			return v
		}
	}
	return raw
}

// FindLink finds the first call in texts, for example in the parts of a
// calendar entry. A call that a bot can join comes before one it cannot.
func FindLink(texts ...string) (Link, bool) {
	var other *Link
	for _, t := range texts {
		for _, raw := range linkInText.FindAllString(strings.ReplaceAll(t, "&amp;", "&"), 60) {
			if l, ok := ParseLink(unwrap(raw)); ok {
				if joinable(l.Platform) {
					return l, true
				}
				if other == nil {
					other = &l
				}
			}
		}
	}
	if other != nil {
		return *other, true
	}
	return Link{}, false
}

// joinable reports whether a bot can get into calls of a platform at all.
func joinable(platform string) bool {
	switch platform {
	case domain.PlatformMeet, domain.PlatformTeams, domain.PlatformZoom, domain.PlatformWebex:
		return true
	}
	return false
}

// PlatformName is the name for people.
func PlatformName(p string) string {
	switch p {
	case domain.PlatformMeet:
		return "Google Meet"
	case domain.PlatformTeams:
		return "Microsoft Teams"
	case domain.PlatformZoom:
		return "Zoom"
	case domain.PlatformWebex:
		return "Webex"
	case domain.PlatformCal:
		return "Cal.com Video"
	}
	return "a call"
}
