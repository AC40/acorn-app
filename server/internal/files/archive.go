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

// ArchiveName is the folder name in data/archive for a bot deleted at a
// time. It is recorded before the folder moves.
func (m *Manager) ArchiveName(handle string, at time.Time) string {
	base := handle + "-" + at.UTC().Format("20060102-150405")
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(m.archiveRoot(), name)); errors.Is(err, fs.ErrNotExist) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

// archivePath checks a recorded name: it must be one plain folder name.
func (m *Manager) archivePath(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("invalid archive name %q", name)
	}
	return filepath.Join(m.archiveRoot(), name), nil
}

// Archive moves a bot's folder to data/archive/<name>.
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

// FindArchive looks for the folder of a bot that was deleted before names
// were recorded: the one made for its handle within a minute of at.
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

// Unarchive moves an archived folder back as the folder of handle. It
// returns false when there is no such archive.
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

// DropArchive removes an archived folder for good. Links in it (such as
// the one to the shared folder) are removed, never followed.
func (m *Manager) DropArchive(name string) error {
	dir, err := m.archivePath(name)
	if err != nil {
		return err
	}
	return removeTree(dir)
}

// DropUpload removes the folder of an upload.
func (m *Manager) DropUpload(id string) error {
	if id == "" || id != filepath.Base(id) || strings.HasPrefix(id, ".") {
		return fmt.Errorf("invalid upload id %q", id)
	}
	return os.RemoveAll(filepath.Join(m.UploadsDir(), id))
}

// removeTree is RemoveAll that also gets rid of read-only folders (package
// caches make them).
func removeTree(dir string) error {
	if err := os.RemoveAll(dir); err == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
