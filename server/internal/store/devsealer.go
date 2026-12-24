package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

// DevSealer is AES-GCM with a key derived from a fixed phrase. It exists for
// tests only: anyone can open what it seals. Production uses internal/vault.
type DevSealer struct{ aead cipher.AEAD }

// NewDevSealer returns a sealer for tests.
func NewDevSealer() *DevSealer {
	key := sha256.Sum256([]byte("acorn dev sealer - not for production"))
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return &DevSealer{aead: aead}
}

// Seal implements Sealer.
func (d *DevSealer) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, d.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return d.aead.Seal(nonce, nonce, plain, nil), nil
}

// Open implements Sealer.
func (d *DevSealer) Open(sealed []byte) ([]byte, error) {
	n := d.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed value too short")
	}
	return d.aead.Open(nil, sealed[:n], sealed[n:], nil)
}
