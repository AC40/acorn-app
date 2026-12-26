package sourcetext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

const (
	// maxFile is how much of a file is read as text; of what is behind it only
	// a sum is kept.
	maxFile = 16 << 20
	// A folder is listed this deep and with this many entries.
	maxDepth   = 3
	maxEntries = 2000
)

// Path reads a file, or lists a folder, inside home. rel has slashes and is
// clean. The bot owns the home and can swap its files for links and pipes at
// any time, while the server may read more than the bot: so the path is opened
// once, through os.Root, and everything after that looks at the open file.
func Path(ctx context.Context, home, rel string) (string, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", errors.New("the bot's home folder is missing")
	}
	defer root.Close()
	// Without O_NONBLOCK the opening of a pipe waits for a writer.
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s does not exist", rel)
	}
	if err != nil {
		return "", fmt.Errorf("%s cannot be read inside the bot's home folder: %w", rel, err)
	}
	defer f.Close()
	info, err := f.Stat()
	switch {
	case err != nil:
		return "", err
	case info.IsDir():
		return list(ctx, root, rel)
	case !info.Mode().IsRegular():
		return "", fmt.Errorf("%s is neither a file nor a folder", rel)
	}
	return fileText(ctx, f, info.Size())
}

// list writes one line per entry of a folder (path, size, time).
func list(ctx context.Context, root *os.Root, rel string) (string, error) {
	dir, err := root.OpenRoot(rel)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	var lines []string
	err = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || p == "." {
			return nil // a folder that cannot be read is shown by its name
		}
		if len(lines) >= maxEntries {
			return fs.SkipAll
		}
		if d.IsDir() {
			lines = append(lines, p+"/")
			if strings.Count(p, "/") >= maxDepth-1 {
				return fs.SkipDir
			}
			return nil
		}
		if fi, err := d.Info(); err == nil {
			lines = append(lines, fmt.Sprintf("%s  %s  %s", p, Size(fi.Size()), fi.ModTime().UTC().Format("2006-01-02 15:04")))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "(empty folder)", nil
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n"), nil
}

func fileText(ctx context.Context, f io.Reader, size int64) (string, error) {
	h := sha256.New()
	in := io.TeeReader(stopping{ctx, f}, h)
	b, err := io.ReadAll(io.LimitReader(in, maxFile))
	if err != nil {
		return "", err
	}
	rest, err := io.Copy(io.Discard, in)
	if err != nil {
		return "", err
	}
	if rest > 0 { // the cut can be in the middle of a letter
		for i := 0; i < utf8.UTFMax && len(b) > 0 && !utf8.Valid(b[max(0, len(b)-utf8.UTFMax):]); i++ {
			b = b[:len(b)-1]
		}
	}
	sum := hex.EncodeToString(h.Sum(nil)[:8])
	if !utf8.Valid(b) {
		return fmt.Sprintf("(binary file, %s, sha256 %s)", Size(size), sum), nil
	}
	if rest > 0 {
		return string(b) + restMark + sum + ")", nil
	}
	return string(b), nil
}

// stopping is a reader that ends with its context: a file can have any size.
type stopping struct {
	ctx context.Context
	r   io.Reader
}

func (s stopping) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(p)
}
