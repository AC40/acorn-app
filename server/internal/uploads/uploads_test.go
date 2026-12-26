package uploads

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/files"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func TestCleanName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"a\u202Efdp.exe": "afdp.exe", "x\r\nBcc: y": "xBcc: y", `C:\tmp\a.txt`: "a.txt", "../../etc/passwd": "passwd", "..": "file", "": "file",
		strings.Repeat("ü", 200) + ".pdf": strings.Repeat("ü", 76) + ".pdf",
		strings.Repeat("😀", 70) + ".pdf":  strings.Repeat("😀", 62) + ".pdf"} {
		if got := CleanName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestKeepAndDrop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b := Box{Store: st, Files: files.New(t.TempDir())}
	left := func() int {
		l, _ := os.ReadDir(b.Files.UploadsDir())
		return len(l)
	}
	for _, x := range []struct{ name, says, want string }{
		{"notes.txt", "", "text/plain"}, {strings.Repeat("😀", 300) + ".txt", "", "text/plain"}, {"notes", "application/octet-stream", "text/plain"}, {"notes.txt", "text/x-log; charset=utf-8", "text/x-log"}, {"notes.txt", "no type", "text/plain"}} {
		up, err := b.Keep(ctx, x.name, x.says, strings.NewReader("hello"), 5)
		if err != nil || up.MimeType != x.want || up.Size != 5 {
			t.Fatalf("%+v: %+v %v", x, up, err)
		}
		if kept, err := st.Upload(ctx, up.ID); err != nil || kept.Path != up.Path || kept.MimeType != x.want {
			t.Fatalf("%+v %v", kept, err)
		}
		if err := b.DropUnused(ctx, up.ID); err != nil || left() != 0 {
			t.Fatalf("%v, %d left", err, left())
		}
	}
	if _, err := b.Keep(ctx, "a", "", strings.NewReader("hello!"), 5); err == nil || left() != 0 {
		t.Fatalf("too large: %v, %d left", err, left())
	}
	// Without its row nobody would ever remove the file.
	st.Close()
	if _, err := b.Keep(ctx, "a", "", strings.NewReader("hello"), 5); err == nil || left() != 0 {
		t.Fatalf("no row: %v, %d left", err, left())
	}
}
