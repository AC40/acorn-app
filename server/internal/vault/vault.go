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
)

type Sealer interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

const EnvMasterKey = "ACORN_MASTER_KEY"

const KeyFileName = "master.key"

const (
	formatV1  = 0x01
	keyIDLen  = 4
	nonceLen  = 12
	headerLen = 1 + keyIDLen + nonceLen
	KeySize   = 32
)

var (
	ErrWrongKey = errors.New("vault: value was sealed with another master key")
	ErrCorrupt  = errors.New("vault: sealed value is damaged or was changed")
)

type AESGCM struct {
	aead  cipher.AEAD
	keyID [keyIDLen]byte
}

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
	return &AESGCM{aead: aead, keyID: KeyID(key)}, nil
}

func KeyID(key []byte) [keyIDLen]byte {
	sum := sha256.Sum256(key)
	var id [keyIDLen]byte
	copy(id[:], sum[:keyIDLen])
	return id
}

func GenerateKey() ([]byte, error) {
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	return k, nil
}

func (s *AESGCM) Seal(plaintext []byte) ([]byte, error) {
	out := make([]byte, headerLen, headerLen+len(plaintext)+s.aead.Overhead())
	out[0] = formatV1
	copy(out[1:1+keyIDLen], s.keyID[:])
	nonce := out[1+keyIDLen : headerLen]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(out, nonce, plaintext, out[:1+keyIDLen]), nil
}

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

func CurrentKey(dataDir string) (key []byte, fromEnv bool, err error) {
	if v := strings.TrimSpace(os.Getenv(EnvMasterKey)); v != "" {
		key, err = decodeKey(v)
		if err != nil {
			err = fmt.Errorf("vault: %s is not a valid key: %w (make one with: head -c 32 /dev/urandom | base64)", EnvMasterKey, err)
		}
		return key, true, err
	}
	key, err = readKeyFile(filepath.Join(dataDir, KeyFileName))
	return key, false, err
}

func LoadKey(dataDir string) ([]byte, error) {
	k, _, err := CurrentKey(dataDir)
	if !errors.Is(err, fs.ErrNotExist) {
		return k, err
	}
	if k, err = GenerateKey(); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, KeyFileName)
	if err := writeKeyFile(path, k); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return readKeyFile(path)
		}
		return nil, err
	}
	return k, nil
}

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

func writeKeyFile(path string, key []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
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
