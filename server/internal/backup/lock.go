package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func LockTo(src, dst, password string) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".locking-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := LockInto(src, tmp, password); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

func LockInto(src string, tmp *os.File, password string) error {
	if password == "" {
		return &Problem{"weak_password", "A locked backup needs a password.", "Choose one."}
	}
	if err := CheckPassword(password); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := Encrypt(tmp, in, password); err != nil {
		return fmt.Errorf("lock the backup: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	plain, err := Decrypt(tmp, password)
	if err != nil {
		return fmt.Errorf("the locked backup could not be read back: %w", err)
	}
	if err := verifyReader(context.Background(), plain); err != nil {
		return fmt.Errorf("the locked backup could not be read back: %w", err)
	}
	return nil
}

func CheckPassword(p string) error {
	if p == "" {
		return nil
	}
	return longEnough(p, "Choose a longer one, or send the backup without a password.")
}

func longEnough(password, hint string) error {
	if len([]rune(password)) < MinPassword {
		return &Problem{"weak_password", fmt.Sprintf("The password needs at least %d characters.", MinPassword), hint}
	}
	return nil
}

func IsLocked(f io.ReadSeeker) bool {
	head := make([]byte, len(cryptMagic))
	_, err := io.ReadFull(f, head)
	_, _ = f.Seek(0, io.SeekStart)
	return err == nil && Locked(head)
}

func UnlockTo(f io.Reader, out, password string) error {
	r, err := Decrypt(f, password)
	if errors.Is(err, ErrPassword) {
		return &Problem{"wrong_password", "The password does not fit this backup.", "Try again."}
	}
	if err != nil {
		return err
	}
	w, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	return err
}
