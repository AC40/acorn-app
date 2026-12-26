package linkpreview

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mem struct {
	mu  sync.Mutex
	m   map[string]string
	err error // of reading
}

func (m *mem) Setting(_ context.Context, k string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.m[k], m.err
}

func (m *mem) SetSetting(_ context.Context, k, v string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]string{}
	}
	m.m[k] = v
	return nil
}

func TestPublic(t *testing.T) {
	for _, a := range []string{"1.1.1.1", "93.184.216.34", "2606:4700:4700::1111", "::ffff:8.8.8.8", "100.63.255.255", "100.128.0.1", "172.32.0.1"} {
		if !Public(netip.MustParseAddr(a)) {
			t.Errorf("%s is public", a)
		}
	}
	for _, a := range []string{
		"127.0.0.1", "127.8.8.8", "0.0.0.0", "10.0.0.5", "172.16.0.1", "172.31.255.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "100.100.100.100", "100.127.255.254", // metadata, tailnet
		"192.0.0.192", "198.18.0.1", "224.0.0.1", "255.255.255.255", "240.0.0.1", "203.0.113.4",
		"::1", "::", "fe80::1", "fe80::1%eth0", "fc00::1", "fd7a:115c:a1e0::1", "fd00:ec2::254", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:100.100.100.100", "::127.0.0.1",
		"64:ff9b::7f00:1", "2002:7f00:1::", "2001:0:4136:e378:8000:63bf:3fff:fdd2", "2001:db8::1", "fec0::1",
	} {
		if Public(netip.MustParseAddr(a)) {
			t.Errorf("%s is not public", a)
		}
	}
}

