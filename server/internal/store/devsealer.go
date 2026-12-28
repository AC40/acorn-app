package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

type DevSealer struct{ aead cipher.AEAD }

func NewDevSealer() *DevSealer {
	key := sha256.Sum256([]byte("acorn dev sealer - not for production"))
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return &DevSealer{aead: aead}
}

func (d *DevSealer) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, d.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return d.aead.Seal(nonce, nonce, plain, nil), nil
}

func (d *DevSealer) Open(sealed []byte) ([]byte, error) {
	n := d.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed value too short")
	}
	return d.aead.Open(nil, sealed[:n], sealed[n:], nil)
}
