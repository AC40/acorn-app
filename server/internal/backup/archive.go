// Package backup copies everything a server holds into one file, on demand
// or by a schedule, and brings a server back to such a copy.
//
// A backup is a tar.gz file: manifest.json first, then the database (made
// with SQLite's online backup, so it is the state of one moment), the
// master key of the vault, and the folders with the files of the bots. It
// holds secrets with the key that opens them, so it is as private as the
// data folder: mode 0600, in a folder with mode 0700 that bots cannot see.
package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"acorn/internal/store"
	"acorn/internal/vault"
)

// Folder holds the backups inside the data folder.
const Folder = "backups"

const (
	formatVersion = 1
	manifestName  = "manifest.json"
	dbName        = "acorn.db"
	keyName       = vault.KeyFileName
	maxManifest   = 1 << 20
)

// skipFolders are folders of the data folder that a backup leaves out: they
// are made or installed again, or are copies themselves. Any other folder is
// included, also one this list does not know, so that new data is not lost
// in silence.
var skipFolders = map[string]string{
	"agents":        "installed agents (install them again after a move to another computer)",
	"bin":           "links to the program",
	"voice":         "the voice programs",
	"review":        "scratch files",
	"link-previews": "a cache",
	"mail-copy":     "the local copy of mail (it is fetched again from the mail servers)",
	"certs":         "the https certificate (the server gets a new one)",
	"backup":        "older database copies",
	"joiner":        "the program that joins calls (acorn meetings setup makes it again)",
	Folder:          "the backups",
}

// AudioFolder holds the recordings of calls. It can be left out of a backup
// (they are large), so a restore only ever adds to it: what is there stays.
const AudioFolder = "meetings"

// skipBelow are folders inside a bot's home with caches, or with programs
// that their tools download again by themselves.
var skipBelow = map[string]bool{
	".cache": true, ".npm/_cacache": true, ".bun/install/cache": true, "go/pkg/mod": true,
	".t3/runtime": true, ".impeccable/bin": true,
}

// Manifest describes a backup; it is the first entry of the archive.
type Manifest struct {
	Format        int          `json:"format"`
	CreatedAt     time.Time    `json:"createdAt"`
	Kind          string       `json:"kind"`
	ServerName    string       `json:"serverName"`
	Hostname      string       `json:"hostname"`
	Version       string       `json:"version"`
	SchemaVersion int          `json:"schemaVersion"`
	DataDir       string       `json:"dataDir"`
	Totals        store.Totals `json:"totals"`
	// Files and Bytes are what the archive unpacks to.
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	// HasKey: the master key is in the backup. It is not when the server
	// reads it from ACORN_MASTER_KEY; KeyID says which key is needed then.
	HasKey bool   `json:"hasKey"`
	KeyID  string `json:"keyId"`
}

type file struct {
	full, rel string
	info      fs.FileInfo
}

