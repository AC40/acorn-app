package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
)

// A tar file is only whole when each file has the size in its header.
func TestFileThatChangesWhileItIsSaved(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		src  io.Reader
		want string
		err  error
	}{
		"grew":        {strings.NewReader("0123456789"), "01234", nil},
		"shrank":      {strings.NewReader("01"), "01\x00\x00\x00", nil},
		"disk broken": {io.MultiReader(strings.NewReader("01"), iotest.ErrReader(syscall.EIO)), "01\x00\x00\x00", syscall.EIO},
	} {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		if err := tw.WriteHeader(&tar.Header{Name: "f", Typeflag: tar.TypeReg, Size: 5}); err != nil {
			t.Fatal(err)
		}
		err := copyExactly(tw, c.src, 5, func(int64) error { return nil })
		var u unreadable
		if !errors.Is(err, c.err) || (c.err != nil) != errors.As(err, &u) || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", name, err)
		}
		if err := tw.Close(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		tr := tar.NewReader(&b)
		_, _ = tr.Next()
		if got, err := io.ReadAll(tr); err != nil || string(got) != c.want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

func TestOnlyWhatBelongsInADataFolderIsUnpacked(t *testing.T) {
	t.Parallel()
	bodies := map[string]string{dbName: "db", "stray": "x", "agents/x": "x", ".ssh/x": "x", "bots/ada/note.md": "note"}
	var hs []tar.Header
	for name := range bodies {
		hs = append(hs, tar.Header{Name: name, Typeflag: tar.TypeReg})
	}
	hs = append(hs, tar.Header{Name: "bots/ada/pipe", Typeflag: tar.TypeFifo})
	dir := t.TempDir()
	if err := extract(context.Background(), bytes.NewReader(tarOf(t, hs, bodies)), dir, dir, 1<<20, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	var got []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			got = append(got, rel)
		}
		return err
	})
	if want := []string{dbName, "bots/ada/note.md"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	hs = []tar.Header{{Name: dbName, Typeflag: tar.TypeSymlink, Linkname: "bots"}}
	dir = t.TempDir()
	if err := extract(context.Background(), bytes.NewReader(tarOf(t, hs, map[string]string{})), dir, dir, 1<<20, func(int64) {}); !errors.Is(err, errNoBackup) {
		t.Errorf("a link in the place of the database: %v", err)
	}
}