func TestCheckURL(t *testing.T) {
	g := &guard{allow: allowAddr, ports: map[string]bool{"80": true, "443": true}}
	for _, bad := range []string{
		"ftp://example.com/", "file:///etc/passwd", "gopher://example.com", "javascript:alert(1)", "data:text/html,x", "",
		"http://localhost/", "http://LOCALHOST./", "http://al/", "http://printer.local/", "http://al.tail1234.ts.net/",
		"http://metadata.google.internal/", "http://127.0.0.1/", "http://[::1]/", "http://[::ffff:127.0.0.1]/",
		"http://169.254.169.254/latest/meta-data/", "http://100.100.100.100/", "http://[fd7a:115c:a1e0::53]/",
		"http://example.com:7777/", "http://example.com:22/", "https://user:pass@example.com/", "http:///x", "http:example.com",
	} {
		u, err := url.Parse(bad)
		if err == nil && g.checkURL(u) == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	for _, ok := range []string{"https://example.com", "http://example.com:80/a?b=c", "https://www.example.co.uk:443/"} {
		u, _ := url.Parse(ok)
		if err := g.checkURL(u); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

func TestSensitive(t *testing.T) {
	yes := []string{
		"https://a.com/x?token=abc", "https://a.com/x?access_token=abc", "https://a.com/x?X-Amz-Signature=1", "https://a.com/reset-password/abc",
		"https://a.com/unsubscribe", "https://a.com/auth/callback?x=1", "https://a.com/verify?e=1", "https://a.com/?q=" + strings.Repeat("a", 45),
		"https://a.com/s/" + strings.Repeat("aB3", 15), "https://a.com/?" + strings.Repeat("q=ab&", 60), "https://hooks.a.com/hooks/1",
		"https://a.com/?a=%zz", "https://a.com/logo?d=the+alarm+code+of+the+office+is+4471",
	}
	no := []string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "https://a.com/blog/how-to-reset-your-router", "https://github.com/golang/go/issues/1234",
		"https://github.com/golang/go/commit/0123456789abcdef0123456789abcdef01234567",
		"https://a.com/2026/12/a-very-long-title-of-an-article-that-goes-on-and-on-for-a-while.html", "https://a.com/?page=2&sort=new",
	}
	for _, s := range yes {
		if u, _ := url.Parse(s); !Sensitive(u) {
			t.Errorf("%s: should not be opened", s)
		}
	}
	for _, s := range no {
		if u, _ := url.Parse(s); Sensitive(u) {
			t.Errorf("%s: fine to open", s)
		}
	}
}

var png = []byte("\x89PNG\r\n\x1a\n0000000000000000")

func anyLink(context.Context, string) bool { return true }

// site is a test page server on loopback, with a service that may reach
// exactly this port and nothing else.
func site(t *testing.T, h http.HandlerFunc) (*Service, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	g := &guard{allow: func(a netip.Addr) bool { return a.Unmap() == netip.MustParseAddr("127.0.0.1") }, ports: map[string]bool{port: true}}
	return newService(&mem{}, filepath.Join(t.TempDir(), "previews"), anyLink, nil, g), srv.URL
}

func TestPreview(t *testing.T) {
	var hits atomic.Int32
	s, base := site(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("the request says too much: %v", r.Header)
		}
		switch r.URL.Path {
		case "/a":
			hits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><title>Plain &amp; simple</title><meta property="og:title" content="A &quot;good&quot;
 title`+"\u202e\u0007"+`"><meta property="og:site_name" content="The Site"><meta name=description content="About it">
<link rel="icon" href="/i.svg" type="image/svg+xml"><link rel="shortcut icon" href="/bad.png"><link rel="icon" href="i.png"><body><title>no</title>`)
		case "/i.png":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write(png)
		case "/bad.png":
			w.Header().Set("Content-Type", "image/png")
			fmt.Fprint(w, "<svg onload=alert(1)>             ")
		default:
			w.WriteHeader(404)
		}
	})
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 8 { // at once: one fetch
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Get(ctx, base+"/a#part"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	p, err := s.Get(ctx, base+"/a")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != `A "good" title` || p.Site != "The Site" || p.Description != "About it" || hits.Load() != 1 {
		t.Fatalf("%+v after %d hits", p, hits.Load())
	}
	k := strings.TrimSuffix(strings.TrimPrefix(p.Icon, "/api/link-previews/"), "/icon")
	if data, ctype, ok := s.Icon(k); !ok || ctype != "image/png" || !bytes.Equal(data, png) {
		t.Fatalf("icon %q %v", ctype, ok)
	}
	if _, _, ok := s.Icon("../../acorn"); ok {
		t.Fatal("a key is only ever a key")
	}
	// A new service reads it from the folder.
	s2 := newService(&mem{}, s.Dir, anyLink, nil, s.g)
	if p2, err := s2.Get(ctx, base+"/a"); err != nil || p2 != p || hits.Load() != 1 {
		t.Fatalf("%+v %v", p2, err)
	}
	// Two weeks later it asks again.
	s2.now = func() time.Time { return time.Now().Add(keepGood + time.Hour) }
	if _, err := s2.Get(ctx, base+"/a"); err != nil || hits.Load() != 2 {
		t.Fatalf("%v, %d hits", err, hits.Load())
	}
}

func TestNoPreview(t *testing.T) {
	var hits atomic.Int32
	s, base := site(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/pdf":
			w.Header().Set("Content-Type", "application/pdf")
			fmt.Fprint(w, "<title>x</title>")
		case "/empty":
			w.Header().Set("Content-Type", "text/html")
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/big":
			// A page of ten megabytes in a few bytes, with the title at its end.
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			_, _ = z.Write(bytes.Repeat([]byte(" "), 10<<20))
			fmt.Fprint(z, "<title>late</title>")
			_ = z.Close()
		default:
			w.WriteHeader(500)
			fmt.Fprint(w, "<title>Error</title>")
		}
	})
	for _, p := range []string{"/pdf", "/empty", "/loop", "/big", "/500"} {
		if _, err := s.Get(context.Background(), base+p); !errors.Is(err, ErrNone) {
			t.Errorf("%s: %v", p, err)
		}
	}
	n := hits.Load()
	_, _ = s.Get(context.Background(), base+"/500")
	if hits.Load() != n {
		t.Error("a page without a preview is not asked again at once")
	}
}

// Every way inside ends at the same check.
func TestNoWayInside(t *testing.T) {
	var inside atomic.Int32
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inside.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<title>secret</title>")
	}))
	defer private.Close()
	_, privPort, _ := net.SplitHostPort(private.Listener.Addr().String())

	// The real rule, but this test's port is allowed, so that only the
	// address can stop it.
	real := newService(&mem{}, "", anyLink, nil, &guard{allow: allowAddr, ports: map[string]bool{privPort: true}})
	for _, host := range []string{"127.0.0.1", "[::1]", "[::ffff:127.0.0.1]", "127.1", "2130706433", "0x7f000001", "0177.0.0.1", "0", "localhost"} {
		if _, err := real.Get(context.Background(), "http://"+host+":"+privPort+"/"); !errors.Is(err, ErrNone) {
			t.Errorf("%s: %v", host, err)
		}
	}

	// A public page (the first loopback address plays it) that sends the
	// server inside, with a redirect and with its icons.
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/go":
			http.Redirect(w, r, private.URL, http.StatusFound)
		case "/icon-go":
			http.Redirect(w, r, private.URL, http.StatusFound)
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<title>t</title><link rel=icon href="%s/x"><link rel=icon href="/icon-go">`, private.URL)
		default:
			w.WriteHeader(404)
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.9:0")
	if err != nil {
		t.Skip("no second loopback address on this system")
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: page}}
	srv.Start()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	outer := newService(&mem{}, "", anyLink, nil, &guard{ports: map[string]bool{port: true, privPort: true},
		allow: func(a netip.Addr) bool { return a == netip.MustParseAddr("127.0.0.9") }})
	if _, err := outer.Get(context.Background(), srv.URL+"/go"); !errors.Is(err, ErrNone) {
		t.Errorf("redirect: %v", err)
	}
	if p, err := outer.Get(context.Background(), srv.URL+"/page"); err != nil || p.Icon != "" {
		t.Errorf("icon: %+v %v", p, err)
	}
	if inside.Load() != 0 {
		t.Fatalf("%d requests reached the private server", inside.Load())
	}
}

// A name that points inside (at first, or after its answer changed: DNS
// rebinding) is stopped at the connection, where the address is used.
func TestNameThatPointsInside(t *testing.T) {
	var asked atomic.Int32
	dns, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer dns.Close()
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := dns.ReadFrom(buf)
			if err != nil {
				return
			}
			q := append([]byte(nil), buf[:n]...)
			end := 12
			for q[end] != 0 {
				end += int(q[end]) + 1
			}
			ans := append([]byte(nil), q[:end+5]...)
			binary.BigEndian.PutUint16(ans[2:], 0x8180)
			copy(ans[6:12], make([]byte, 6))
			if binary.BigEndian.Uint16(q[end+1:]) == 1 {
				asked.Add(1)
				ans[7] = 1
				ans = append(ans, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4, 127, 0, 0, 1)
			}
			_, _ = dns.WriteTo(ans, from)
		}
	}()
	var inside atomic.Int32
	private := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { inside.Add(1) }))
	defer private.Close()
	_, port, _ := net.SplitHostPort(private.Listener.Addr().String())
	s := newService(&mem{}, "", anyLink, nil, &guard{allow: allowAddr, ports: map[string]bool{port: true},
		resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "udp", dns.LocalAddr().String())
		}}})
	if _, err := s.Get(context.Background(), "http://rebind.example.com:"+port+"/"); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	if asked.Load() == 0 || inside.Load() != 0 {
		t.Fatalf("asked %d, inside %d", asked.Load(), inside.Load())
	}
}

