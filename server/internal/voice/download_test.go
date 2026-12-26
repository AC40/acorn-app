package voice

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func TestInstallBinary(t *testing.T) {
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	for name, text := range map[string]string{"uv-linux/README": "read me", "uv-linux/uv": "the program"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(text))
	}
	tw.Close()
	gz.Close()
	hash := sha256.Sum256(tgz.Bytes())
	sum := hex.EncodeToString(hash[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(tgz.Bytes()) }))
	defer srv.Close()

	bin := filepath.Join(t.TempDir(), "bin")
	uv := filepath.Join(bin, "uv")
	if err := installBinary(context.Background(), srv.URL, strings.Repeat("0", 64), uv); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("a wrong checksum: %v", err)
	}
	if err := installBinary(context.Background(), srv.URL, sum, filepath.Join(bin, "other")); err == nil || !strings.Contains(err.Error(), "other is not in the archive") {
		t.Fatalf("a program that is not there: %v", err)
	}
	if left, _ := os.ReadDir(bin); len(left) != 0 {
		t.Fatalf("a failed download left %v", left)
	}
	broken := io.MultiReader(strings.NewReader("half"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if err := writeWhole(uv, 0o755, broken); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("a download that breaks off: %v", err)
	}
	if left, _ := os.ReadDir(bin); len(left) != 0 {
		t.Fatalf("half a download left %v", left)
	}
	if err := installBinary(context.Background(), srv.URL, sum, uv); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(uv)
	st, _ := os.Stat(uv)
	if err != nil || string(raw) != "the program" || st.Mode().Perm()&0o100 == 0 {
		t.Fatalf("%q %v %v", raw, st.Mode(), err)
	}
}
