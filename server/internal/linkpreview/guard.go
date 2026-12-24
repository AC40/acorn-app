package linkpreview

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// The server sits inside the user's networks: this machine, the home or
// office network, the tailnet, a cloud provider's metadata service. A link in
// a message must never make it read anything there. Every connection goes
// through guard.control, which sees the address that is really dialled, after
// the name was resolved. So a name that points inside, one that changes its
// answer between two lookups and a redirect all end at the same check.

// ErrBlocked means the address is not on the public internet.
var ErrBlocked = errors.New("linkpreview: this address is not on the public internet")

// publicV6 is the only part of IPv6 that is given out for the internet. All
// special ranges (loopback, link-local, private with the tailnet's
// fd7a:115c:a1e0::/48, NAT64, multicast) are outside of it.
var publicV6 = netip.MustParsePrefix("2000::/3")

var reserved = prefixes(
	"0.0.0.0/8",       // "this network"
	"10.0.0.0/8",      // private
	"100.64.0.0/10",   // carrier NAT, and every tailnet address
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, cloud metadata
	"172.16.0.0/12",   // private
	"192.0.0.0/24",    // protocol assignments
	"192.0.2.0/24",    // documentation
	"192.31.196.0/24", // AS112
	"192.52.193.0/24", // AMT
	"192.88.99.0/24",  // 6to4 relays
	"192.168.0.0/16",  // private
	"192.175.48.0/24", // AS112
	"198.18.0.0/15",   // benchmarks
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, broadcast
	"2001::/23",       // protocol assignments with Teredo, which carries an IPv4 address
	"2001:db8::/32",   // documentation
	"2002::/16",       // 6to4, which carries an IPv4 address
	"3fff::/20",       // documentation
)

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// Public reports whether a is an address of the public internet.
func Public(a netip.Addr) bool {
	if a.Zone() != "" {
		return false
	}
	a = a.Unmap() // ::ffff:127.0.0.1
	if !a.IsValid() || !a.IsGlobalUnicast() || a.Is6() && !publicV6.Contains(a) {
		return false
	}
	for _, p := range reserved {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

type guard struct {
	allow func(netip.Addr) bool
	ports map[string]bool
	// resolver is the system's when nil.
	resolver *net.Resolver
}

// control runs after the name was resolved and before the connection opens.
func (g *guard) control(_ context.Context, network, address string, _ syscall.RawConn) error {
	if !strings.HasPrefix(network, "tcp") {
		return ErrBlocked
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return ErrBlocked
	}
	_, port, _ := net.SplitHostPort(address)
	if !g.ports[port] || !g.allow(ap.Addr()) {
		return ErrBlocked
	}
	return nil
}

// allowAddr is the check of the real service: public, and not one of this
// machine's own addresses (a server with a public address has services that
// only listen for itself or its firewall).
func allowAddr(a netip.Addr) bool {
	if !Public(a) {
		return false
	}
	own, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, o := range own {
		if p, err := netip.ParsePrefix(o.String()); err == nil && p.Addr().Unmap() == a.Unmap() {
			return false
		}
	}
	return true
}

const (
	maxRedirects = 4
	fetchTimeout = 8 * time.Second
)

func (g *guard) client() *http.Client {
	d := &net.Dialer{Timeout: 4 * time.Second, KeepAlive: -1, Resolver: g.resolver, ControlContext: g.control}
	return &http.Client{
		Timeout: fetchTimeout,
		// No cookie jar. No proxy either: a proxy from the environment would
		// resolve and dial the name itself, past the check.
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            d.DialContext,
			TLSHandshakeTimeout:    4 * time.Second,
			ResponseHeaderTimeout:  5 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
			DisableKeepAlives:      true,
			ForceAttemptHTTP2:      true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errors.New("linkpreview: too many redirects")
			}
			// Not the page that sent us here.
			req.Header.Del("Referer")
			return g.checkURL(req.URL)
		},
	}
}

// checkURL refuses what needs no lookup to refuse. The address check in
// control is the one that counts.
func (g *guard) checkURL(u *url.URL) error {
	if u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.Opaque != "" {
		return ErrBlocked
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if !g.ports[port] {
		return ErrBlocked
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return ErrBlocked
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if !g.allow(a) {
			return ErrBlocked
		}
		return nil
	}
	if !strings.Contains(host, ".") {
		return ErrBlocked // localhost, a machine's short name
	}
	for _, s := range privateSuffixes {
		if strings.HasSuffix(host, s) {
			return ErrBlocked
		}
	}
	return nil
}

// Names that only mean something inside a network. A public address behind
// one of them (Tailscale Funnel) is somebody's own service, not a page to
// announce a visit to.
var privateSuffixes = []string{".localhost", ".local", ".internal", ".intranet", ".lan", ".home", ".corp", ".private",
	".home.arpa", ".test", ".invalid", ".onion", ".ts.net"}

// Opening some links does something: it signs in, confirms, or uses up a
// one-time code. Others carry a secret. Those are never opened unasked.
var (
	secretParam = regexp.MustCompile(`(?i)^(.*[_-])?(token|key|apikey|code|otp|sig|signature|secret|password|passwd|pwd|auth|authorization|session|sessionid|sid|jwt|ticket|nonce|state|credential|hash|invite|x-amz-.*|x-goog-.*)$`)
	actingPath  = regexp.MustCompile(`(?i)/(unsubscribe|log-?out|sign-?out|log-?in|sign-?in|verify|verification|confirm|confirmation|activate|activation|reset|password-reset|magic|magic-?link|callback|oauth2?|invite|invitation|accept|approve|delete|webhooks?|hooks|sso)([-_./]|$)`)
	longSecret  = regexp.MustCompile(`[A-Za-z0-9_-]{40,}`)
)

const maxQuery = 200

// Sensitive reports whether opening the link could act or give a secret away.
func Sensitive(u *url.URL) bool {
	if len(u.RawQuery) > maxQuery || actingPath.MatchString(u.Path) {
		return true
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return true
	}
	for k, vs := range q {
		if secretParam.MatchString(k) {
			return true
		}
		for _, v := range vs {
			// Several words are a sentence or a search, not the name of a page.
			if longSecret.MatchString(v) || len(strings.Fields(v)) > 2 {
				return true
			}
		}
	}
	// A long run of letters and digits in the path is a key more often than
	// a name; words with dashes between them are a title.
	for _, seg := range strings.Split(u.Path, "/") {
		for _, part := range strings.FieldsFunc(seg, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ',' }) {
			if len(part) >= 40 && !isHex(part) {
				return true
			}
		}
	}
	return false
}

// isHex: a commit or a digest, not a key.
func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
