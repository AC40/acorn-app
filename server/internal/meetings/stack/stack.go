package stack

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Version = "1.115.3"

const (
	image  = "acorn-attendee:" + Version
	source = "https://github.com/attendee-labs/attendee.git#v" + Version
)

const Folder = "joiner"

const CallbackPath = "/api/internal/meetings/transcribe"

//go:embed files
var files embed.FS

type Options struct {
	Dir       string
	Project   string
	AcornPort int
	Seats     int
}

type Connection struct {
	URL         string `json:"url"`
	Key         string `json:"key"`
	Storage     string `json:"storage"`
	StorageAddr string `json:"storageAddr"`
	CallbackKey string `json:"callbackKey"`
	Project     string `json:"project"`
	Seats       int    `json:"seats"`
	Version     string `json:"version"`
	Ready       bool   `json:"ready"`
	Files       string `json:"files,omitempty"`
}

var Files = sync.OnceValue(func() string {
	print := sha256.New()
	entries, _ := files.ReadDir("files")
	for _, e := range entries {
		raw, _ := files.ReadFile("files/" + e.Name())
		print.Write(raw)
	}
	return fmt.Sprintf("%x", print.Sum(nil)[:8])
})

const connectionFile = "connection.json"

func Load(dir string) (Connection, error) {
	var c Connection
	raw, err := os.ReadFile(filepath.Join(dir, connectionFile))
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

func (c Connection) save(dir string) error {
	raw, _ := json.MarshalIndent(c, "", "  ")
	return writePrivate(filepath.Join(dir, connectionFile), raw)
}

func writePrivate(path string, raw []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var ErrNoDocker = errors.New("Docker is not installed, or this user may not use it")

type Docker struct{ prefix []string }

func FindDocker(ctx context.Context, ask bool) (*Docker, error) {
	ways := [][]string{{"docker"}, {"sudo", "-n", "docker"}}
	if ask {
		ways = append(ways, []string{"sudo", "docker"})
	}
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, ErrNoDocker
	}
	for _, w := range ways {
		if _, err := exec.LookPath(w[0]); err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if len(w) == 2 && w[0] == "sudo" {
			cancel()
			cctx, cancel = context.WithTimeout(ctx, 3*time.Minute)
		}
		cmd := exec.CommandContext(cctx, w[0], append(w[1:len(w):len(w)], "info", "--format", "{{.ServerVersion}}")...)
		if ask {
			cmd.Stdin = os.Stdin
		}
		out, err := cmd.Output()
		cancel()
		if err == nil && len(bytes.TrimSpace(out)) > 0 {
			return &Docker{prefix: w}, nil
		}
	}
	return nil, ErrNoDocker
}

func (d *Docker) command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, d.prefix[0], append(d.prefix[1:len(d.prefix):len(d.prefix)], args...)...)
}

func (d *Docker) run(ctx context.Context, line func(string), args ...string) error {
	cmd := d.command(ctx, args...)
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	var tail []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			t := strings.TrimSpace(sc.Text())
			if t == "" {
				continue
			}
			if tail = append(tail, t); len(tail) > 12 {
				tail = tail[1:]
			}
			if line != nil {
				line(t)
			}
		}
		_, _ = io.Copy(io.Discard, r)
	}()
	err := cmd.Run()
	w.Close()
	<-done
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("docker %s: %w\n%s", args[0], err, strings.Join(tail, "\n"))
	}
	return nil
}

type Progress func(step string, fraction float64)

func Supported() string {
	if runtime.GOOS != "linux" {
		return "Acorn can run the program that joins calls only on a Linux server. Connect an Attendee that runs elsewhere."
	}
	if runtime.GOARCH != "amd64" {
		return "The program that joins calls needs a computer with an Intel or AMD processor. Connect an Attendee that runs elsewhere."
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "This Acorn runs in a container itself, so it cannot start other containers. Run Attendee beside it and connect it with its address."
	}
	return ""
}

