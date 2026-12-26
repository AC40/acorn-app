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
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// LiveKitVersion is the livekit-server release the server downloads when
// none is installed.
const LiveKitVersion = "1.14.1"

// UVVersion is the uv release downloaded when the machine has none. uv
// makes the worker's Python environment; unlike "python3 -m venv" it
// needs no system package and brings its own Python when needed.
const UVVersion = "0.14.0"

// livekitBinary finds livekit-server (ACORN_LIVEKIT_BIN, PATH, then
// <data>/voice/bin) or downloads it.
func (s *Supervisor) livekitBinary(ctx context.Context) (string, error) {
	if p := os.Getenv("ACORN_LIVEKIT_BIN"); p != "" {
		return p, nil
	}
	return s.program("livekit-server", func(dst string) error {
		s.setStep("Downloading the LiveKit server…")
		if err := downloadLiveKit(ctx, dst); err != nil {
			return fmt.Errorf("could not download livekit-server %s: %w", LiveKitVersion, err)
		}
		return nil
	})
}

func (s *Supervisor) uvBinary(ctx context.Context) (string, error) {
	return s.program("uv", func(dst string) error {
		s.setStep("Downloading uv (Python packages)…")
		if err := downloadUV(ctx, dst); err != nil {
			return fmt.Errorf("could not download uv %s: %w", UVVersion, err)
		}
		return nil
	})
}

// program finds a program in PATH, then in <data>/voice/bin, and else
// downloads it to there.
func (s *Supervisor) program(name string, download func(dst string) error) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	local := filepath.Join(s.dir, "bin", name)
	if _, err := os.Stat(local); err == nil {
		return local, nil
	}
	return local, download(local)
}

func downloadLiveKit(ctx context.Context, dst string) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return errors.New("no release for " + runtime.GOOS)
	}
	base := "https://github.com/livekit/livekit/releases/download/v" + LiveKitVersion + "/"
	name := fmt.Sprintf("livekit_%s_%s_%s.tar.gz", LiveKitVersion, runtime.GOOS, runtime.GOARCH)
	sums, err := fetch(ctx, base+"checksums.txt", 1<<20)
	if err != nil {
		return err
	}
	for l := range strings.Lines(string(sums)) {
		if f := strings.Fields(l); len(f) == 2 && f[1] == name {
			return installBinary(ctx, base+name, f[0], dst)
		}
	}
	return errors.New("no checksum for " + name)
}

func downloadUV(ctx context.Context, dst string) error {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	osName := map[string]string{"linux": "unknown-linux-gnu", "darwin": "apple-darwin"}[runtime.GOOS]
	if arch == "" || osName == "" {
		return errors.New("no uv release for " + runtime.GOOS + "/" + runtime.GOARCH)
	}
	url := "https://github.com/astral-sh/uv/releases/download/" + UVVersion + "/uv-" + arch + "-" + osName + ".tar.gz"
	sum, err := fetch(ctx, url+".sha256", 4096)
	if err != nil {
		return err
	}
	f := strings.Fields(string(sum))
	if len(f) == 0 {
		return errors.New("the checksum is empty")
	}
	return installBinary(ctx, url, f[0], dst)
}

// installBinary downloads a .tar.gz, checks its SHA-256 sum (hex) and writes
// the program in it that is named like dst to dst.
func installBinary(ctx context.Context, url, sum, dst string) error {
	tgz, err := fetch(ctx, url, 200<<20)
	if err != nil {
		return err
	}
	if got := sha256.Sum256(tgz); hex.EncodeToString(got[:]) != sum {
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
			return errors.New(filepath.Base(dst) + " is not in the archive")
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == filepath.Base(dst) {
			return writeWhole(dst, 0o755, tr)
		}
	}
}

// writeWhole writes a download so that dst is whole or not there: it is found by
// its name at the next start, and never downloaded again.
func writeWhole(dst string, mode os.FileMode, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err := errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return os.Rename(tmp, dst)
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, limit))
}
