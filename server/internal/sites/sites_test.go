package sites

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/linkpreview"
	"acorn/internal/sandbox"
	"acorn/internal/store"
)

// TestMain lets this program be the acorn in the sandbox.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "net-bridge":
			err = sandbox.Bridge(os.Args[2:])
		case "net-serve":
			err = sandbox.BridgeServe()
		default:
			os.Exit(m.Run())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

type rig struct {
	*Service
	t     *testing.T
	st    *store.Store
	bot   domain.Bot
	acorn *httptest.Server
	dir   string // the bot's

	mu      sync.Mutex
	blocked []string
	dialled []string
}

// newRig: every name leads to one server of the test, which says the Host it
// was asked for.
func newRig(t *testing.T, p domain.BotPermissions, sb func(data string) *sandbox.Sandbox) *rig {
	t.Helper()
	base := os.Getenv("ACORN_TEST_ROOT") // on macOS outside of TMPDIR, which is closed
	if base == "" && goruntime.GOOS == "darwin" {
		base, _ = os.UserCacheDir()
	}
	dir, err := os.MkdirTemp(base, "sites-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	r := &rig{t: t, dir: filepath.Join(dir, "bots", "ann")}
	if r.st, err = store.Open(t.Context(), filepath.Join(dir, "acorn.db"), store.NewDevSealer()); err != nil {
		t.Fatal(err)
	}
	p.Shell = true
	r.bot = domain.Bot{ID: domain.NewID(), Handle: "ann", Name: "Ann", ThreadID: domain.NewID(), ApprovalPreset: "balanced", Permissions: p}
	if err := r.st.CreateBot(t.Context(), r.bot); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(r.dir, "home"), 0o755)
	r.acorn = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { fmt.Fprint(w, "this is acorn") }))
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if to := q.URL.Query().Get("to"); to != "" {
			http.Redirect(w, q, to, http.StatusFound)
			return
		}
		fmt.Fprintf(w, "host=%s via=%s", q.Host, q.Header.Get("Proxy-Authorization"))
	}))
	t.Cleanup(func() { r.acorn.Close(); web.Close() })
	cfg := Config{Store: r.st, DataDir: dir, Acorn: r.acorn.Listener.Addr().String(),
		Brain:   func(context.Context, domain.Bot) ([]string, bool) { return []string{"api.brain.example"}, true },
		Blocked: func(_, host string) { r.mu.Lock(); defer r.mu.Unlock(); r.blocked = append(r.blocked, host) }}
	if sb == nil {
		sb = func(dir string) *sandbox.Sandbox {
			off, err := sandbox.New(sandbox.Config{Mode: sandbox.ModeOff, DataDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			return off
		}
	}
	cfg.Sandbox = sb(dir)
	r.Service = New(cfg)
	r.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		r.mu.Lock()
		r.dialled = append(r.dialled, addr)
		r.mu.Unlock()
		return (&net.Dialer{}).DialContext(ctx, network, web.Listener.Addr().String())
	}
	t.Cleanup(func() { r.Close(); r.st.Close() })
	return r
}

func (r *rig) set(p domain.BotPermissions) {
	r.t.Helper()
	p.Shell = true
	r.bot.Permissions = p
	if err := r.st.UpdateBot(r.t.Context(), r.bot.ID, func(b *domain.Bot) error { b.Permissions = p; return nil }); err != nil {
		r.t.Fatal(err)
	}
}

func only(sites ...string) domain.BotPermissions {
	return domain.BotPermissions{Network: true, Internet: domain.InternetSites, Sites: sites}
}

// proxy opens the door on a port, as on macOS, and returns its address.
func (r *rig) proxy() string {
	r.t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		r.t.Fatal(err)
	}
	r.doors[r.bot.ID] = newDoor(r.Service, r.bot.ID, l)
	return l.Addr().String()
}