func Install(ctx context.Context, d *Docker, o Options, report Progress) (Connection, error) {
	if report == nil {
		report = func(string, float64) {}
	}
	if why := Supported(); why != "" {
		return Connection{}, errors.New(why)
	}
	report("Writing the settings", 0.01)
	if old, _ := Load(o.Dir); o.Project == "" && old.Project == "" {
		o.Project = d.freeName(ctx, o.Dir)
	}
	c, err := write(o)
	if err != nil {
		return c, err
	}
	if err := d.command(ctx, "image", "inspect", image).Run(); err != nil {
		const need = 12 << 30
		if free, err := FreeBytes(o.Dir); err == nil && free < need {
			return c, fmt.Errorf("the disk has %d GB free, and the setup needs about %d GB while it builds. Make room and try again", free>>30, need>>30)
		}
		report("Building the program (this takes 10 to 20 minutes, once)", 0.03)
		step := regexp.MustCompile(`^#(\d+) \[[^\]]*?(\d+)/(\d+)\]`)
		best := 0.0
		err := d.run(ctx, func(l string) {
			if m := step.FindStringSubmatch(l); m != nil {
				a, _ := strconv.Atoi(m[2])
				b, _ := strconv.Atoi(m[3])
				if f := float64(a) / float64(max(b, 1)); f > best {
					best = f
					report("Building the program (this takes 10 to 20 minutes, once)", 0.03+0.72*f)
				}
			}
		}, "build", "--progress", "plain", "--platform", "linux/amd64", "-t", image, source)
		if err != nil {
			return c, fmt.Errorf("the program could not be built: %w", err)
		}
	}
	report("Starting it", 0.8)
	if err := d.run(ctx, nil, o.compose("up", "-d", "--remove-orphans")...); err != nil {
		return c, fmt.Errorf("the containers did not start: %w", err)
	}
	report("Waiting until it answers", 0.9)
	if err := waitReady(ctx, c, 4*time.Minute); err != nil {
		return c, err
	}
	c.Ready, c.Files = true, Files()
	if err := c.save(o.Dir); err != nil {
		return c, err
	}
	report("Ready", 1)
	return c, nil
}

func (d *Docker) freeName(ctx context.Context, dir string) string {
	const name = "acorn-joiner"
	out, err := d.command(ctx, "ps", "-a", "--filter", "label=com.docker.compose.project="+name, "--format", `{{.Label "com.docker.compose.project.working_dir"}}`).Output()
	if err == nil {
		for _, w := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if w != "" && w != dir {
				return fmt.Sprintf("%s-%x", name, sha256.Sum256([]byte(dir)))[:len(name)+7]
			}
		}
	}
	return name
}

func (o Options) compose(args ...string) []string {
	return append([]string{"compose", "--project-directory", o.Dir, "--env-file", filepath.Join(o.Dir, "compose.env"), "-f", filepath.Join(o.Dir, "compose.yaml")}, args...)
}

func Stop(ctx context.Context, d *Docker, dir string, data bool) error {
	o := Options{Dir: dir}
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); errors.Is(err, os.ErrNotExist) {
		if data {
			return os.RemoveAll(dir)
		}
		return nil
	}
	args := []string{"down", "--timeout", "120"}
	if data {
		args = append(args, "--volumes")
	}
	if err := d.run(ctx, nil, o.compose(args...)...); err != nil {
		return err
	}
	if data {
		return os.RemoveAll(dir)
	}
	return nil
}

