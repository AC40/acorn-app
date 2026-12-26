// Package ownserver calls servers whose address the user typed in: an ntfy
// server, a calendar server. Unlike a link in a message, such an address may
// lie in the user's own network: many run these services at home or on their
// tailnet. What stays closed is what nobody means: the metadata service of a
// cloud provider, and a password sent in the clear over the internet.
package ownserver

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"acorn/internal/linkpreview"
)

var (
	// ErrPlain means http to an address on the internet.
	ErrPlain = errors.New("Use an address that starts with https://. Without it, everybody on the way can read along.")
	// ErrBlocked means an address no service of the user has.
	ErrBlocked = errors.New("Acorn does not open this address.")
)

// Clean reads the address of a server. A name alone gets https.
func Clean(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, errors.New("This is no web address. It looks like https://example.com.")
	}
	if u.User != nil {
		return nil, errors.New("Leave the password out of the address.")
	}
	u.RawQuery, u.Fragment = "", ""
	return u, nil
}

// Client returns a client that follows no redirects by itself: the request
// may carry a password that is only for the server it was made for.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: bySchema{plain: transport(true), secure: transport(false)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Reader returns a client for an address that is read without a password. It
// follows redirects, takes http everywhere, and checks each address it dials.
// The address itself may be a secret, so the next server does not get it.
func Reader(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: transport(false), CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		r.Header.Del("Referer")
		return nil
	}}
}

// transport dials what check allows; plain: the requests are not encrypted
// and may carry a password.
func transport(plain bool) *http.Transport {
	d := &net.Dialer{Timeout: 10 * time.Second, ControlContext: func(_ context.Context, network, address string, _ syscall.RawConn) error {
		return check(network, address, plain)
	}}
	// No proxy from the environment: it would dial the name itself, past
	// the check.
	return &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second,
		MaxResponseHeaderBytes: 256 << 10, ForceAttemptHTTP2: true}
}

type bySchema struct{ plain, secure *http.Transport }

func (b bySchema) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme == "https" {
		return b.secure.RoundTrip(r)
	}
	return b.plain.RoundTrip(r)
}

// check sees the address that is really dialled, after the name was resolved.
func check(network, address string, plain bool) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !strings.HasPrefix(network, "tcp") {
		return ErrBlocked
	}
	switch a := ap.Addr(); {
	case Blocked(a):
		return ErrBlocked
	case plain && linkpreview.Public(a.WithZone("").Unmap()):
		return ErrPlain
	}
	return nil
}

// Blocked says that no server of a user has this address: above all, clouds
// hand out their keys at some of them.
func Blocked(a netip.Addr) bool {
	a = a.WithZone("").Unmap()
	return a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() || slices.Contains(metadata, a)
}

// metadata are the metadata services that have no link-local address: those of
// Amazon and of Google with IPv6, and of Alibaba Cloud.
var metadata = []netip.Addr{netip.MustParseAddr("fd00:ec2::254"), netip.MustParseAddr("fd20:ce::254"), netip.MustParseAddr("100.100.100.200")}

// Explain says in plain words why a server gave no answer. It leaves the
// address out: it may hold a secret.
func Explain(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var ne net.Error
	switch {
	case errors.Is(err, ErrPlain):
		return ErrPlain.Error()
	case errors.Is(err, ErrBlocked):
		return ErrBlocked.Error()
	case errors.As(err, &dns) && dns.IsNotFound:
		return "There is no server at this address. Check it for a typing mistake."
	case errors.As(err, &cert):
		return "The server at this address has no valid certificate."
	case errors.As(err, &ne) && ne.Timeout():
		return "The server does not answer."
	}
	return "The server cannot be reached."
}
