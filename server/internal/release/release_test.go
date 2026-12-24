package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.2.0", "0.1.9", true}, {"0.10.0", "0.9.0", true}, {"0.1.0", "0.1.0", false}, {"0.1.0", "0.1.0-dev", true},
		{"0.1.0-dev", "0.1.0", false}, {"0.1.0", "0.2.0", false}, {"nonsense", "0.1.0", false}, {"v1.0.0", "0.9.9", true}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestDownloadChecksTheProgram(t *testing.T) {
	program := []byte("#!/bin/sh\necho acorn 0.2.0\n")
	sum := sha256.Sum256(program)
	files := map[string]string{"/VERSION": "0.2.0\n", "/" + Program(): string(program), "/SHA256SUMS": hex.EncodeToString(sum[:]) + "  " + Program() + "\n"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(b))
	}))
	defer srv.Close()
	ctx, s, exe := context.Background(), From(srv.URL+"/"), filepath.Join(t.TempDir(), "acorn")

	if v, err := s.Latest(ctx); err != nil || v != "0.2.0" {
		t.Fatal(v, err)
	}
	p, err := s.Download(ctx, exe, "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != string(program) {
		t.Fatalf("got %q", got)
	}
	os.Remove(p)

	if _, err := s.Download(ctx, exe, "0.3.0"); err == nil {
		t.Error("a program of another version was accepted")
	}
	files["/"+Program()] = "#!/bin/sh\necho acorn 0.2.0 # changed on the way\n"
	if _, err := s.Download(ctx, exe, "0.2.0"); err == nil {
		t.Error("a changed program was accepted")
	}
	if left, _ := os.ReadDir(filepath.Dir(exe)); len(left) != 0 {
		t.Errorf("a refused download stayed: %v", left)
	}
}
