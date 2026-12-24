package backup

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// A backup with a password is the same archive in an encrypted envelope:
//
//	magic (8) | iterations (uint32) | salt (16) | nonce prefix (7)
//	then blocks of up to 64 KB, each sealed with AES-256-GCM
//
// The key comes from the password with PBKDF2-SHA256. The nonce of a block
// is prefix | counter (uint32) | last (1 byte), so blocks cannot be moved,
// dropped or cut off without notice. The header is authenticated too.
const (
	cryptMagic = "ACORNBK\x01"
	cryptBlock = 64 << 10
	cryptIter  = 600_000
	headerSize = len(cryptMagic) + 4 + 16 + 7
	// MinPassword is the shortest password accepted.
	MinPassword = 8
)

// ErrPassword means the password does not fit the file.
var ErrPassword = errors.New("the password is wrong")

// ErrNeedsPassword means the file is locked with a password.
var ErrNeedsPassword = errors.New("the backup is locked with a password")

func aead(password string, salt []byte, iter int) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nonceOf(prefix []byte, n uint32, last bool) []byte {
	out := append(append(make([]byte, 0, 12), prefix...), 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(out[7:], n)
	if last {
		out[11] = 1
	}
	return out
}

// Encrypt copies r to w in an envelope that needs password.
func Encrypt(w io.Writer, r io.Reader, password string) error {
	head := make([]byte, headerSize)
	copy(head, cryptMagic)
	binary.BigEndian.PutUint32(head[8:], cryptIter)
	if _, err := rand.Read(head[12:]); err != nil {
		return err
	}
	g, err := aead(password, head[12:28], cryptIter)
	if err != nil {
		return err
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	in := bufio.NewReaderSize(r, 2*cryptBlock)
	buf := make([]byte, cryptBlock)
	sealed := make([]byte, 0, cryptBlock+g.Overhead())
	for n := uint32(0); ; n++ {
		k, err := io.ReadFull(in, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		last := k < cryptBlock
		if !last {
			if _, err := in.Peek(1); err == io.EOF {
				last = true
			} else if err != nil {
				return err
			}
		}
		if _, err := w.Write(g.Seal(sealed, nonceOf(head[28:], n, last), buf[:k], head)); err != nil {
			return err
		}
		if last {
			return nil
		}
		if n == 1<<32-1 {
			return errors.New("the backup is too large to lock")
		}
	}
}

// Locked reports whether a file starts like an envelope.
func Locked(head []byte) bool { return bytes.HasPrefix(head, []byte(cryptMagic)) }

// Decrypt returns the archive inside an envelope. A wrong password gives
// ErrPassword at the first read.
func Decrypt(r io.Reader, password string) (io.Reader, error) {
	head := make([]byte, headerSize)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, fmt.Errorf("read the backup: %w", err)
	}
	if !Locked(head) {
		return nil, errors.New("this is not a locked backup")
	}
	iter := binary.BigEndian.Uint32(head[8:])
	if iter < 1000 || iter > 10_000_000 {
		return nil, errors.New("the backup is damaged")
	}
	g, err := aead(password, head[12:28], int(iter))
	if err != nil {
		return nil, err
	}
	return &opener{in: bufio.NewReaderSize(r, 2*cryptBlock), g: g, head: head, buf: make([]byte, cryptBlock+g.Overhead())}, nil
}

type opener struct {
	in    *bufio.Reader
	g     cipher.AEAD
	head  []byte
	buf   []byte
	plain []byte
	n     uint32
	done  bool
}

func (o *opener) Read(p []byte) (int, error) {
	for len(o.plain) == 0 {
		if o.done {
			return 0, io.EOF
		}
		k, err := io.ReadFull(o.in, o.buf)
		if err != nil && err != io.ErrUnexpectedEOF {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF // the last block is missing
			}
			return 0, err
		}
		last := k < len(o.buf)
		if !last {
			if _, err := o.in.Peek(1); err == io.EOF {
				last = true
			}
		}
		out, err := o.g.Open(o.buf[:0], nonceOf(o.head[28:], o.n, last), o.buf[:k], o.head)
		if err != nil {
			if o.n == 0 {
				return 0, ErrPassword
			}
			return 0, errors.New("the backup is damaged or not complete")
		}
		o.plain, o.done = out, last
		o.n++
	}
	k := copy(p, o.plain)
	o.plain = o.plain[k:]
	return k, nil
}
