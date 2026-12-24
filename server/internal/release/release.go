// Package release finds, checks and installs a new version of the server.
//
// A release is a folder on a web server with VERSION, SHA256SUMS and one
// program for each system (acorn-linux-amd64 and so on). tools/release.sh
// makes it. ACORN_RELEASE_URL names another folder than DefaultURL.
package release

import (
	"bufio"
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
	"strconv"
	"strings"
	"time"
)

// DefaultURL is where releases are.
var DefaultURL = "https://github.com/AC40/acorn-app/releases/latest/download"

// Source is a folder with a release.
type Source struct {
	URL    string
	Client *http.Client
}

// From returns the source the environment names, or the default one.
func From(env string) Source {
	if env = strings.TrimSpace(env); env == "" {
		env = DefaultURL
	}
	return Source{URL: strings.TrimRight(env, "/"), Client: &http.Client{Timeout: 10 * time.Minute}}
}

// Program is the file name of the server program for this machine.
func Program() string { return "acorn-" + runtime.GOOS + "-" + runtime.GOARCH }

func (s Source) get(ctx context.Context, name string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.URL+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", s.URL, err)
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s/%s answered %s", s.URL, name, resp.Status)
	}
	return resp.Body, nil
}

func (s Source) small(ctx context.Context, name string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := s.get(ctx, name)
	if err != nil {
		return "", err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, 1<<20))
	return string(b), err
}

// Latest is the version of the release.
func (s Source) Latest(ctx context.Context) (string, error) {
	v, err := s.small(ctx, "VERSION")
	if err != nil {
		return "", err
	}
	v = strings.TrimSpace(v)
	if _, ok := parse(v); !ok {
		return "", fmt.Errorf("%s/VERSION holds no version", s.URL)
	}
	return v, nil
}

// Download puts the program next to exe and returns its path. It fails when
// the file is not the one SHA256SUMS names, or does not say it is version.
func (s Source) Download(ctx context.Context, exe, version string) (string, error) {
	sums, err := s.small(ctx, "SHA256SUMS")
	if err != nil {
		return "", err
	}
	want := sumOf(sums, Program())
	if want == "" {
		return "", fmt.Errorf("the release has no program for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	body, err := s.get(ctx, Program())
	if err != nil {
		return "", err
	}
	defer body.Close()
	f, err := os.CreateTemp(filepath.Dir(exe), ".acorn-new-*")
	if err != nil {
		return "", err
	}
	path := f.Name()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), body)
	if err == nil {
		err = f.Chmod(0o755)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != want {
		err = errors.New("the downloaded program is damaged (wrong checksum)")
	}
	if err == nil {
		var out []byte
		if out, err = exec.CommandContext(ctx, path, "version").Output(); err != nil {
			err = fmt.Errorf("the new program does not run here: %w", err)
		} else if got := strings.TrimSpace(strings.TrimPrefix(string(out), "acorn ")); got != version {
			err = fmt.Errorf("the release says it is %s, but its program says %s", version, got)
		}
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// sumOf finds a file's checksum in the output of sha256sum.
func sumOf(sums, name string) string {
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "-")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Newer reports whether version a comes after b. A version with a suffix
// ("0.1.0-dev") comes before the same one without.
func Newer(a, b string) bool {
	x, ok := parse(a)
	if !ok {
		return false
	}
	y, ok := parse(b)
	if !ok {
		return true
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return strings.Contains(b, "-") && !strings.Contains(a, "-")
}
