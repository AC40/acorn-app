package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (m *Manager) archiveRoot() string { return filepath.Join(m.dataDir, "archive") }

func (m *Manager) ArchiveName(handle string, at time.Time) (string, error) {
	base := handle + "-" + at.UTC().Format("20060102-150405")
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(m.archiveRoot(), name)); errors.Is(err, fs.ErrNotExist) {
			return name, nil
		} else if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

func (m *Manager) archivePath(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("invalid archive name %q", name)
	}
	return filepath.Join(m.archiveRoot(), name), nil
}

func (m *Manager) Archive(handle, name string) error {
	dst, err := m.archivePath(name)
	if err != nil {
		return err
	}
	src := m.BotDir(handle)
	if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func (m *Manager) FindArchive(handle string, at time.Time) string {
	des, _ := os.ReadDir(m.archiveRoot())
	for _, de := range des {
		stamp, ok := strings.CutPrefix(de.Name(), handle+"-")
		if !ok || !de.IsDir() {
			continue
		}
		if t, err := time.Parse("20060102-150405", stamp); err == nil && t.Sub(at).Abs() < time.Minute {
			return de.Name()
		}
	}
	return ""
}

func (m *Manager) Unarchive(name, handle string) (bool, error) {
	if !ValidHandle(handle) {
		return false, fmt.Errorf("invalid handle %q", handle)
	}
	src, err := m.archivePath(name)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	dst := m.BotDir(handle)
	if _, err := os.Lstat(dst); err == nil {
		return false, fmt.Errorf("there is already a folder for @%s", handle)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	return true, os.Rename(src, dst)
}

func (m *Manager) DropArchive(name string) error {
	dir, err := m.archivePath(name)
	if err != nil {
		return err
	}
	return RemoveTree(dir)
}

func (m *Manager) DropUpload(id string) error {
	if id == "" || id != filepath.Base(id) || strings.HasPrefix(id, ".") {
		return fmt.Errorf("invalid upload id %q", id)
	}
	return os.RemoveAll(filepath.Join(m.UploadsDir(), id))
}

func RemoveTree(dir string) error {
	in, err := os.OpenRoot(filepath.Dir(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer in.Close()
	return RemoveTreeIn(in, filepath.Base(dir))
}

func RemoveTreeIn(in *os.Root, name string) error {
	if in.RemoveAll(name) == nil {
		return nil
	}
	_ = fs.WalkDir(in.FS(), name, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = in.Chmod(p, 0o700)
		}
		return nil
	})
	return in.RemoveAll(name)
}
