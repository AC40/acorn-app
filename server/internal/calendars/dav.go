package calendars

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"acorn/internal/ownserver"
)

// What can go wrong with a server.
var (
	errSignIn   = errors.New("the server does not accept the sign-in")
	errNotFound = errors.New("not found")
	errChanged  = errors.New("changed in the meantime")
	errRefused  = errors.New("the server does not allow this")
	errNotTaken = errors.New("the server did not take the event")
	errNoDAV    = errors.New("there is no calendar server at this address")
	errTooMuch  = errors.New("the answer is too large")
)

// unreachable is an error on the way to the server or back.
type unreachable struct{ err error }

func (u unreachable) Error() string { return ownserver.Explain(u.err) }
func (u unreachable) Unwrap() error { return u.err }

// fault is an answer that is about the server and not about the request.
type fault struct{ status int }

func (f fault) Error() string { return fmt.Sprintf("the server answers with an error (%d)", f.status) }

// unsure is the error of a change that the server may have made all the same:
// the answer got lost, or something between here and the server gave its own.
type unsure struct{ err error }

func (u unsure) Error() string { return u.err.Error() }
func (u unsure) Unwrap() error { return u.err }

// outcome marks the errors after which nobody knows whether a change was made.
func outcome(err error) error {
	if f, ok := errors.AsType[fault](err); ok {
		switch f.status {
		case http.StatusTooManyRequests, http.StatusNotImplemented, http.StatusInsufficientStorage: // it says no
			return err
		}
		return unsure{err}
	}
	if u, ok := errors.AsType[unreachable](err); ok {
		op, _ := errors.AsType[*net.OpError](u.err)
		_, noTrust := errors.AsType[*tls.CertificateVerificationError](u.err)
		if noTrust || op != nil && op.Op == "dial" { // the request never went out
			return err
		}
		return unsure{err}
	}
	return err
}

const (
	requestTime = 30 * time.Second
	maxAnswer   = 40 << 20
)

// dav speaks CalDAV (RFC 4791) with one server, for one user.
type dav struct {
	http       *http.Client
	base       *url.URL
	user, pass string
}

// mine reports whether the password may go to an address. Large services
// spread the calendars over more hosts of the same domain (iCloud).
func (c *dav) mine(u *url.URL) bool {
	if u.User != nil || u.Scheme != "https" && u.Scheme != c.base.Scheme {
		return false
	}
	if u.Host == c.base.Host && u.Scheme == c.base.Scheme {
		return true
	}
	a, err1 := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(u.Hostname()))
	b, err2 := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(c.base.Hostname()))
	return err1 == nil && err2 == nil && a == b && u.Scheme == "https"
}

type reply struct {
	at     *url.URL // after redirects
	header http.Header
	body   []byte
}

