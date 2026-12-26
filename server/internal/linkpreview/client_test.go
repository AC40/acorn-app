package linkpreview

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientStaysOnThePublicInternet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("the server was reached") }))
	defer srv.Close()
	c := Client(5 * time.Second)
	for _, u := range []string{srv.URL, "http://localhost/", "https://nas.tail1234.ts.net/SKILL.md", "http://169.254.169.254/latest/meta-data", "https://example.com:8443/"} {
		if _, err := c.Get(u); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

type answers map[string]string // address → where it leads

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	to, more := a[r.URL.String()]
	if !more {
		return &http.Response{StatusCode: 200, Body: http.NoBody, Request: r}, nil
	}
	return &http.Response{StatusCode: 302, Header: http.Header{"Location": {to}}, Body: http.NoBody, Request: r}, nil
}

func TestClientStaysWithHTTPS(t *testing.T) {
	c := Client(5 * time.Second)
	c.Transport = answers{"https://example.com/a": "https://example.org/b", "https://example.org/b": "http://example.org/c", "http://example.com/d": "https://example.com/e"}
	if _, err := c.Get("https://example.com/a"); !errors.Is(err, errNotHTTPS) {
		t.Errorf("%v", err)
	}
	if r, err := c.Get("http://example.com/d"); err != nil || r.Request.URL.Path != "/e" {
		t.Errorf("%v", err)
	}
}
