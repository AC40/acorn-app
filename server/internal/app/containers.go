package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"acorn/internal/meetings/stack"
)

// dockerBridge is the network card by which containers reach this machine
// ("host.docker.internal"). Another one in tests.
var dockerBridge = "docker0"

// containerPath is all that containers may ask for there.
const containerPath = "/api/internal/meetings/"

// serveContainers opens one more door, for the containers that join calls.
// A server with a domain listens only on this machine itself, and containers
// cannot come in there: the sound of a call would not reach Acorn. The door is
// there only while Acorn's own joiner is, and leads only to its route.
func (a *App) serveContainers(ctx context.Context, h http.Handler) {
	host, port, err := net.SplitHostPort(a.Opts.Addr)
	if err != nil {
		return
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return // the usual door is open to them
	}
	var srv *http.Server
	var on string
	closeDoor := func() {
		if srv != nil {
			_ = srv.Close()
			srv, on = nil, ""
		}
	}
	defer closeDoor()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		ip := ""
		if _, err := stack.Load(filepath.Join(a.Opts.DataDir, stack.Folder)); err == nil {
			ip = bridgeIP(dockerBridge)
		}
		if ip != on {
			closeDoor()
			if ip != "" {
				if ln, err := net.Listen("tcp", net.JoinHostPort(ip, port)); err != nil {
					a.Opts.Log.Warn("meetings: the containers cannot reach Acorn", "address", ip, "err", err)
				} else {
					srv, on = &http.Server{Handler: onlyMeetings(h), ReadHeaderTimeout: 15 * time.Second}, ip
					go func(s *http.Server) {
						if err := s.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
							a.Opts.Log.Warn("meetings: the door for the containers closed", "err", err)
						}
					}(srv)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func onlyMeetings(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, containerPath) || strings.Contains(r.URL.Path, "..") {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func bridgeIP(name string) string {
	card, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, _ := card.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return ""
}