func (c *dav) do(ctx context.Context, method string, u *url.URL, body string, header ...string) (reply, error) {
	for range 6 {
		if !c.mine(u) {
			return reply{}, errNoDAV
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(body))
		if err != nil {
			return reply{}, errNoDAV
		}
		req.SetBasicAuth(c.user, c.pass)
		req.Header.Set("User-Agent", "Acorn")
		if body != "" {
			req.Header.Set("Content-Type", `application/xml; charset="utf-8"`)
		}
		for i := 0; i+1 < len(header); i += 2 {
			if header[i+1] != "" {
				req.Header.Set(header[i], header[i+1])
			}
		}
		res, err := c.http.Do(req)
		if err != nil {
			return reply{}, unreachable{err}
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
		res.Body.Close()
		switch {
		case res.StatusCode >= 300 && res.StatusCode < 400 && res.Header.Get("Location") != "":
			next, err := u.Parse(res.Header.Get("Location"))
			if err != nil {
				return reply{}, errNoDAV
			}
			if next.Scheme == "http" && u.Scheme == "https" && next.Host == u.Host {
				next.Scheme = "https" // a server behind a proxy that does not know about it
			}
			u = next
			continue
		case res.StatusCode == 401:
			return reply{}, errSignIn
		case res.StatusCode == 404 || res.StatusCode == 410:
			return reply{}, errNotFound
		case res.StatusCode == 412 || res.StatusCode == 409 && method == "PUT":
			return reply{}, errChanged
		case res.StatusCode == 403:
			return reply{}, errRefused
		case res.StatusCode == 429 || res.StatusCode >= 500:
			return reply{}, fault{res.StatusCode}
		case (res.StatusCode < 200 || res.StatusCode >= 300) && (method == "PUT" || method == "DELETE"):
			return reply{}, errNotTaken
		case res.StatusCode < 200 || res.StatusCode >= 300:
			return reply{}, errNoDAV
		case err != nil:
			return reply{}, unreachable{err}
		case len(raw) > maxAnswer:
			return reply{}, errTooMuch
		}
		return reply{u, res.Header, raw}, nil
	}
	return reply{}, errNoDAV
}

type href struct {
	Href []string `xml:"DAV: href"`
}

type properties struct {
	Principal href   `xml:"DAV: current-user-principal"`
	Owner     href   `xml:"DAV: owner"`
	Home      href   `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	Addresses href   `xml:"urn:ietf:params:xml:ns:caldav calendar-user-address-set"`
	Name      string `xml:"DAV: displayname"`
	Color     string `xml:"http://apple.com/ns/ical/ calendar-color"`
	Tag       string `xml:"DAV: getetag"`
	Data      string `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
	Type      struct {
		Calendar *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
	} `xml:"DAV: resourcetype"`
	Kinds *struct {
		Comp []struct {
			Name string `xml:"name,attr"`
		} `xml:"urn:ietf:params:xml:ns:caldav comp"`
	} `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
	Rights *struct {
		Privilege []struct {
			Any []struct{ XMLName xml.Name } `xml:",any"`
		} `xml:"DAV: privilege"`
	} `xml:"DAV: current-user-privilege-set"`
}

type resource struct {
	at *url.URL
	properties
}

func (c *dav) properties(ctx context.Context, method string, u *url.URL, depth, body string) ([]resource, error) {
	r, err := c.do(ctx, method, u, xml.Header+body, "Depth", depth)
	if err != nil {
		return nil, err
	}
	var ms struct {
		XMLName  xml.Name `xml:"DAV: multistatus"`
		Response []struct {
			Href string `xml:"DAV: href"`
			Stat []struct {
				Status string     `xml:"DAV: status"`
				Prop   properties `xml:"DAV: prop"`
			} `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(bytes.NewReader(r.body)).Decode(&ms); err != nil {
		return nil, errNoDAV
	}
	var out []resource
	for _, x := range ms.Response {
		at, err := r.at.Parse(strings.TrimSpace(x.Href))
		if err != nil || !c.mine(at) {
			continue
		}
		for _, s := range x.Stat {
			if strings.Contains(s.Status, " 200") {
				out = append(out, resource{at, s.Prop})
				break
			}
		}
	}
	return out, nil
}

const names = `xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/"`

func propfind(props string) string {
	return `<d:propfind ` + names + `><d:prop>` + props + `</d:prop></d:propfind>`
}

// Calendar is a calendar of an account.
type Calendar struct {
	URL      string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	// Shared: it belongs to somebody else.
	Shared bool `json:"shared,omitempty"`
}

type found struct {
	calendars []Calendar
	addresses []string // mail addresses of the user, in small letters
}

// discover finds the calendars of the user (RFC 6764, RFC 4791 section 6.2).
// An address of one calendar gives only that one.
func (c *dav) discover(ctx context.Context) (found, error) {
	start, err := c.start(ctx)
	if err != nil {
		return found{}, err
	}
	me, err := c.me(ctx, start)
	if err != nil {
		return found{}, err
	}
	out := found{addresses: me.addresses()}
	if start.Type.Calendar != nil {
		out.calendars, err = c.calendars(ctx, start.at, "0", me.principal)
		return out, err
	}
	if len(me.Home.Href) == 0 {
		return found{}, errNoDAV
	}
	for _, h := range me.Home.Href {
		at, err := me.at.Parse(strings.TrimSpace(h))
		if err != nil {
			return found{}, errNoDAV
		}
		l, err := c.calendars(ctx, at, "1", me.principal)
		if err != nil {
			return found{}, err
		}
		for _, cal := range l {
			if !slices.ContainsFunc(out.calendars, func(x Calendar) bool { return x.URL == cal.URL }) {
				out.calendars = append(out.calendars, cal)
			}
		}
	}
	return out, nil
}

const who = `<d:current-user-principal/><c:calendar-home-set/><c:calendar-user-address-set/><d:resourcetype/>`

// start asks the address that the user gave, and for a bare host the usual
// place too, until one of them knows the user or is a calendar.
func (c *dav) start(ctx context.Context) (resource, error) {
	at := []*url.URL{c.base}
	if strings.Trim(c.base.Path, "/") == "" {
		at = append(at, c.base.JoinPath("/.well-known/caldav"))
	}
	last := errNoDAV
	for _, u := range at {
		l, err := c.properties(ctx, "PROPFIND", u, "0", propfind(who))
		switch {
		case errors.Is(err, errSignIn) || errors.As(err, new(unreachable)):
			return resource{}, err
		case err != nil:
			last = notHere(err)
		case len(l) > 0 && (len(l[0].Principal.Href)+len(l[0].Home.Href) > 0 || l[0].Type.Calendar != nil):
			return l[0], nil
		}
	}
	return resource{}, last
}

// notHere is the error of a question about the user or the list of calendars.
// A server that does not have or show those is no calendar server for them.
func notHere(err error) error {
	if errors.Is(err, errNotFound) || errors.Is(err, errRefused) {
		return errNoDAV
	}
	return err
}

// person is the user on the server.
type person struct {
	resource
	principal string // the path of the user, "" when the server does not say it
}

// me reads what the first answer did not say about the user.
func (c *dav) me(ctx context.Context, start resource) (person, error) {
	if len(start.Principal.Href) == 0 {
		return person{resource: start}, nil
	}
	at, err := start.at.Parse(strings.TrimSpace(start.Principal.Href[0]))
	if err != nil {
		return person{}, errNoDAV
	}
	me := person{start, at.Path}
	if len(start.Home.Href) > 0 && len(start.Addresses.Href) > 0 {
		return me, nil
	}
	l, err := c.properties(ctx, "PROPFIND", at, "0", propfind(who))
	if err != nil || len(l) == 0 {
		return me, notHere(err)
	}
	if me.resource = l[0]; len(l[0].Home.Href) == 0 {
		me.at, me.Home = start.at, start.Home
	}
	return me, nil
}

func (p properties) addresses() (out []string) {
	for _, a := range p.Addresses.Href {
		if mail, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(a)), "mailto:"); ok {
			out = append(out, mail)
		}
	}
	return out
}

