package voice

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// UVVersion is the uv release downloaded when the machine has none. uv
// makes the worker's Python environment; unlike "python3 -m venv" it
// needs no system package and brings its own Python when needed.
const UVVersion = "0.14.0"

func (s *Supervisor) uvBinary(ctx context.Context) (string, error) {
	if p, err := exec.LookPath("uv"); err == nil {
		return p, nil
	}
	local := filepath.Join(s.dir, "bin", "uv")
	if _, err := os.Stat(local); err == nil {
		return local, nil
	}
	s.setStep("Downloading uv (Python packages)…")
	if err := downloadUV(ctx, local); err != nil {
		return "", fmt.Errorf("could not download uv %s: %w", UVVersion, err)
	}
	return local, nil
}

func downloadUV(ctx context.Context, dst string) error {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	osName := map[string]string{"linux": "unknown-linux-gnu", "darwin": "apple-darwin"}[runtime.GOOS]
	if arch == "" || osName == "" {
		return errors.New("no uv release for " + runtime.GOOS + "/" + runtime.GOARCH)
	}
	name := "uv-" + arch + "-" + osName + ".tar.gz"
	base := "https://github.com/astral-sh/uv/releases/download/" + UVVersion + "/"
	sum, err := fetch(ctx, base+name+".sha256", 4096)
	if err != nil {
		return err
	}
	tgz, err := fetch(ctx, base+name, 100<<20)
	if err != nil {
		return err
	}
	got := sha256.Sum256(tgz)
	if f := strings.Fields(string(sum)); len(f) == 0 || f[0] != hex.EncodeToString(got[:]) {
		return errors.New("the download does not match its checksum")
	}
	gz, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return errors.New("uv is not in the archive")
		}
		if err != nil {
			return err
		}
		if filepath.Base(h.Name) != "uv" {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		tmp := dst + ".part"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, tr); err != nil {
			f.Close()
			return err
		}
		f.Close()
		return os.Rename(tmp, dst)
	}
}
