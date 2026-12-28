package release

import (
	"bufio"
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
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const DefaultURL = "https://github.com/AC40/acorn-app/releases/latest/download"

const NightlyURL = "https://github.com/AC40/acorn-app/releases/download/nightly"

type Source struct {
	URL     string
	Nightly string

	Client *http.Client
	keys   []string
	any    bool
	max    int64
}

const maxProgram = 512 << 20

type Release struct {
	Version string
	from    Source
	sums    string
}

func From(url, key string) Source {
	if url = strings.TrimRight(strings.TrimSpace(url), "/"); url == "" {
		url = DefaultURL
	}
	s := Source{URL: url, Client: &http.Client{Timeout: 10 * time.Minute}, max: maxProgram}
	if url == DefaultURL {
		s.Nightly = NightlyURL
	}
	s.keys, s.any = keysFor(url, key)
	return s
}

func Program() string { return "acorn-" + runtime.GOOS + "-" + runtime.GOARCH }

var errMissing = errors.New("it is not there")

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
		err := fmt.Errorf("%s/%s answered %s", s.URL, name, resp.Status)
		if resp.StatusCode == 404 {
			err = fmt.Errorf("%w (%w)", err, errMissing)
		}
		return nil, err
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

func (s Source) Latest(ctx context.Context, nightlies bool) (Release, error) {
	r, err := s.latest(ctx)
	if err != nil || !nightlies || s.Nightly == "" {
		return r, err
	}
	at := s
	at.URL = s.Nightly
	n, err := at.latest(ctx)
	if errors.Is(err, errMissing) {
		return r, nil
	}
	if err != nil {
		return n, err
	}
	if !IsNightly(n.Version) || !Newer(n.Version, r.Version) {
		return r, nil
	}
	n.from.URL = s.Nightly[:strings.LastIndex(s.Nightly, "/")+1] + "v" + n.Version
	return n, nil
}

func (s Source) latest(ctx context.Context) (Release, error) {
	r := Release{from: s}
	v, err := s.small(ctx, "VERSION")
	if err != nil {
		return r, err
	}
	if r.Version = strings.TrimSpace(v); !isVersion(r.Version) {
		return r, fmt.Errorf("%s/VERSION holds no version", s.URL)
	}
	if r.sums, err = s.small(ctx, "SHA256SUMS"); err != nil {
		return r, err
	}
	if !s.any {
		sig, err := s.small(ctx, "SHA256SUMS.sig")
		if errors.Is(err, errMissing) {
			return r, ErrUnsigned
		}
		if err != nil {
			return r, err
		}
		if ok, err := verify(s.keys, []byte(r.sums), []byte(sig)); err != nil {
			return r, err
		} else if !ok {
			return r, ErrSignature
		}
	}
	if sum := sha256.Sum256([]byte(v)); hex.EncodeToString(sum[:]) != sumOf(r.sums, "VERSION") {
		return r, fmt.Errorf("the version of this release (%s) does not belong to its files. Try again later", r.Version)
	}
	return r, nil
}

func (s Source) program(ctx context.Context, sums string) (io.ReadCloser, error) {
	if sumOf(sums, Program()+".gz") == "" {
		return s.get(ctx, Program())
	}
	body, err := s.get(ctx, Program()+".gz")
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(body)
	if err != nil {
		body.Close()
		return nil, fmt.Errorf("the downloaded program is damaged: %w", err)
	}
	return struct {
		io.Reader
		io.Closer
	}{z, body}, nil
}

func isVersion(v string) bool { _, ok := parse(v); return ok }

func (r Release) Download(ctx context.Context, exe string) (string, error) {
	s, version := r.from, r.Version
	want := sumOf(r.sums, Program())
	if want == "" {
		return "", fmt.Errorf("the release has no program for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	body, err := s.program(ctx, r.sums)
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
	size, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, s.max+1))
	if err == nil && size > s.max {
		err = errors.New("the downloaded program is damaged (much too large)")
	}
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

func sumOf(sums, name string) string {
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

var versionForm = regexp.MustCompile(`^v?(\d{1,9})\.(\d{1,9})\.(\d{1,9})(-[0-9A-Za-z.-]{0,32})?$`)

func parse(v string) (out [3]int, ok bool) {
	parts := versionForm.FindStringSubmatch(v)
	if parts == nil {
		return out, false
	}
	for i := range out {
		out[i], _ = strconv.Atoi(parts[i+1])
	}
	return out, true
}

var nightlyForm = regexp.MustCompile(`^v?\d{1,9}\.\d{1,9}\.\d{1,9}-nightly\.(\d{1,9})$`)

func nightly(v string) (n int, ok bool) {
	m := nightlyForm.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	n, _ = strconv.Atoi(m[1])
	return n, true
}

func IsNightly(v string) bool { _, ok := nightly(v); return ok }

func IsDevelopment(v string) bool { return strings.Contains(v, "-") && !IsNightly(v) }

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
	if m, ok := nightly(a); ok {
		n, ok := nightly(b)
		return ok && m > n
	}
	return strings.Contains(b, "-") && !strings.Contains(a, "-")
}
