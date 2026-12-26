package connections

import (
	"context"
	"net/url"
	"slices"

	"golang.org/x/net/publicsuffix"

	"acorn/internal/domain"
	"acorn/internal/gateway"
)

// foreignSites are the websites a call wants a connection to open: a browser
// or a page reader is a way to the internet too. The service of the
// connection itself is not one of them, the user connected it.
func (c *Service) foreignSites(ctx context.Context, in gateway.ApprovalInput) domain.WebAddresses {
	to := domain.ReadWebAddresses(in.Args)
	if len(to.Hosts) == 0 {
		return to
	}
	conn, err := c.Store.Connection(ctx, in.ConnectionID)
	if err != nil {
		return to
	}
	u, err := url.Parse(domain.Deref(conn.URL))
	if err != nil || u.Hostname() == "" {
		return to
	}
	own, err := publicsuffix.EffectiveTLDPlusOne(u.Hostname())
	if err != nil {
		return to
	}
	to.Hosts = slices.DeleteFunc(to.Hosts, func(h string) bool { return domain.SiteMatch([]string{own}, h) })
	return to
}
