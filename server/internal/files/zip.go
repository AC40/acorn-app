package files

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
)

// Limits of one zip.
const (
	MaxZipBytes = 2 << 30
	MaxZipFiles = 20_000
)

// ErrZipTooLarge is returned before a byte is written.
var ErrZipTooLarge = errors.New("too much for one zip")

// Zip is a list of files and folders, ready to be written.
type Zip struct {
	// Name is a file name for the zip.
	Name  string
	Bytes int64
	parts []zipPart
}

// zipPart is one chosen file or folder. It is found again when the zip is
// written, and read through the folders of its Root (os.Root): a link that a
// bot puts there meanwhile leads nowhere.
type zipPart struct {
	root  Root
	path  string
	as    string // the name in the zip
	files []zipFile
}

type zipFile struct {
	rel string // slash path below the part; "." is the part itself
	fi  fs.FileInfo
}

// Zip collects paths of r for one zip. As in the list of files, names that
// start with a dot are left out (an agent keeps its settings and sign-in
// there), and links are not followed. Too much gives ErrZipTooLarge.
func (r Root) Zip(ctx context.Context, paths []string, maxBytes int64, maxFiles int) (*Zip, error) {
	in, err := r.open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	z := &Zip{Name: "Files.zip"}
	used := map[string]bool{}
	count := 0
	for _, p := range paths {
		at, err := in.find(p)
		if err != nil {
			return nil, err
		}
		as := path.Base(path.Clean("/" + p))
		if as == "/" {
			as = "Files"
		}
		if len(paths) == 1 {
			z.Name = as + ".zip"
		}
		as = FreeName(as, func(n string) bool { return used[strings.ToLower(n)] })
		used[strings.ToLower(as)] = true
		part := zipPart{root: r, path: p, as: as}
		start := filepath.ToSlash(at.rel)
		err = fs.WalkDir(at.in.FS(), start, func(q string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if q == start {
					return err
				}
				return nil // what cannot be read is left out
			}
			if q != start && strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			if !d.IsDir() {
				z.Bytes += fi.Size()
			}
			if count++; count > maxFiles || z.Bytes > maxBytes {
				return ErrZipTooLarge
			}
			rel, _ := filepath.Rel(at.rel, filepath.FromSlash(q))
			part.files = append(part.files, zipFile{filepath.ToSlash(rel), fi})
			return nil
		})
		if err != nil {
			return nil, err
		}
		z.parts = append(z.parts, part)
	}
	return z, nil
}

// Write streams the zip. A file that changed since is written as it is
// now, but never longer than it was: the size limit holds.
func (z *Zip) Write(ctx context.Context, w io.Writer) error {
	zw := zip.NewWriter(w)
	for _, p := range z.parts {
		if err := p.write(ctx, zw); err != nil {
			return err
		}
	}
	return zw.Close()
}

func (p zipPart) write(ctx context.Context, zw *zip.Writer) error {
	in, err := p.root.open()
	if err != nil {
		return err
	}
	defer in.Close()
	at, err := in.find(p.path)
	if err != nil {
		return err
	}
	for _, f := range p.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		h := &zip.FileHeader{Name: path.Join(p.as, f.rel), Modified: f.fi.ModTime(), Method: zip.Deflate}
		h.SetMode(f.fi.Mode().Perm())
		if f.fi.IsDir() {
			h.Name += "/"
			h.Method = zip.Store
			h.SetMode(fs.ModeDir | 0o755)
			if _, err := zw.CreateHeader(h); err != nil {
				return err
			}
			continue
		}
		src, fi, err := place{at.in, filepath.Join(at.rel, filepath.FromSlash(f.rel))}.open()
		if err != nil {
			continue
		}
		if !fi.Mode().IsRegular() { // no longer
			src.Close()
			continue
		}
		out, err := zw.CreateHeader(h)
		if err == nil {
			_, err = io.Copy(out, io.LimitReader(src, f.fi.Size()))
		}
		src.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
