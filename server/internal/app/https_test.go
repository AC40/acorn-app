package app

import (
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheFrontOfADomain(t *testing.T) {
	// No authority answers here: a request for a certificate stays on this machine.
	authority := httptest.NewServer(http.NotFoundHandler())
	defer authority.Close()
	t.Setenv("ACORN_ACME_URL", authority.URL)
	f, err := newFront("acorn.example", t.TempDir(), "127.0.0.1:0", "127.0.0.1:0", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	f.serve(t.Context(), slog.New(slog.DiscardHandler), make(chan error, 2))
	defer closeServers([]*http.Server{f.secure, f.plain})

	req, _ := http.NewRequest("GET", "http://"+f.plainLn.Addr().String()+"/api/hello?x=1", nil)
	req.Host = "acorn.example"
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if to := res.Header.Get("Location"); res.StatusCode/100 != 3 || to != "https://acorn.example/api/hello?x=1" {
		t.Errorf("plain http: %d to %q", res.StatusCode, to)
	}

	_, err = f.certificate.GetCertificate(&tls.ClientHelloInfo{ServerName: "other.example"})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("a certificate for a name that is not ours: %v", err)
	}
	if c, err := tls.Dial("tcp", f.secureLn.Addr().String(), &tls.Config{ServerName: "other.example", InsecureSkipVerify: true}); err == nil {
		c.Close()
		t.Error("https answers for a name that is not ours")
	}
}

// When one port is taken, the other one is free again. Not parallel: another
// test could get the port that must be free.
func TestTheFrontNeedsBothPorts(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := other.Addr().String()
	other.Close()
	if _, err := newFront("acorn.example", t.TempDir(), free, taken.Addr().String(), http.NotFoundHandler()); err == nil || !strings.Contains(err.Error(), "443 and 80") {
		t.Fatalf("error %v", err)
	}
	again, err := net.Listen("tcp", free)
	if err != nil {
		t.Fatalf("the first port stays taken: %v", err)
	}
	again.Close()
}

func TestCallsGoThroughToLiveKit(t *testing.T) {
	t.Parallel()
	livekit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.URL.String()) }))
	defer livekit.Close()
	w := httptest.NewRecorder()
	callProxy("ws"+strings.TrimPrefix(livekit.URL, "http")).ServeHTTP(w, httptest.NewRequest("GET", "https://acorn.example/rtc/v1?token=x", nil))
	if w.Code != 200 || w.Body.String() != "/rtc/v1?token=x" {
		t.Errorf("%d %q", w.Code, w.Body)
	}
}
