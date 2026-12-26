package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"

	"acorn/internal/addresses"
	"acorn/internal/httpx"
)

// An app that knows several addresses of this server must not send its token
// to one before it knows who answers there: 192.168.1.20 is another machine in
// another network. So the app sends a random number first, and the server
// answers with a code over it that only this server can make: the key is the
// hash of the token of that device, which both sides have and nobody has sent.
//
// The code proves who made it, not who carries it. Over plain http, somebody
// between the app and the server can pass it on, as they can read the token.

// proofText stands before the number, so that the code is good for nothing else.
const proofText = "acorn-server-proof-v1\n"

func (s *Server) addressRoutes() {
	s.public("POST /api/prove", s.prove)
	s.device("GET /api/addresses", func(w http.ResponseWriter, r *http.Request) error {
		httpx.Write(w, 200, map[string]any{"addresses": addresses.List(s.Addr, s.PublicURL)})
		return nil
	})
}

func (s *Server) prove(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		DeviceID string `json:"deviceId"`
		Nonce    string `json:"nonce"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	if err := decode(r, &in); err != nil {
		return err
	}
	if n, err := base64.StdEncoding.DecodeString(in.Nonce); err != nil || len(n) != 32 {
		return invalidErr("nonce must be 32 random bytes in base64")
	}
	hash, err := s.Store.DeviceTokenHash(r.Context(), in.DeviceID)
	if err != nil {
		return notSignedIn(err)
	}
	httpx.Write(w, 200, map[string]string{"proof": serverProof(hash, in.Nonce)})
	return nil
}

func serverProof(tokenHash, nonce string) string {
	m := hmac.New(sha256.New, []byte(tokenHash))
	m.Write([]byte(proofText + nonce))
	return base64.StdEncoding.EncodeToString(m.Sum(nil))
}
