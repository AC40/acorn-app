package api

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base32"
	"net/http"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// NewPairingLink stores a long code for one device, for a link that is sent
// to somebody. Nobody guesses it, so it may work longer than six digits.
func NewPairingLink(ctx context.Context, st *store.Store, ttl time.Duration) (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := strings.ToLower(base32.StdEncoding.EncodeToString(b))
	return code, st.CreatePairingCode(ctx, code, domain.Now().Add(ttl))
}

// ConnectLink is the page that opens the app with the code. The code is
// behind "#", so browsers do not send it to any server.
func ConnectLink(server, code string) string {
	return strings.TrimRight(server, "/") + "/connect#" + code
}

//go:embed connect.html
var connectHTML []byte

func (s *Server) connectPage(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'")
	_, _ = w.Write(connectHTML)
}
