package backup

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// LockTo writes the backup in file src to dst, locked with a password. It
// reads the result back before dst gets its name, so a file at dst can
// always be opened with this password.
func LockTo(src, dst, password string) error {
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
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".locking-") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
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
	return os.Rename(tmp.Name(), dst)
}