// calendars lists those for events at an address, and with depth "1" right
// below it.
func (c *dav) calendars(ctx context.Context, at *url.URL, depth, principal string) (out []Calendar, err error) {
	l, err := c.properties(ctx, "PROPFIND", at, depth, propfind(`<d:resourcetype/><d:displayname/><d:owner/><d:current-user-privilege-set/><c:supported-calendar-component-set/><a:calendar-color/>`))
	for _, r := range l {
		if r.Type.Calendar == nil || !r.events() {
			continue
		}
		cal := Calendar{URL: r.at.String(), Name: strings.TrimSpace(r.Name), Color: color(r.Color), ReadOnly: !r.writable()}
		if cal.Name == "" {
			cal.Name = path.Base(r.at.Path)
		}
		if len(r.Owner.Href) > 0 && principal != "" {
			if o, err := r.at.Parse(strings.TrimSpace(r.Owner.Href[0])); err == nil {
				cal.Shared = strings.Trim(o.Path, "/") != strings.Trim(principal, "/")
			}
		}
		out = append(out, cal)
	}
	return out, notHere(err)
}

func (p properties) events() bool {
	return p.Kinds == nil || slices.ContainsFunc(p.Kinds.Comp, func(c struct {
		Name string `xml:"name,attr"`
	}) bool {
		return strings.EqualFold(c.Name, "VEVENT")
	})
}

// writable: a server that does not say it finds out at the first change.
func (p properties) writable() bool {
	if p.Rights == nil || len(p.Rights.Privilege) == 0 {
		return true
	}
	for _, x := range p.Rights.Privilege {
		for _, a := range x.Any {
			if n := a.XMLName.Local; n == "all" || n == "write" || n == "write-content" || n == "bind" {
				return true
			}
		}
	}
	return false
}

// color shortens "#RRGGBBAA" to "#RRGGBB".
func color(v string) string {
	v = strings.TrimSpace(v)
	if len(v) == 9 {
		v = v[:7]
	}
	if len(v) != 7 || v[0] != '#' || strings.Trim(strings.ToLower(v[1:]), "0123456789abcdef") != "" {
		return ""
	}
	return strings.ToUpper(v)
}

// object is one event with all its dates, as it lies on the server.
type object struct {
	at   *url.URL
	tag  string
	data string
}

// between reads the events of a calendar that touch a time.
func (c *dav) between(ctx context.Context, cal *url.URL, from, to time.Time) ([]object, error) {
	const layout = "20060102T150405Z"
	l, err := c.properties(ctx, "REPORT", cal, "1", `<c:calendar-query `+names+`><d:prop><d:getetag/><c:calendar-data/></d:prop><c:filter><c:comp-filter name="VCALENDAR"><c:comp-filter name="VEVENT"><c:time-range start="`+
		from.UTC().Format(layout)+`" end="`+to.UTC().Format(layout)+`"/></c:comp-filter></c:comp-filter></c:filter></c:calendar-query>`)
	if err != nil {
		return nil, err
	}
	var out []object
	for _, r := range l {
		if r.Data != "" {
			out = append(out, object{r.at, strings.TrimSpace(r.Tag), r.Data})
		}
	}
	return out, nil
}

func (c *dav) get(ctx context.Context, u *url.URL) (object, error) {
	r, err := c.do(ctx, "GET", u, "", "Accept", "text/calendar")
	if err != nil {
		return object{}, err
	}
	return object{u, r.header.Get("ETag"), string(r.body)}, nil
}

// match is the condition that a change replaces what was read. A weak mark
// does not name the exact bytes, and servers refuse it here.
func match(tag string) string {
	if strings.HasPrefix(tag, "W/") {
		return ""
	}
	return tag
}

// put stores an object; tag "" makes a new one.
func (c *dav) put(ctx context.Context, u *url.URL, data, tag string) error {
	h := []string{"Content-Type", "text/calendar; charset=utf-8", "If-Match", match(tag)}
	if tag == "" {
		h = append(h, "If-None-Match", "*")
	}
	_, err := c.do(ctx, "PUT", u, data, h...)
	return outcome(err)
}

func (c *dav) remove(ctx context.Context, u *url.URL, tag string) error {
	_, err := c.do(ctx, "DELETE", u, "", "If-Match", match(tag))
	return outcome(err)
}