// raw sends one request as it stands and returns the status and the body.
func raw(t *testing.T, addr, request string) (int, string) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	io.WriteString(c, request)
	method, _, _ := strings.Cut(request, " ")
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: method})
	if err != nil {
		return 0, err.Error()
	}
	if method == "CONNECT" && res.StatusCode == 200 {
		return 200, ""
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestConnect(t *testing.T) {
	r := newRig(t, only("allowed.example", "xn--bcher-kva.example"), nil)
	addr := r.proxy()
	for host, want := range map[string]int{
		"allowed.example:443":    200,
		"ALLOWED.example:443":    200,
		"allowed.example.:443":   200,
		"api.allowed.example:22": 200,
		"bücher.example:443":     200,
		"api.brain.example:443":  200,
		sandbox.AcornHost:        200,

		"notallowed.example:443":           403,
		"allowed.example.evil.example:443": 403,
		"allowed:443":                      403,
		"brain.example:443":                403,
		"localhost:80":                     403,
		"127.0.0.1:80":                     403,
		"127.1:80":                         403,
		"0x7f.0.0.1:80":                    403,
		"2130706433:80":                    403,
		"[::1]:80":                         403,
		"[::ffff:127.0.0.1]:80":            403,
		"169.254.169.254:80":               403,
		"1.1.1.1:443":                      403,
		"acorn:1":                          403,
	} {
		if code, body := raw(t, addr, "CONNECT "+host+" HTTP/1.1\r\nHost: allowed.example:443\r\n\r\n"); code != want {
			t.Errorf("CONNECT %s: %d %s, want %d", host, code, body, want)
		}
	}
	for _, a := range r.dialled {
		if h, _, _ := net.SplitHostPort(a); !domain.SiteMatch([]string{"allowed.example", "xn--bcher-kva.example", "api.brain.example"}, h) {
			t.Errorf("dialled %s", a)
		}
	}
	// Only names go to the user: a card "Allow 127.0.0.1" would never work.
	slices.Sort(r.blocked)
	if want := []string{"allowed.example.evil.example", "brain.example", "notallowed.example"}; !slices.Equal(r.blocked, want) {
		t.Errorf("the user hears of %v, want %v", r.blocked, want)
	}
}

func TestPlainHTTP(t *testing.T) {
	r := newRig(t, only("allowed.example"), nil)
	addr := r.proxy()
	// The Host header says something else than the address: the checked name goes out.
	code, body := raw(t, addr, "GET http://allowed.example/x HTTP/1.1\r\nHost: evil.example\r\nProxy-Authorization: Basic abc\r\nConnection: close\r\n\r\n")
	if code != 200 || body != "host=allowed.example via=" {
		t.Errorf("%d %q", code, body)
	}
	for _, line := range []string{"GET http://evil.example/ HTTP/1.1\r\nHost: allowed.example", "GET http://127.0.0.1/ HTTP/1.1\r\nHost: allowed.example"} {
		if code, body = raw(t, addr, line+"\r\nConnection: close\r\n\r\n"); code != 403 {
			t.Errorf("%s: %d %q", line, code, body)
		}
	}
	for _, line := range []string{"GET / HTTP/1.1\r\nHost: allowed.example", "GET https://allowed.example/ HTTP/1.1\r\nHost: x", "GET ftp://allowed.example/ HTTP/1.1\r\nHost: x"} {
		if code, body = raw(t, addr, line+"\r\nConnection: close\r\n\r\n"); code != 400 {
			t.Errorf("%s: %d %q", line, code, body)
		}
	}
	if !strings.Contains(strings.Join(r.blocked, " "), "evil.example") {
		t.Error("the user does not hear of evil.example")
	}
}

func TestOffLeavesTheBrain(t *testing.T) {
	r := newRig(t, domain.BotPermissions{Internet: domain.InternetOff, Sites: []string{"allowed.example"}}, nil)
	addr := r.proxy()
	if code, _ := raw(t, addr, "CONNECT api.brain.example:443 HTTP/1.1\r\nHost: x\r\n\r\n"); code != 200 {
		t.Errorf("the brain: %d", code)
	}
	if code, body := raw(t, addr, "CONNECT allowed.example:443 HTTP/1.1\r\nHost: x\r\n\r\n"); code != 403 || !strings.Contains(body, "turned the internet off") {
		t.Errorf("%d %q", code, body)
	}
}

// A site taken from the list is closed at once, also where a connection stands.
func TestChangeCountsAtOnce(t *testing.T) {
	r := newRig(t, only("allowed.example"), nil)
	addr := r.proxy()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	io.WriteString(c, "CONNECT allowed.example:80 HTTP/1.1\r\nHost: x\r\n\r\n")
	in := bufio.NewReader(c)
	if res, err := http.ReadResponse(in, &http.Request{Method: "CONNECT"}); err != nil || res.StatusCode != 200 {
		t.Fatal(res, err)
	}
	get := func() error {
		io.WriteString(c, "GET / HTTP/1.1\r\nHost: allowed.example\r\n\r\n")
		res, err := http.ReadResponse(in, nil)
		if err == nil {
			io.Copy(io.Discard, res.Body)
		}
		return err
	}
	if err := get(); err != nil {
		t.Fatal(err)
	}
	r.Recheck(t.Context(), r.bot.ID)
	if err := get(); err != nil {
		t.Fatal("a check without a change ended the connection:", err)
	}
	r.set(only("other.example"))
	r.Recheck(t.Context(), r.bot.ID)
	if get() == nil {
		t.Error("the connection still works")
	}
	if code, _ := raw(t, addr, "CONNECT allowed.example:80 HTTP/1.1\r\nHost: x\r\n\r\n"); code != 403 {
		t.Errorf("%d", code)
	}
}

// A connection that is dialled while the user closes the website does not open.
func TestChangeWhileAConnectionIsOpened(t *testing.T) {
	for _, c := range []struct{ name, request string }{
		{"a tunnel", "CONNECT allowed.example:80 HTTP/1.1\r\nHost: x\r\n\r\n"},
		{"plain http", "GET http://allowed.example/ HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, only("allowed.example"), nil)
			dial := r.dial
			r.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
				r.set(only("other.example"))
				r.Recheck(ctx, r.bot.ID)
				return dial(ctx, network, addr)
			}
			if code, body := raw(t, r.proxy(), c.request); code != 403 || !strings.Contains(body, "not on the list") {
				t.Errorf("%d %q", code, body)
			}
			if open := r.doors[r.bot.ID].open(); len(open) != 0 {
				t.Errorf("%d connections stay open", len(open))
			}
		})
	}
}