func write(o Options) (Connection, error) {
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return Connection{}, err
	}
	old, err := Load(o.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return old, fmt.Errorf("%s is damaged: %w", filepath.Join(o.Dir, connectionFile), err)
	}
	env, err := readEnv(filepath.Join(o.Dir, "joiner.env"))
	if err != nil {
		return old, err
	}
	keep := func(name string, make func() string) string {
		if v := env[name]; v != "" {
			return v
		}
		return make()
	}
	if o.Project == "" {
		o.Project = old.Project
	}
	port, storagePort := portOf(strings.TrimPrefix(old.URL, "http://")), portOf(old.StorageAddr)
	if port == 0 {
		if port, err = freePort(7790, storagePort); err != nil {
			return old, err
		}
	}
	if storagePort == 0 {
		if storagePort, err = freePort(port+1, port); err != nil {
			return old, err
		}
	}
	if o.Seats == 0 {
		o.Seats = old.Seats
	}
	if o.Seats <= 0 {
		o.Seats = 2
	}
	c := Connection{
		URL: "http://127.0.0.1:" + strconv.Itoa(port), Key: keep("ACORN_JOINER_KEY", token),
		Storage: "storage:9000", StorageAddr: "127.0.0.1:" + strconv.Itoa(storagePort),
		CallbackKey: old.CallbackKey, Project: o.Project, Seats: o.Seats, Version: Version, Ready: old.Ready, Files: old.Files,
	}
	if c.CallbackKey == "" {
		c.CallbackKey = token()
	}
	pg := keep("POSTGRES_PASSWORD", token)
	acornPort := o.AcornPort
	if acornPort == 0 {
		acornPort = 7777
	}
	vars := [][2]string{
		{"DJANGO_SETTINGS_MODULE", "attendee.settings.acorn_settings"},
		{"DJANGO_SECRET_KEY", keep("DJANGO_SECRET_KEY", token)},
		{"CREDENTIALS_ENCRYPTION_KEY", keep("CREDENTIALS_ENCRYPTION_KEY", fernetKey)},
		{"ACORN_JOINER_KEY", c.Key},
		{"ACORN_JOINER_SEATS", strconv.Itoa(c.Seats)},
		{"POSTGRES_DB", "attendee"},
		{"POSTGRES_USER", "attendee"},
		{"POSTGRES_PASSWORD", pg},
		{"POSTGRES_HOST", "postgres"},
		{"POSTGRES_PORT", "5432"},
		{"POSTGRES_SSL_REQUIRE", "false"},
		{"DJANGO_SSL_REQUIRE", "false"},
		{"REDIS_URL", "redis://redis:6379/5"},
		{"DISABLE_EMAIL", "true"},
		{"DISABLE_SIGNUP", "true"},
		{"DISABLE_ADMIN", "true"},
		{"SITE_DOMAIN", "localhost"},
		{"AWS_ENDPOINT_URL", "http://" + c.Storage},
		{"AWS_ACCESS_KEY_ID", keep("AWS_ACCESS_KEY_ID", token)},
		{"AWS_SECRET_ACCESS_KEY", keep("AWS_SECRET_ACCESS_KEY", token)},
		{"AWS_DEFAULT_REGION", "us-east-1"},
		{"AWS_RECORDING_STORAGE_BUCKET_NAME", "recordings"},
		{"LAUNCH_BOT_METHOD", "celery"},
		{"ENABLE_CHROME_SANDBOX", "true"},
		{"ENABLE_WAITING_ROOM_STATE_FOR_WEB_BOTS", "true"},
		{"PREJOIN_LEAVE_OR_MEETING_END_IS_FATAL_ERROR", "true"},
		{"MASK_TRANSCRIPT_IN_LOGS", "true"},
		{"CUSTOM_ASYNC_TRANSCRIPTION_URL", "http://host.docker.internal:" + strconv.Itoa(acornPort) + CallbackPath},
		{"CUSTOM_ASYNC_TRANSCRIPTION_TIMEOUT", "180"},
		{"PYTHONUNBUFFERED", "1"},
	}
	var b strings.Builder
	b.WriteString("# Made by Acorn. Private.\n")
	for _, v := range vars {
		b.WriteString(v[0] + "=" + v[1] + "\n")
	}
	if err := writePrivate(filepath.Join(o.Dir, "joiner.env"), []byte(b.String())); err != nil {
		return c, err
	}
	entries, err := files.ReadDir("files")
	if err != nil {
		return c, err
	}
	for _, e := range entries {
		raw, err := files.ReadFile("files/" + e.Name())
		if err != nil {
			return c, err
		}
		// Not private: a container reads them as another user.
		if err := os.WriteFile(filepath.Join(o.Dir, e.Name()), raw, 0o644); err != nil {
			return c, err
		}
	}
	compose := fmt.Sprintf("ACORN_JOINER_PROJECT=%s\nACORN_JOINER_IMAGE=%s\nACORN_JOINER_PORT=%d\nACORN_JOINER_STORAGE_PORT=%d\nACORN_JOINER_SEATS=%d\nACORN_JOINER_SEAT_MEMORY=4g\nACORN_JOINER_FILES=%s\n",
		o.Project, image, port, storagePort, o.Seats, Files())
	if err := writePrivate(filepath.Join(o.Dir, "compose.env"), []byte(compose)); err != nil {
		return c, err
	}
	return c, c.save(o.Dir)
}

func waitReady(ctx context.Context, c Connection, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	client := &http.Client{Timeout: 5 * time.Second}
	last := "it did not answer"
	for {
		req, _ := http.NewRequestWithContext(ctx, "GET", c.URL+"/acorn/status", nil)
		req.Header.Set("Authorization", "Token "+c.Key)
		if res, err := client.Do(req); err == nil {
			var s struct{ Seats int }
			err := json.NewDecoder(res.Body).Decode(&s)
			res.Body.Close()
			switch {
			case res.StatusCode == 200 && err == nil && s.Seats > 0:
				return nil
			case res.StatusCode == 200:
				last = "no seat is ready"
			default:
				last = fmt.Sprintf("it answered %d", res.StatusCode)
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the program that joins calls did not get ready in time: %s. Look at its log: docker compose -p %s logs", last, c.Project)
		case <-time.After(2 * time.Second):
		}
	}
}

func readEnv(path string) (map[string]string, error) {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the settings in %s cannot be read: %w", path, err)
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(l, "#") {
			out[k] = v
		}
	}
	return out, nil
}

func token() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func fernetKey() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.URLEncoding.EncodeToString(b[:])
}

func portOf(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

func freePort(from, not int) (int, error) {
	for p := from; p < from+200; p++ {
		if p == not {
			continue
		}
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err == nil {
			l.Close()
			return p, nil
		}
	}
	return 0, errors.New("no free port was found for the program that joins calls")
}
