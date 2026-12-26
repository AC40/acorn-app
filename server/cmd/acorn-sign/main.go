// Command acorn-sign signs a release. tools/release.sh runs it; it is not part
// of the release.
//
//	acorn-sign key             prints the public key; makes the key pair when there is none
//	acorn-sign sign <folder>   signs SHA256SUMS in the folder
//	acorn-sign check <folder>  checks the signatures against the keys in the program
//
// The private key is in ~/.config/acorn-release/signing.key, or in the file
// that ACORN_SIGNING_KEY names. It is never printed.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"acorn/internal/release"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "✗ "+err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || (args[0] != "key") != (len(args) == 2) {
		return errors.New("use: acorn-sign key | sign <folder> | check <folder>")
	}
	switch args[0] {
	case "key":
		path, err := keyFile()
		if err != nil {
			return err
		}
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			if err := makeKey(path); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "A new key is in "+path+". Keep a copy in a safe place: without it nobody can sign the next release.")
		}
		key, err := readKey(path)
		if err != nil {
			return err
		}
		fmt.Println(public(key))
		return nil
	case "sign":
		path, err := keyFile()
		if err != nil {
			return err
		}
		key, err := readKey(path)
		if err != nil {
			return err
		}
		sums := filepath.Join(args[1], "SHA256SUMS")
		b, err := os.ReadFile(sums)
		if err != nil {
			return err
		}
		plain, ssh := release.Sign(key, b)
		return errors.Join(os.WriteFile(sums+".sig", plain, 0o644), os.WriteFile(sums+".sshsig", ssh, 0o644))
	case "check":
		var files [3][]byte
		for i, end := range []string{"", ".sig", ".sshsig"} {
			var err error
			if files[i], err = os.ReadFile(filepath.Join(args[1], "SHA256SUMS"+end)); err != nil {
				return err
			}
		}
		return release.Check(release.Keys, files[0], files[1], files[2])
	}
	return fmt.Errorf("unknown: %s", args[0])
}

func public(key ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

func keyFile() (string, error) {
	if p := os.Getenv("ACORN_SIGNING_KEY"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config/acorn-release/signing.key"), err
}

func makeKey(path string) error {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// O_EXCL: a key that is there is never replaced.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der}), f.Close())
}

func readKey(path string) (ed25519.PrivateKey, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("the key for releases is missing: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("others can read %s. Run: chmod 600 %s", path, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if block, _ := pem.Decode(b); block != nil {
		if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if key, ok := key.(ed25519.PrivateKey); ok {
				return key, nil
			}
		}
	}
	return nil, fmt.Errorf("%s holds no Ed25519 key", path)
}
