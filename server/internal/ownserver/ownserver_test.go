package ownserver

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	for _, c := range []struct {
		addr  string
		plain bool
		want  error
	}{
		{"93.184.216.34:443", false, nil},
		{"93.184.216.34:80", true, ErrPlain},
		{"192.168.1.5:80", true, nil},
		{"100.101.1.2:8080", true, nil}, // a tailnet
		{"127.0.0.1:2586", true, nil},
		{"169.254.169.254:80", true, ErrBlocked},
		{"169.254.169.254:443", false, ErrBlocked},
		{"[::ffff:169.254.169.254]:80", true, ErrBlocked},
		{"[fe80::1%eth0]:80", true, ErrBlocked},
		{"[fd00:ec2::254]:80", true, ErrBlocked},
		{"[fd20:ce::254]:80", true, ErrBlocked},
		{"100.100.100.200:80", true, ErrBlocked},
		{"0.0.0.0:80", true, ErrBlocked},
	} {
		if got := check("tcp", c.addr, c.plain); !errors.Is(got, c.want) {
			t.Errorf("%s plain=%v: %v, want %v", c.addr, c.plain, got, c.want)
		}
	}
}

func TestClientFollowsNoRedirect(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer srv.Close()
	res, err := Client(5 * time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound || hits != 1 {
		t.Fatalf("status %d after %d requests", res.StatusCode, hits)
	}
}

func TestAReaderKeepsTheAddressFromTheNextServer(t *testing.T) {
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("from " + r.Referer()))
	}))
	defer next.Close()
	first := httptest.NewServer(http.RedirectHandler(next.URL, http.StatusFound))
	defer first.Close()
	res, err := Reader(time.Minute).Get(first.URL + "/s3cr3t.ics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); string(body) != "from " {
		t.Fatalf("%s", body)
	}
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/", http.StatusFound) }))
	defer loop.Close()
	if _, err := Reader(time.Minute).Get(loop.URL); err == nil {
		t.Fatal("a circle of redirects has an end")
	}
}

func TestExplainLeavesTheAddressOut(t *testing.T) {
	for want, cause := range map[string]error{
		"There is no server at this address. Check it for a typing mistake.": &net.DNSError{IsNotFound: true, Name: "cal.example"},
		"The server at this address has no valid certificate.":               &tls.CertificateVerificationError{Err: errors.New("expired")},
		"The server does not answer.":                                        context.DeadlineExceeded,
		"The server cannot be reached.":                                      errors.New("dial tcp: refused"),
	} {
		if got := Explain(&url.Error{Op: "Get", URL: "https://cal.example/s3cr3t.ics", Err: cause}); got != want {
			t.Errorf("%v: %s, want %s", cause, got, want)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{"ntfy.sh": "https://ntfy.sh", " http://nas:2586/ ": "http://nas:2586/", "https://a.b/c?x=1#y": "https://a.b/c"} {
		if u, err := Clean(in); err != nil || u.String() != want {
			t.Errorf("%q: %v %v", in, u, err)
		}
	}
	for _, in := range []string{"", "ftp://a.b", "https://me:pw@a.b", "javascript:alert(1)"} {
		if _, err := Clean(in); err == nil {
			t.Errorf("%q was taken", in)
		}
	}
}
