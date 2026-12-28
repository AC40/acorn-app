package app

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

type front struct {
	secure, plain     *http.Server
	secureLn, plainLn net.Listener
	certificate       *autocert.Manager
	domain            string
}

func newFront(domain, dataDir, secure, plain string, h http.Handler) (*front, error) {
	f := &front{domain: domain, certificate: &autocert.Manager{
		Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(domain), Cache: autocert.DirCache(filepath.Join(dataDir, "certs"))}}
	if u := os.Getenv("ACORN_ACME_URL"); u != "" {
		f.certificate.Client = &acme.Client{DirectoryURL: u}
	}
	var err error
	if f.secureLn, err = net.Listen("tcp", secure); err != nil {
		return nil, frontError(err)
	}
	if f.plainLn, err = net.Listen("tcp", plain); err != nil {
		f.secureLn.Close()
		return nil, frontError(err)
	}
	f.secure = &http.Server{Handler: h, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, ErrorLog: slog.NewLogLogger(slog.DiscardHandler, 0),
		TLSConfig: &tls.Config{GetCertificate: f.certificate.GetCertificate, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1", acme.ALPNProto}}}
	f.plain = &http.Server{Handler: f.certificate.HTTPHandler(nil), ReadHeaderTimeout: 15 * time.Second, ErrorLog: slog.NewLogLogger(slog.DiscardHandler, 0)}
	return f, nil
}

func frontError(err error) error {
	return fmt.Errorf("a server with a domain needs the ports 443 and 80: %w\n  The installer allows them for this user (sudo, on a machine of its own)", err)
}

func (f *front) serve(ctx context.Context, log *slog.Logger, errc chan<- error) {
	go func() { errc <- f.secure.ServeTLS(f.secureLn, "", "") }()
	go func() { errc <- f.plain.Serve(f.plainLn) }()
	go func() {
		for wait := 90 * time.Second; ; wait = 15 * time.Minute {
			_, err := f.certificate.GetCertificate(&tls.ClientHelloInfo{ServerName: f.domain,
				CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}, SupportedCurves: []tls.CurveID{tls.CurveP256}, SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256}})
			if err == nil {
				log.Info("https: the certificate is ready", "domain", f.domain)
				return
			}
			log.Warn("https: no certificate yet; does the domain point to this machine, and are ports 80 and 443 open?", "domain", f.domain, "again", wait, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
}

func callProxy(livekit string) http.Handler {
	u, err := url.Parse(livekit)
	if err != nil {
		return http.NotFoundHandler()
	}
	u.Scheme = "http"
	return &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(u) }, ErrorLog: slog.NewLogLogger(slog.DiscardHandler, 0)}
}
