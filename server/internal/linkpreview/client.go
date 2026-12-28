package linkpreview

import (
	"errors"
	"net/http"
	"time"
)

func Client(timeout time.Duration) *http.Client {
	g := &guard{allow: allowAddr, ports: map[string]bool{"80": true, "443": true}}
	c := g.client()
	c.Timeout = timeout
	t := c.Transport.(*http.Transport)
	t.ResponseHeaderTimeout = min(timeout, 30*time.Second)
	c.Transport = checked{g, t}
	next := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errNotHTTPS
		}
		return next(req, via)
	}
	return c
}

var errNotHTTPS = errors.New("linkpreview: it leads to an address without https")

type checked struct {
	g  *guard
	rt http.RoundTripper
}

func (c checked) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := c.g.checkURL(r.URL); err != nil {
		return nil, err
	}
	return c.rt.RoundTrip(r)
}
