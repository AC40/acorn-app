package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// Keys are the public keys (Ed25519, base64) a release may be signed with. One
// signature is enough. A new key is added here in a release that the old key
// still signs; the old one goes when nobody uses versions without the new one.
// deploy/install.sh, deploy/install-mac-app.sh and AcornKit's Release.swift
// hold the same list (a test compares them).
var Keys = []string{"O8KqWtTdfbPvlsO2VOd2oFW9FP56+AJmfh3C1iwGeHg="}

// AnyRelease in place of a key takes releases without a signature.
const AnyRelease = "none"

const sshNamespace = "acorn-release"

// ErrUnsigned and ErrSignature say why a release is refused.
var (
	ErrUnsigned  = errors.New("this release is not signed, so it was not installed. Report this if it comes from the page of Acorn. For releases of your own, set ACORN_RELEASE_KEY (docs/SELF-HOSTING.md)")
	ErrSignature = errors.New("the signature of this release is wrong, so it was not installed. Somebody may have changed it. Try again later, and report it if this stays")
)

// verify says whether one of the keys signed the message.
func verify(keys []string, message, signature []byte) (bool, error) {
	for _, k := range keys {
		pub, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return false, fmt.Errorf("%q is no release key. It is 44 characters long; tools/release.sh key prints it", k)
		}
		if ed25519.Verify(pub, message, signature) {
			return true, nil
		}
	}
	return false, nil
}

// Sign makes the two signatures of SHA256SUMS: the plain one (64 bytes,
// SHA256SUMS.sig), and one for ssh-keygen (SHA256SUMS.sshsig), because the
// openssl of a Mac knows no Ed25519.
func Sign(key ed25519.PrivateKey, sums []byte) (plain, ssh []byte) {
	return ed25519.Sign(key, sums), pem.EncodeToMemory(&pem.Block{Type: "SSH SIGNATURE",
		Bytes: sshBlob(key.Public().(ed25519.PublicKey), ed25519.Sign(key, sshMessage(sums)))})
}

// Check fails when one of the two signatures is not from one of the keys.
func Check(keys []string, sums, plain, ssh []byte) error {
	if ok, err := verify(keys, sums, plain); err != nil || !ok {
		return errors.Join(ErrSignature, err)
	}
	block, _ := pem.Decode(ssh)
	if block == nil || len(block.Bytes) < ed25519.SignatureSize {
		return errors.New("the signature for ssh-keygen is broken")
	}
	sig := block.Bytes[len(block.Bytes)-ed25519.SignatureSize:]
	for _, k := range keys {
		pub, _ := base64.StdEncoding.DecodeString(k)
		if ed25519.Verify(pub, sshMessage(sums), sig) && bytes.Equal(block.Bytes, sshBlob(pub, sig)) {
			return nil
		}
	}
	return errors.New("the signature for ssh-keygen is wrong")
}

// The format is in the file PROTOCOL.sshsig of OpenSSH.
func sshMessage(sums []byte) []byte {
	h := sha512.Sum512(sums)
	return append([]byte("SSHSIG"), sshStrings([]byte(sshNamespace), nil, []byte("sha512"), h[:])...)
}

func sshBlob(pub ed25519.PublicKey, sig []byte) []byte {
	kind := []byte("ssh-ed25519")
	return append([]byte("SSHSIG\x00\x00\x00\x01"), sshStrings(sshStrings(kind, pub), []byte(sshNamespace), nil, []byte("sha512"), sshStrings(kind, sig))...)
}

func sshStrings(parts ...[]byte) (out []byte) {
	for _, p := range parts {
		out = append(binary.BigEndian.AppendUint32(out, uint32(len(p))), p...)
	}
	return out
}

// keysFor are the keys for a source. A source of one's own can have its own
// keys, or none; what comes from DefaultURL is always checked.
func keysFor(url, own string) (keys []string, any bool) {
	if keys = strings.Fields(own); url == DefaultURL || len(keys) == 0 {
		return Keys, false
	}
	return keys, len(keys) == 1 && keys[0] == AnyRelease
}