// contentFolders are the folders of a data folder that belong in a backup.
func contentFolders(dataDir string) ([]string, error) {
	des, err := os.ReadDir(dataDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, de := range des {
		if de.IsDir() && !strings.HasPrefix(de.Name(), ".") && skipFolders[de.Name()] == "" {
			out = append(out, de.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// collect lists what goes into the archive. Links are kept as links and
// never followed; sockets and devices are left out.
func collect(ctx context.Context, dataDir string, leaveOut ...string) (list []file, bytes int64, err error) {
	tops, err := contentFolders(dataDir)
	if err != nil {
		return nil, 0, err
	}
	for _, top := range tops {
		if slices.Contains(leaveOut, top) {
			continue
		}
		err := filepath.WalkDir(filepath.Join(dataDir, top), func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil // gone or not readable; reported when it is written
			}
			rel, _ := filepath.Rel(dataDir, p)
			rel = filepath.ToSlash(rel)
			if d.IsDir() && isCache(rel) {
				return filepath.SkipDir
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			switch {
			case fi.Mode().IsRegular():
				bytes += fi.Size()
			case fi.IsDir(), fi.Mode()&fs.ModeSymlink != 0:
			default:
				return nil
			}
			list = append(list, file{p, rel, fi})
			return nil
		})
		if err != nil {
			return nil, 0, err
		}
	}
	return list, bytes, nil
}

// isCache: bots/<handle>/home/<cache> and the same in the archive of
// deleted bots.
func isCache(rel string) bool {
	parts := strings.SplitN(rel, "/", 4)
	return len(parts) == 4 && (parts[0] == "bots" || parts[0] == "archive") && parts[2] == "home" && skipBelow[parts[3]]
}

// writeInput is what one archive is made of.
type writeInput struct {
	manifest Manifest
	db       string // the snapshot
	key      []byte // nil: not included
	files    []file
	progress func(done int64)
}

// writeArchive writes the archive and returns the files it could not read.
func writeArchive(ctx context.Context, w io.Writer, in writeInput) (skipped []string, err error) {
	bw := bufio.NewWriterSize(w, 1<<20)
	gz, _ := gzip.NewWriterLevel(bw, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	m, err := json.MarshalIndent(in.manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	var done int64
	tick := func(n int64) error {
		done += n
		if in.progress != nil {
			in.progress(done)
		}
		return ctx.Err()
	}
	small := func(name string, b []byte) error {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: in.manifest.CreatedAt}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}
	if err := small(manifestName, m); err != nil {
		return nil, err
	}
	fi, err := os.Stat(in.db)
	if err != nil {
		return nil, err
	}
	if err := addFile(tw, file{in.db, dbName, fi}, tick); err != nil {
		return nil, fmt.Errorf("add the database: %w", err)
	}
	if in.key != nil {
		if err := small(keyName, []byte(base64.StdEncoding.EncodeToString(in.key)+"\n")); err != nil {
			return nil, err
		}
	}
	for _, f := range in.files {
		if err := addFile(tw, f, tick); err != nil {
			var u unreadable
			if !errors.As(err, &u) {
				return skipped, fmt.Errorf("add %s: %w", f.rel, err)
			}
			if !errors.Is(err, fs.ErrNotExist) { // a file that went away is no loss
				skipped = append(skipped, f.rel)
			}
		}
	}
	if err := tw.Close(); err != nil {
		return skipped, err
	}
	if err := gz.Close(); err != nil {
		return skipped, err
	}
	return skipped, bw.Flush()
}

// unreadable is an error of the source file, before anything was written.
type unreadable struct{ error }

func (u unreadable) Unwrap() error { return u.error }

func addFile(tw *tar.Writer, f file, tick func(int64) error) error {
	h := &tar.Header{Name: f.rel, Mode: int64(f.info.Mode().Perm()), ModTime: f.info.ModTime()}
	switch mode := f.info.Mode(); {
	case mode.IsDir():
		h.Typeflag, h.Name = tar.TypeDir, f.rel+"/"
		return tw.WriteHeader(h)
	case mode&fs.ModeSymlink != 0:
		to, err := os.Readlink(f.full)
		if err != nil {
			return unreadable{err}
		}
		h.Typeflag, h.Linkname = tar.TypeSymlink, to
		return tw.WriteHeader(h)
	}
	src, err := os.Open(f.full)
	if err != nil {
		return unreadable{err}
	}
	defer src.Close()
	fi, err := src.Stat()
	if err != nil {
		return unreadable{err}
	}
	if !fi.Mode().IsRegular() {
		return unreadable{fs.ErrNotExist} // it became something else
	}
	h.Typeflag, h.Size = tar.TypeReg, fi.Size()
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	// The file can grow or shrink while it is read; the size in the header
	// counts.
	buf := make([]byte, 256<<10)
	left := h.Size
	for left > 0 {
		n, err := src.Read(buf[:min(int64(len(buf)), left)])
		if n > 0 {
			if _, werr := tw.Write(buf[:n]); werr != nil {
				return werr
			}
			left -= int64(n)
			if terr := tick(int64(n)); terr != nil {
				return terr
			}
		}
		if err != nil {
			break
		}
	}
	clear(buf)
	for left > 0 {
		n := min(int64(len(buf)), left)
		if _, err := tw.Write(buf[:n]); err != nil {
			return err
		}
		left -= n
	}
	return nil
}

// ReadManifest reads the description of a backup file.
func ReadManifest(r io.Reader) (Manifest, error) {
	var m Manifest
	gz, err := gzip.NewReader(r)
	if err != nil {
		if errors.Is(err, ErrPassword) {
			return m, err
		}
		return m, errNoBackup
	}
	tr := tar.NewReader(gz)
	return m, readManifest(tr, &m)
}

var errNoBackup = errors.New("this file is not an Acorn backup")

func readManifest(tr *tar.Reader, m *Manifest) error {
	h, err := tr.Next()
	if err != nil || h.Name != manifestName || h.Size > maxManifest {
		return errNoBackup
	}
	if err := json.NewDecoder(tr).Decode(m); err != nil {
		return errNoBackup
	}
	if m.Format < 1 {
		return errNoBackup
	}
	return nil
}

// checkManifest says why a backup cannot be used by this server.
func checkManifest(m Manifest) error {
	if m.Format > formatVersion || m.SchemaVersion > store.SchemaLatest() {
		return fmt.Errorf("the backup was made by a newer Acorn (%s). Update this server first", m.Version)
	}
	return nil
}

// verify reads the whole archive: gzip has a checksum over everything.
func verify(ctx context.Context, name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return verifyReader(ctx, f)
}

func verifyReader(ctx context.Context, r io.Reader) error {
	gz, err := gzip.NewReader(bufio.NewReaderSize(r, 1<<20))
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := gz.Read(buf); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// extract unpacks a backup into dir (which must exist and be empty).
// Nothing in the archive can write outside dir: every path goes through
// os.Root, also through links that the archive itself brought.
func extract(ctx context.Context, r io.Reader, dir, dataDir string, limit int64, progress func(done int64)) (Manifest, error) {
	var m Manifest
	gz, err := gzip.NewReader(bufio.NewReaderSize(r, 1<<20))
	if err != nil {
		if errors.Is(err, ErrPassword) {
			return m, err
		}
		return m, errNoBackup
	}
	tr := tar.NewReader(gz)
	if err := readManifest(tr, &m); err != nil {
		return m, err
	}
	if err := checkManifest(m); err != nil {
		return m, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return m, err
	}
	defer root.Close()
	type late struct {
		name string
		mode fs.FileMode
		at   time.Time
	}
	var folders []late
	var done int64
	hasDB := false
	for {
		if ctx.Err() != nil {
			return m, ctx.Err()
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return m, fmt.Errorf("the backup is damaged: %w", err)
		}
		name := path.Clean(strings.TrimSuffix(h.Name, "/"))
		if !filepath.IsLocal(name) || name == "." {
			return m, fmt.Errorf("the backup holds a path that is not allowed: %q", h.Name)
		}
		top, _, below := strings.Cut(name, "/")
		if !below && h.Typeflag != tar.TypeDir && name != dbName && name != keyName {
			continue // nothing else belongs at the top
		}
		if skipFolders[top] != "" || strings.HasPrefix(top, ".") {
			continue
		}
		mode := fs.FileMode(h.Mode).Perm()
		if h.Typeflag != tar.TypeDir {
			if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
				return m, err
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o700); err != nil {
				return m, err
			}
			folders = append(folders, late{name, mode, h.ModTime})
		case tar.TypeSymlink:
			if err := root.Symlink(moveLink(h.Linkname, m.DataDir, dataDir), name); err != nil {
				return m, err
			}
		case tar.TypeReg:
			if name == dbName || name == keyName {
				mode = 0o600
				hasDB = hasDB || name == dbName
			}
			if done += h.Size; done > limit {
				return m, errors.New("the backup unpacks to more than it says")
			}
			f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode|0o200)
			if err != nil {
				return m, err
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return m, fmt.Errorf("unpack %s: %w", name, err)
			}
			if mode&0o200 == 0 {
				_ = root.Chmod(name, mode)
			}
			_ = root.Chtimes(name, h.ModTime, h.ModTime)
			if progress != nil {
				progress(done)
			}
		}
	}
	// Read to the end: only then is the checksum compared.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return m, fmt.Errorf("the backup is damaged: %w", err)
	}
	if !hasDB {
		return m, errNoBackup
	}
	// Folders last, deepest first: a read-only folder takes no files.
	for i := len(folders) - 1; i >= 0; i-- {
		_ = root.Chmod(folders[i].name, folders[i].mode)
		_ = root.Chtimes(folders[i].name, folders[i].at, folders[i].at)
	}
	return m, nil
}

// moveLink points a link into the data folder of the old server to the same
// place in this one.
func moveLink(to, oldDir, newDir string) string {
	if oldDir == "" || oldDir == newDir {
		return to
	}
	if to == oldDir || strings.HasPrefix(to, oldDir+"/") {
		return newDir + strings.TrimPrefix(to, oldDir)
	}
	return to
}

func keyID(key []byte) string {
	if len(key) == 0 {
		return ""
	}
	id := vault.KeyID(key)
	return hex.EncodeToString(id[:])
}
