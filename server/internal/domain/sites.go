package domain

import (
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

type InternetMode string

const (
	InternetAll   InternetMode = "all"
	InternetSites InternetMode = "sites"
	InternetOff   InternetMode = "off"
)

const MaxSites = 300

func (p BotPermissions) Limited() bool {
	return p.Internet == InternetSites || p.Internet == InternetOff
}

func (p BotPermissions) AllowsHost(host string) bool {
	switch p.Internet {
	case InternetOff:
		return false
	case InternetSites:
		return SiteMatch(p.Sites, host)
	}
	return true
}

var ErrSitesFull = fmt.Errorf("the list can hold %d websites", MaxSites)

func (p BotPermissions) WithCleanedHost(host string) (BotPermissions, error) {
	if p.Internet != InternetSites || SiteMatch(p.Sites, host) {
		return p, nil
	}
	if len(p.Sites) >= MaxSites {
		return p, ErrSitesFull
	}
	p.Sites = append(slices.Clone(p.Sites), host)
	return p, nil
}

func (p BotPermissions) Over(old BotPermissions) (BotPermissions, error) {
	if p.Internet == "" {
		p.Sites = old.Sites
		switch {
		case p.Network == old.Network:
			p.Internet = old.Internet
		case old.Internet == "":
		case p.Network:
			p.Internet = InternetAll
		default:
			p.Internet = InternetOff
		}
	}
	switch p.Internet {
	case "":
	case InternetAll, InternetSites, InternetOff:
		p.Network = p.Internet != InternetOff
	default:
		return p, fmt.Errorf("internet must be all, sites or off")
	}
	if len(p.Sites) > MaxSites {
		return p, ErrSitesFull
	}
	var sites []string
	for _, s := range p.Sites {
		site, err := CleanSite(s)
		if err != nil {
			return p, err
		}
		if !slices.Contains(sites, site) {
			sites = append(sites, site)
		}
	}
	p.Sites = sites
	return p, nil
}

func (p BotPermissions) Within(most BotPermissions) BotPermissions {
	rank := map[InternetMode]int{InternetSites: 1, InternetOff: 2}
	own := p.Internet
	if own != "" {
		p.Network = own != InternetOff
	}
	if rank[p.Internet] < rank[most.Internet] {
		p.Internet, p.Sites = most.Internet, slices.Clone(most.Sites)
	} else if p.Internet == InternetSites && most.Internet == InternetSites {
		p.Sites = slices.DeleteFunc(slices.Clone(p.Sites), func(s string) bool { return !SiteMatch(most.Sites, s) })
	}
	if own == "" && p.Internet == "" {
		p.Network = p.Network && most.Network
	} else {
		p.Network = p.Internet != InternetOff && p.Network && most.Network
		if !p.Network {
			p.Internet = InternetOff
		}
	}
	return p
}

func CleanSite(s string) (string, error) {
	raw := strings.TrimSpace(s)
	bad := func(why string) (string, error) {
		return "", fmt.Errorf("%q %s", Truncate(raw, 100), why)
	}
	s = raw
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return bad("is not the name of a website, like example.com")
	}
	name := strings.TrimPrefix(u.Hostname(), "*.")
	if _, err := netip.ParseAddr(name); err == nil {
		return bad("is a number and not a name; bots with a list open websites by name only")
	}
	host, ok := CleanHost(name)
	if !ok {
		return bad("is not the name of a website, like example.com")
	}
	if end, icann := publicsuffix.PublicSuffix(host); end == host && icann {
		return bad("is the ending of many websites; name one, like example." + host)
	}
	return host, nil
}

func CleanHost(host string) (string, bool) {
	host = strings.TrimSuffix(host, ".")
	host, err := idna.Lookup.ToASCII(host)
	if err != nil || len(host) > 253 || !strings.Contains(host, ".") {
		return "", false
	}
	host = strings.ToLower(host)
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return "", false
		}
	}
	if c := labels[len(labels)-1][0]; c >= '0' && c <= '9' {
		return "", false
	}
	return host, true
}

func SiteMatch(sites []string, host string) bool {
	host, ok := CleanHost(host)
	return ok && slices.ContainsFunc(sites, func(s string) bool { return host == s || strings.HasSuffix(host, "."+s) })
}
