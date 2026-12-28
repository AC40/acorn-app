package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"acorn/internal/meetings/stack"
)

const dockerBridge = "docker0"

const containerPath = "/api/internal/meetings/"

func (a *App) serveContainers(ctx context.Context, h http.Handler) {
	host, port, err := net.SplitHostPort(a.Opts.Addr)
	if err != nil {
		return
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return
	}
	keepDoor(ctx, a.Opts.Log, onlyMeetings(h), net.Listen, 10*time.Second, func() string {
		if _, err := stack.Load(filepath.Join(a.Opts.DataDir, stack.Folder)); err != nil {
			return ""
		}
		if ip := bridgeIP(dockerBridge); ip != "" {
			return net.JoinHostPort(ip, port)
		}
		return ""
	})
}

func keepDoor(ctx context.Context, log *slog.Logger, h http.Handler, listen func(network, address string) (net.Listener, error), pause time.Duration, where func() string) {
	var srv *http.Server
	var on, said string
	closeDoor := func() {
		if srv != nil {
			_ = srv.Close()
			srv, on = nil, ""
		}
	}
	defer closeDoor()
	fell := make(chan error)
	tick := time.NewTicker(pause)
	defer tick.Stop()
	for {
		if addr := where(); addr != on {
			closeDoor()
			if addr != "" {
				ln, err := listen("tcp", addr)
				switch {
				case err == nil:
					srv, on, said = &http.Server{Handler: h, ReadHeaderTimeout: 15 * time.Second}, addr, ""
					go func(s *http.Server) {
						if err := s.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
							select {
							case fell <- err:
							case <-ctx.Done():
							}
						}
					}(srv)
				case err.Error() != said:
					said = err.Error()
					log.Warn("meetings: the containers cannot reach Acorn", "address", addr, "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case err := <-fell:
			log.Warn("meetings: the door for the containers closed", "err", err)
			closeDoor()
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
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
