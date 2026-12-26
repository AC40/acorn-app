package sites

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"sync"
	"time"

	"acorn/internal/sandbox"
)

// door is the proxy of one bot. It speaks what every program knows from
// HTTP_PROXY: CONNECT for https and everything else that has a name and a
// port, and whole addresses for plain http.
type door struct {
	s     *Service
	botID string
	l     net.Listener
	srv   *http.Server
	plain *httputil.ReverseProxy

	mu    sync.Mutex
	conns map[*conn]bool
}

// conn is a connection to the outside. The door knows it until it is closed,
// so that a change of the list can end it.
type conn struct {
	net.Conn
	d    *door
	host string // "" is Acorn itself, which is always open
}

func (c *conn) Close() error {
	c.d.mu.Lock()
	delete(c.d.conns, c)
	c.d.mu.Unlock()
	return c.Conn.Close()
}

// CloseWrite says that no more comes from this side.
func (c *conn) CloseWrite() error {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return c.Close()
}

func newDoor(s *Service, botID string, l net.Listener) *door {
	d := &door{s: s, botID: botID, l: l, conns: map[*conn]bool{}}
	trouble := slog.NewLogLogger(s.cfg.Log.Handler(), slog.LevelWarn)
	d.plain = &httputil.ReverseProxy{
		Transport: transport(d.dial),
		ErrorLog:  trouble,
		Rewrite: func(r *httputil.ProxyRequest) {
			// The name in the address was checked, so it is the one that counts.
			r.Out.Host = r.In.URL.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			sayWhy(w, r.URL.Hostname(), err)
		},
	}
	d.srv = &http.Server{Handler: d, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, ErrorLog: trouble}
	go func() {
		if err := d.srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.cfg.Log.Error("sites: the proxy of a bot ended", "bot", botID, "err", err)
		}
	}()
	return d
}

// sayWhy answers a program that did not get to a website.
func sayWhy(w http.ResponseWriter, host string, err error) {
	var b *BlockedError
	if errors.As(err, &b) {
		w.Header().Set("X-Acorn-Blocked", b.Host)
		http.Error(w, b.Error(), http.StatusForbidden)
		return
	}
	http.Error(w, "Acorn could not reach "+host+": "+err.Error(), http.StatusBadGateway)
}

func (d *door) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		d.connect(w, r)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		http.Error(w, "This is the way of a bot to the internet, not a website.", http.StatusBadRequest)
		return
	}
	if err := d.s.refuse(r.Context(), d.botID, r.URL.Hostname()); err != nil {
		sayWhy(w, r.URL.Hostname(), err)
		return
	}
	d.plain.ServeHTTP(w, r)
}

func (d *door) connect(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || port == "" {
		http.Error(w, "CONNECT needs a name and a port.", http.StatusBadRequest)
		return
	}
	var out net.Conn
	if r.Host == sandbox.AcornHost {
		// The server itself: the bot's tools live there, behind its token.
		if out, err = (&net.Dialer{Timeout: 5 * time.Second}).DialContext(r.Context(), "tcp", d.s.cfg.Acorn); err == nil {
			out = d.keep(out, "")
		}
	} else if err = d.s.refuse(r.Context(), d.botID, host); err == nil {
		out, err = d.dial(r.Context(), "tcp", net.JoinHostPort(host, port))
	}
	if err != nil {
		sayWhy(w, host, err)
		return
	}
	defer out.Close()
	in, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer in.Close()
	_ = in.SetDeadline(time.Time{})
	if _, err := io.WriteString(in, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	pipe(in, buf.Reader, out)
}

// pipe copies both ways until both are done. from is in with what was read
// from it already.
func pipe(in net.Conn, from io.Reader, out net.Conn) {
	done := make(chan struct{}, 2)
	one := func(dst net.Conn, src io.Reader) {
		_, err := io.Copy(dst, src)
		if c, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
			_ = c.CloseWrite()
		} else {
			_ = dst.Close()
		}
		done <- struct{}{}
	}
	go one(out, from)
	go one(in, out)
	<-done
	<-done
}

func (d *door) keep(c net.Conn, host string) *conn {
	k := &conn{Conn: c, d: d, host: host}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.conns[k] = true
	return k
}

// dial opens a connection to a website that the bot may open.
func (d *door) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	c, err := d.s.dial(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	k := d.keep(c, host)
	// The user can close the website while it is dialled, and recheck did not
	// see this connection then.
	if err := d.s.Check(ctx, d.botID, host); err != nil {
		_ = k.Close()
		return nil, err
	}
	return k, nil
}

func (d *door) open() []*conn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Collect(maps.Keys(d.conns))
}

func (d *door) recheck(ctx context.Context) {
	for _, c := range d.open() {
		if c.host != "" && d.s.Check(ctx, d.botID, c.host) != nil {
			_ = c.Close()
		}
	}
}

func (d *door) close() {
	_ = d.srv.Close()
	_ = d.l.Close() // the server does not know it before Serve has begun
	for _, c := range d.open() {
		_ = c.Close()
	}
}
