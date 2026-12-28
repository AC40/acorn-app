package meetings

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
)

type Link struct {
	Platform string
	URL      string
}

var linkInText = regexp.MustCompile(`https?://[^\s<>"'\\)\]}]+`)

var meetCode = regexp.MustCompile(`^/(?:[a-z]{3}-[a-z]{4}-[a-z]{3}|lookup/[A-Za-z0-9_-]+)/?$`)

var spokenCode = regexp.MustCompile(`^/[a-z]{3}-[a-z]{4}-[a-z]{3}`)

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

func linksIn(text string) (out []Link) {
	for _, raw := range linkInText.FindAllString(strings.ReplaceAll(text, "&amp;", "&"), 60) {
		if l, ok := ParseLink(unwrap(raw)); ok {
			out = append(out, l)
		}
	}
	return out
}

func FindLink(texts ...string) (Link, bool) {
	var all []Link
	for _, t := range texts {
		all = append(all, linksIn(t)...)
	}
	if len(all) == 0 {
		return Link{}, false
	}
	return all[max(0, slices.IndexFunc(all, func(l Link) bool { return joinable(l.Platform) }))], true
}

func linkOf(text string) (Link, bool) {
	if l, ok := FindLink(text); ok {
		return l, true
	}
	return ParseLink(text)
}

func joinable(platform string) bool {
	switch platform {
	case domain.PlatformMeet, domain.PlatformTeams, domain.PlatformZoom, domain.PlatformWebex:
		return true
	}
	return false
}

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

func defaultTitle(platform string) string {
	if platform == domain.PlatformOther {
		return "Call"
	}
	return PlatformName(platform) + " call"
}

func titleOr(title, platform string) string {
	return cmp.Or(domain.Truncate(strings.TrimSpace(title), 200), defaultTitle(platform))
}