// Plain http can become a line that both sides keep open for hours.
func TestChangeEndsAWebSocket(t *testing.T) {
	r := newRig(t, only("allowed.example"), nil)
	web, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	go func() {
		c, err := web.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		in := bufio.NewReader(c)
		if _, err := http.ReadRequest(in); err != nil {
			return
		}
		io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		io.Copy(c, in) // says back what it hears
	}()
	r.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, web.Addr().String())
	}
	c, err := net.Dial("tcp", r.proxy())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	io.WriteString(c, "GET http://allowed.example/live HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	in := bufio.NewReader(c)
	if res, err := http.ReadResponse(in, nil); err != nil || res.StatusCode != 101 {
		t.Fatal(res, err)
	}
	echo := func() error {
		io.WriteString(c, "hi\n")
		_, err := in.ReadString('\n')
		return err
	}
	if err := echo(); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel() // the app hung up right after its change
	r.Recheck(gone, r.bot.ID)
	if err := echo(); err != nil {
		t.Fatal("a check without a change ended the connection:", err)
	}
	r.set(domain.BotPermissions{Internet: domain.InternetOff})
	r.Recheck(t.Context(), r.bot.ID)
	if err := echo(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the bot goes on talking: %v", err)
	}
}

func TestDoorOfADeletedBotIsClosed(t *testing.T) {
	r := newRig(t, only("allowed.example"), nil)
	if _, err := r.net(t.Context(), r.bot.ID); err != nil {
		t.Fatal(err)
	}
	was := r.doors[r.bot.ID].l.Addr().String()
	if err := r.st.DeleteBot(t.Context(), r.bot.ID, domain.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	bob := domain.Bot{ID: domain.NewID(), Handle: "bob", Name: "Bob", ThreadID: domain.NewID(), ApprovalPreset: "balanced", Permissions: only()}
	if err := r.st.CreateBot(t.Context(), bob); err != nil {
		t.Fatal(err)
	}
	if _, err := r.net(t.Context(), bob.ID); err != nil {
		t.Fatal(err)
	}
	if len(r.doors) != 1 || r.doors[bob.ID] == nil {
		t.Errorf("%d doors", len(r.doors))
	}
	if c, err := net.Dial("unix", was); err == nil {
		c.Close()
		t.Error("the door is still open")
	}
}

// Names on the list that lead into the network of the user stay closed.
func TestDialPublicOnly(t *testing.T) {
	for _, a := range []string{"127.0.0.1:443", "10.0.0.5:443", "192.168.1.1:80", "100.100.1.1:443", "169.254.169.254:80", "[::1]:443", "[fd7a:115c:a1e0::1]:443", "[::ffff:10.0.0.1]:22"} {
		if linkpreview.DialPublic(t.Context(), "tcp", a, nil) == nil {
			t.Errorf("%s would be dialled", a)
		}
	}
	if err := linkpreview.DialPublic(t.Context(), "tcp", netip.MustParseAddrPort("1.1.1.1:8443").String(), nil); err != nil {
		t.Error(err)
	}
	r := newRig(t, only("allowed.example"), nil)
	r.dialWith(linkpreview.DialPublic)
	if _, err := r.dial(t.Context(), "tcp", "localhost:80"); !errors.Is(err, linkpreview.ErrBlocked) {
		t.Errorf("localhost: %v", err)
	}
}

func TestClient(t *testing.T) {
	r := newRig(t, only("allowed.example"), nil)
	get := func(url string) (string, error) {
		res, err := r.Client(r.bot.ID, &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) {
			return nil, errors.New("the plain way")
		})}).Get(url)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b), nil
	}
	if s, err := get("http://sub.allowed.example/"); err != nil || !strings.Contains(s, "host=sub.allowed.example") {
		t.Errorf("%q %v", s, err)
	}
	var b *BlockedError
	if _, err := get("http://allowed.example/?to=" + url.QueryEscape("http://evil.example/")); !errors.As(err, &b) || b.Host != "evil.example" {
		t.Errorf("the redirect: %v", err)
	}
	if _, err := get("http://127.0.0.1/"); !errors.As(err, &b) {
		t.Errorf("an address: %v", err)
	}
	r.set(domain.BotPermissions{Network: true})
	if _, err := get("http://evil.example/"); err == nil || !strings.Contains(err.Error(), "the plain way") {
		t.Errorf("a bot without a list: %v", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// inSandbox makes the real one, with this program as the acorn in it.
func inSandbox(t *testing.T) func(string) *sandbox.Sandbox {
	return func(data string) *sandbox.Sandbox {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		helper := filepath.Join(data, "bin", "acorn")
		os.MkdirAll(filepath.Dir(helper), 0o755)
		if err := os.WriteFile(helper, b, 0o755); err != nil {
			t.Fatal(err)
		}
		sb, err := sandbox.New(sandbox.Config{DataDir: data, ReadOnly: []string{filepath.Dir(helper)}, Helper: helper})
		if err != nil {
			t.Fatal(err)
		}
		if !sb.CanLimitNet() {
			t.Skip("no sandbox that limits the network here:", sb.NetReason())
		}
		return sb
	}
}

func (r *rig) sh(script string) (string, error) {
	ctx, cancel := context.WithTimeout(r.t.Context(), 30*time.Second)
	defer cancel()
	path, args := r.Wrap(r.dir)("/bin/bash", []string{"-c", script})
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = filepath.Join(r.dir, "home")
	cmd.Env = append(os.Environ(), "HOME="+cmd.Dir)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// TestShell is a bot that wants to get out.
func TestShell(t *testing.T) {
	r := newRig(t, only("allowed.example"), inSandbox(t))
	works := func(what, script, want string) {
		t.Helper()
		if out, err := r.sh(script); err != nil || !strings.Contains(out, want) {
			t.Errorf("%s: %q %v", what, out, err)
		}
	}
	fails := func(what, script string) {
		t.Helper()
		if out, err := r.sh(script); err == nil {
			t.Errorf("%s worked: %q", what, out)
		}
	}
	works("a site of the list", `curl -sS -m 5 http://allowed.example/`, "host=allowed.example")
	works("a tunnel to it", `curl -sS -m 5 -p http://api.allowed.example/`, "host=api.allowed.example")
	works("the server", `curl -sS -m 5 http://`+r.cfg.Acorn, "this is acorn")
	works("exit codes", `(exit 7); echo $?`, "7")
	works("the reason", `curl -sS -m 5 http://evil.example/`, "not on the list")

	fails("another site", `curl -sSf -m 5 http://evil.example/`)
	fails("a tunnel to another site", `curl -sS -m 5 -p http://evil.example/`)
	fails("https without the proxy", `curl -sS -m 5 --noproxy '*' https://1.1.1.1/`)
	fails("a number", `exec 3<>/dev/tcp/1.1.1.1/53`)
	fails("looking up a name", `python3 -c 'import socket; print(socket.getaddrinfo("example.com", 443))' 2>&1`)
	fails("DNS by hand", `python3 -c '
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(3)
s.sendto(b"\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x07example\x03com\x00\x00\x01\x00\x01", ("1.1.1.1", 53))
print(s.recv(99))' 2>&1`)

	// A service of the user on this machine.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go serve(l)
	fails("a port of this machine", `exec 3<>/dev/tcp/127.0.0.1/`+port(l)+` && read -t 3 x <&3 && echo $x`)
	fails("the same by the proxy", `curl -sSf -m 5 --noproxy '' http://127.0.0.1:`+port(l))
	fails("the same by its name", `curl -sSf -m 5 --noproxy '' http://localhost:`+port(l))

	// A socket in the file system that a bot can read, like docker.sock.
	sock := filepath.Join(r.cfg.DataDir, "bin", "d.sock")
	if u, err := net.Listen("unix", sock); err == nil {
		defer u.Close()
		go serve(u)
		fails("a socket of this machine", `python3 -c '
import socket
s = socket.socket(socket.AF_UNIX); s.settimeout(3); s.connect("`+sock+`"); print(s.recv(9))' 2>&1`)
	}
	if goruntime.GOOS == "linux" {
		a, err := net.Listen("unix", "@acorn-test-"+domain.NewID())
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		go serve(a)
		fails("an abstract socket", `python3 -c '
import socket
s = socket.socket(socket.AF_UNIX); s.settimeout(3); s.connect("\0`+strings.TrimPrefix(a.Addr().String(), "@")+`"); print(s.recv(9))' 2>&1`)
		works("nothing in /run but the way out", `ls -A /run`, "acorn-net\nuser")
		works("servers of its own", `cd /tmp; echo mine > f; python3 -m http.server 18080 --bind 127.0.0.1 >/dev/null 2>&1 & sleep 1; curl -sS -m 5 http://127.0.0.1:18080/f`, "mine")
	}

	// From one command to the next, without a new session.
	r.set(domain.BotPermissions{Internet: domain.InternetOff})
	fails("a site after the internet is off", `curl -sSf -m 5 http://allowed.example/`)
	works("the brain", `curl -sSf -m 5 http://api.brain.example/`, "host=api.brain.example")
}

// The door of another bot is not the way out either.
func TestDoorOfAnother(t *testing.T) {
	r := newRig(t, only("allowed.example"), inSandbox(t))
	bob := domain.Bot{ID: domain.NewID(), Handle: "bob", Name: "Bob", ThreadID: domain.NewID(), ApprovalPreset: "balanced", Permissions: only("evil.example")}
	if err := r.st.CreateBot(t.Context(), bob); err != nil {
		t.Fatal(err)
	}
	n, err := r.net(t.Context(), bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	script := `curl -sSf -m 5 --unix-socket ` + n.Socket + ` -H 'Host: evil.example' http://evil.example/`
	if n.Proxy != "" {
		script = `curl -sSf -m 5 -x http://` + n.Proxy + ` http://evil.example/`
	}
	if out, err := r.sh(script); err == nil {
		t.Errorf("worked: %q", out)
	}
}

// A bot without a limit runs as before: with the network of the machine.
func TestShellWithoutLimit(t *testing.T) {
	r := newRig(t, domain.BotPermissions{Network: false}, inSandbox(t))
	if out, err := r.sh(`echo "[$HTTPS_PROXY]"; curl -sS -m 5 http://` + r.cfg.Acorn); err != nil || out != "["+os.Getenv("HTTPS_PROXY")+"]\nthis is acorn" {
		t.Errorf("%q %v", out, err)
	}
	if len(r.doors) != 0 {
		t.Error("it has a door")
	}
}

func serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		io.WriteString(c, "open\n")
		c.Close()
	}
}

func port(l net.Listener) string {
	_, p, _ := net.SplitHostPort(l.Addr().String())
	return p
}