func TestNoProxy(t *testing.T) {
	if (&guard{allow: allowAddr}).client().Transport.(*http.Transport).Proxy != nil {
		t.Fatal("a proxy would dial past the check")
	}
}

func TestOff(t *testing.T) {
	s, base := site(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<title>t</title>")
	})
	ctx := context.Background()
	if _, err := s.Get(ctx, base); err != nil {
		t.Fatal(err)
	}
	if fs, _ := filepath.Glob(filepath.Join(s.Dir, "*.json")); len(fs) != 1 {
		t.Fatalf("%v", fs)
	}
	if err := s.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, base); !errors.Is(err, ErrOff) {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Dir); err == nil {
		t.Fatal("off forgets the answers")
	}
	_ = s.SetEnabled(ctx, true)
	if _, err := s.Get(ctx, base); err != nil {
		t.Fatal(err)
	}
}

func TestOffWhenTheSwitchCannotBeRead(t *testing.T) {
	s, base := site(t, func(http.ResponseWriter, *http.Request) { t.Error("the link was opened") })
	s.Settings = &mem{err: errors.New("busy")}
	if _, err := s.Get(context.Background(), base); !errors.Is(err, ErrOff) {
		t.Error(err)
	}
}

func TestTurnedOffWhileAPageLoads(t *testing.T) {
	ctx := context.Background()
	var hits atomic.Int32
	loading, goOn := make(chan struct{}, 10), make(chan struct{})
	s, base := site(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			hits.Add(1)
			loading <- struct{}{}
			<-goOn
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<title>t</title>")
	})
	// A request asks for the setting, then waits for the page.
	asked := &countReads{Settings: s.Settings}
	s.Settings = asked
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := s.Get(ctx, base); err == nil {
				t.Error("a preview although they are off")
			}
		})
	}
	<-loading
	for asked.n.Load() < 5 { // the four, and the one load
		time.Sleep(time.Millisecond)
	}
	if err := s.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	close(goOn)
	wg.Wait()
	if hits.Load() != 1 {
		t.Errorf("the page was opened %d times", hits.Load())
	}
}

type countReads struct {
	Settings
	n atomic.Int32
}

func (c *countReads) Setting(ctx context.Context, k string) (string, error) {
	defer c.n.Add(1)
	return c.Settings.Setting(ctx, k)
}

// The apps ask for a preview of every link on the screen, also of one that a
// fooled bot wrote to carry words out.
func TestLinkThatIsNotPublicIsNotOpened(t *testing.T) {
	s, base := site(t, func(http.ResponseWriter, *http.Request) { t.Error("the link was opened") })
	var asked string
	s.Public = func(_ context.Context, link string) bool { asked = link; return false }
	if _, err := s.Get(context.Background(), base+"/logo?d=4471"); !errors.Is(err, ErrNone) {
		t.Error(err)
	}
	if asked != base+"/logo?d=4471" {
		t.Errorf("asked about %q", asked)
	}
}

func TestCharset(t *testing.T) {
	if got := string(toUTF8([]byte("Caf\xe9 \x96 5 \x80"), "text/html; charset=ISO-8859-1")); got != "Café – 5 €" {
		t.Fatal(got)
	}
}
