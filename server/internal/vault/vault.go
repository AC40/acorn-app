// Package vault encrypts secret values at rest and keeps secret values out of
// text that goes back to a model.
//
// Encryption: AES-256-GCM. The master key comes from the environment variable
// ACORN_MASTER_KEY (base64, 32 bytes) or from the key file data/master.key
// (base64 text, mode 0600, created on first use).
//
// Sealed format: 0x01 | keyID (4 bytes) | nonce (12 bytes) | ciphertext+tag.
// keyID is the first 4 bytes of SHA-256(key). It lets a Keyring open values
// that were sealed with an older key during key rotation.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Sealer encrypts and decrypts small values (secret values, OAuth tokens).
type Sealer interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

// EnvMasterKey is the environment variable that holds the base64 master key.
const EnvMasterKey = "ACORN_MASTER_KEY"

// KeyFileName is the key file name inside the data folder.
const KeyFileName = "master.key"

const (
	formatV1  = 0x01
	keyIDLen  = 4
	nonceLen  = 12
	headerLen = 1 + keyIDLen + nonceLen
	// KeySize is the master key size in bytes (AES-256).
	KeySize = 32
)

var (
	// ErrWrongKey means the value was sealed with a key that is not loaded.
	ErrWrongKey = errors.New("vault: value was sealed with another master key")
	// ErrCorrupt means the sealed value is damaged or was changed.
	ErrCorrupt = errors.New("vault: sealed value is damaged or was changed")
)

// AESGCM is a Sealer with one key.
type AESGCM struct {
	aead  cipher.AEAD
	keyID [keyIDLen]byte
}

// New returns a sealer for a 32-byte key.
func New(key []byte) (*AESGCM, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("vault: master key must be %d bytes, got %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &AESGCM{aead: aead}
	s.keyID = KeyID(key)
	return s, nil
}

// KeyID returns the 4-byte id stored in front of sealed values.
func KeyID(key []byte) [keyIDLen]byte {
	sum := sha256.Sum256(key)
	var id [keyIDLen]byte
	copy(id[:], sum[:keyIDLen])
	return id
}

// GenerateKey returns a new random 32-byte key.
func GenerateKey() ([]byte, error) {
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	return k, nil
}

// Seal encrypts plaintext.
func (s *AESGCM) Seal(plaintext []byte) ([]byte, error) {
	out := make([]byte, headerLen, headerLen+len(plaintext)+s.aead.Overhead())
	out[0] = formatV1
	copy(out[1:1+keyIDLen], s.keyID[:])
	nonce := out[1+keyIDLen : headerLen]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	// The header is authenticated as additional data.
	return s.aead.Seal(out, nonce, plaintext, out[:1+keyIDLen]), nil
}

// Open decrypts a value from Seal.
func (s *AESGCM) Open(sealed []byte) ([]byte, error) {
	if len(sealed) < headerLen+s.aead.Overhead() || sealed[0] != formatV1 {
		return nil, ErrCorrupt
	}
	if [keyIDLen]byte(sealed[1:1+keyIDLen]) != s.keyID {
		return nil, ErrWrongKey
	}
	pt, err := s.aead.Open(nil, sealed[1+keyIDLen:headerLen], sealed[headerLen:], sealed[:1+keyIDLen])
	if err != nil {
		return nil, ErrCorrupt
	}
	return pt, nil
}

// SealedKeyID returns the key id of a sealed value.
func SealedKeyID(sealed []byte) ([keyIDLen]byte, bool) {
	if len(sealed) < headerLen || sealed[0] != formatV1 {
		return [keyIDLen]byte{}, false
	}
	return [keyIDLen]byte(sealed[1 : 1+keyIDLen]), true
}

// Keyring seals with the primary key and opens with any of its keys. Use it
// while values sealed with an old key are re-sealed.
type Keyring struct {
	Primary *AESGCM
	Old     []*AESGCM
}

func (k *Keyring) Seal(p []byte) ([]byte, error) { return k.Primary.Seal(p) }

func (k *Keyring) Open(sealed []byte) ([]byte, error) {
	id, ok := SealedKeyID(sealed)
	if !ok {
		return nil, ErrCorrupt
	}
	for _, s := range append([]*AESGCM{k.Primary}, k.Old...) {
		if s.keyID == id {
			return s.Open(sealed)
		}
	}
	return nil, ErrWrongKey
}

// NeedsReseal reports whether a sealed value uses a key other than the
// primary key.
func (k *Keyring) NeedsReseal(sealed []byte) bool {
	id, ok := SealedKeyID(sealed)
	return ok && id != k.Primary.keyID
}

// LoadKey returns the master key. It uses ACORN_MASTER_KEY when set; else it
// reads dataDir/master.key and creates it (mode 0600) when it does not exist.
func LoadKey(dataDir string) ([]byte, error) {
	if v := strings.TrimSpace(os.Getenv(EnvMasterKey)); v != "" {
		k, err := decodeKey(v)
		if err != nil {
			return nil, fmt.Errorf("vault: %s is not a valid key: %w (make one with: head -c 32 /dev/urandom | base64)", EnvMasterKey, err)
		}
		return k, nil
	}
	path := filepath.Join(dataDir, KeyFileName)
	k, err := readKeyFile(path)
	if err == nil {
		return k, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	k, err = GenerateKey()
	if err != nil {
		return nil, err
	}
	if err := writeKeyFile(path, k, false); err != nil {
		if errors.Is(err, fs.ErrExist) { // another process won the race
			return readKeyFile(path)
		}
		return nil, err
	}
	return k, nil
}

// Load returns a sealer for the master key (see LoadKey).
func Load(dataDir string) (*AESGCM, error) {
	k, err := LoadKey(dataDir)
	if err != nil {
		return nil, err
	}
	return New(k)
}

func decodeKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if k, err := enc.DecodeString(s); err == nil {
			if len(k) != KeySize {
				return nil, fmt.Errorf("key is %d bytes, want %d", len(k), KeySize)
			}
			return k, nil
		}
	}
	return nil, errors.New("key is not base64")
}

func readKeyFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("vault: %s can be read by other users (mode %o); run: chmod 600 %s", path, st.Mode().Perm(), path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	k, err := decodeKey(string(b))
	if err != nil {
		return nil, fmt.Errorf("vault: %s: %w", path, err)
	}
	return k, nil
}

func writeKeyFile(path string, key []byte, overwrite bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// RotateKeyFile makes a new master key and re-seals all stored values with
// it. reseal gets a Keyring that opens old and new values and seals with the
// new key; it must re-seal every stored value (for example in one database
// transaction) and return nil only when all are done.
//
// Steps: the new key is written to master.key.new; reseal runs; on success
// the old key file is kept as master.key.old-<unix time> and master.key.new
// becomes master.key. If reseal fails, master.key is unchanged.
//
// Rotation is not possible when the key comes from ACORN_MASTER_KEY: use
// RotateWith and set the new key in the environment yourself.
func RotateKeyFile(dataDir string, reseal func(k *Keyring) error) error {
	if os.Getenv(EnvMasterKey) != "" {
		return fmt.Errorf("vault: the master key comes from %s; rotate with RotateWith and update the variable", EnvMasterKey)
	}
	path := filepath.Join(dataDir, KeyFileName)
	oldKey, err := readKeyFile(path)
	if err != nil {
		return err
	}
	newKey, err := GenerateKey()
	if err != nil {
		return err
	}
	tmp := path + ".new"
	if err := writeKeyFile(tmp, newKey, true); err != nil {
		return err
	}
	if err := RotateWith(oldKey, newKey, reseal); err != nil {
		os.Remove(tmp)
		return err
	}
	backup := fmt.Sprintf("%s.old-%d", path, time.Now().Unix())
	if err := os.Rename(path, backup); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RotateWith runs reseal with a Keyring of newKey (primary) and oldKey.
func RotateWith(oldKey, newKey []byte, reseal func(k *Keyring) error) error {
	o, err := New(oldKey)
	if err != nil {
		return err
	}
	n, err := New(newKey)
	if err != nil {
		return err
	}
	return reseal(&Keyring{Primary: n, Old: []*AESGCM{o}})
}

// Reseal opens sealed with k and seals it again with the primary key.
func Reseal(k *Keyring, sealed []byte) ([]byte, error) {
	if !k.NeedsReseal(sealed) {
		return sealed, nil
	}
	p, err := k.Open(sealed)
	if err != nil {
		return nil, err
	}
	return k.Primary.Seal(p)
}

// CurrentKey returns the master key in use without making one: from
// ACORN_MASTER_KEY (fromEnv), else from the key file. A missing key file
// gives an error that wraps fs.ErrNotExist.
func CurrentKey(dataDir string) (key []byte, fromEnv bool, err error) {
	if v := strings.TrimSpace(os.Getenv(EnvMasterKey)); v != "" {
		key, err = decodeKey(v)
		return key, true, err
	}
	key, err = readKeyFile(filepath.Join(dataDir, KeyFileName))
	return key, false, err
}
