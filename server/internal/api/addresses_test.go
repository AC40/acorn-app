package api_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"acorn/internal/addresses"
	"acorn/internal/app"
	"acorn/internal/domain"
)

func TestTheServerProvesItself(t *testing.T) {
	h := newHarnessWith(t, nil, app.Options{Addr: "127.0.0.1:7777", PublicURL: "https://acorn.example.com"})
	var devices []domain.Device
	h.do("GET", "/api/devices", nil, 200, &devices)
	var list struct{ Addresses []addresses.Address }
	h.do("GET", "/api/addresses", nil, 200, &list)
	if len(list.Addresses) != 1 || list.Addresses[0] != (addresses.Address{URL: "https://acorn.example.com", Kind: "internet"}) {
		t.Fatalf("%+v", list)
	}

	token := h.token
	h.token = "" // the app asks before it sends one
	h.do("GET", "/api/addresses", nil, 401, nil)
	nonce := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("n", 32)))
	var got struct{ Proof string }
	h.do("POST", "/api/prove", map[string]string{"deviceId": devices[0].ID, "nonce": nonce}, 200, &got)
	sum := sha256.Sum256([]byte(token))
	m := hmac.New(sha256.New, []byte(hex.EncodeToString(sum[:])))
	m.Write([]byte("acorn-server-proof-v1\n" + nonce))
	if want := base64.StdEncoding.EncodeToString(m.Sum(nil)); got.Proof != want {
		t.Fatalf("proof %q, want %q", got.Proof, want)
	}
	h.do("POST", "/api/prove", map[string]string{"deviceId": "nobody", "nonce": nonce}, 401, nil)
	h.do("POST", "/api/prove", map[string]string{"deviceId": devices[0].ID, "nonce": "c2hvcnQ="}, 400, nil)
	h.do("POST", "/api/prove", map[string]string{"deviceId": devices[0].ID, "nonce": strings.Repeat("A", 2000)}, 400, nil)
}
