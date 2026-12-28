package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/release"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

const whenIdleKey = "update:when_idle"

const (
	codeUnreachable = "unreachable"
	codeUpToDate    = "up_to_date"
	codeRunning     = "update_running"
)

func problem(code, message, hint string) error {
	return &runtime.Problem{Code: code, Message: message, Hint: hint, Status: http.StatusConflict}
}

type Status struct {
	Version   string     `json:"version"`
	Latest    string     `json:"latest,omitempty"`
	Newer     bool       `json:"newer"`
	CheckedAt *time.Time `json:"checkedAt"`

	Way
	Auto      bool `json:"auto"`
	Nightlies bool `json:"nightlies"`

	Busy []string `json:"busy"`

	Progress
	At *time.Time `json:"at"`
}

type Options struct {
	Store   *store.Store
	DataDir string
	Version string
	Source  release.Source
	Log     *slog.Logger
	Way     func() Way
	Busy    func(ctx context.Context) ([]string, error)
	Tell    func(ctx context.Context, title, body string)
	Launch  func(w Way, dataDir string) error
}

type Service struct {
	Options
	mu      sync.Mutex
	latest  string
	checked time.Time
	quiet   int

	now      func() time.Time
	nextLook time.Time
	nextTry  time.Time
}

func New(o Options) *Service {
	deps.Check("selfupdate", o, "Log", "Launch")
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Launch == nil {
		o.Launch = launch
	}
	o.Way = sync.OnceValue(o.Way)
	return &Service{Options: o, now: domain.Now}
}

func (s *Service) path() string { return ReportPath(s.DataDir) }

func (s *Service) report() Report {
	r := ReadReport(s.path())
	if r.brokeOff(domain.Now()) {
		if r.State, r.Step = Done, ""; r.To != s.Version {
			r.State, r.Message = Failed, "The update broke off. Nothing changed if the version is the one from before."
		}
		_ = r.Write(s.path())
	}
	return r
}

func (s *Service) busy(ctx context.Context) []string {
	b, err := s.Busy(ctx)
	if err != nil {
		s.Log.Warn("update: look for work that runs", "err", err)
		return []string{"something that Acorn cannot look up"}
	}
	return b
}

func (s *Service) Status(ctx context.Context) Status {
	r := s.report()
	st := Status{Version: s.Version, Way: s.Way(), Auto: s.Auto(ctx), Nightlies: s.Nightlies(ctx), Busy: s.busy(ctx), Progress: r.Progress}
	st.CanNightlies = s.canNightlies()
	if st.Nightlies && os.Getenv("ACORN_IN_IMAGE") != "" && !release.IsNightly(s.Version) {
		st.Command = dockerNightly
	}
	if !r.At.IsZero() {
		st.At = &r.At
	}
	if st.Busy == nil {
		st.Busy = []string{}
	}
	if r.State != Running && s.waits(ctx) {
		st.State, st.Message = Waiting, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.checked.IsZero() {
		at := s.checked
		st.Latest, st.CheckedAt, st.Newer = s.latest, &at, release.Newer(s.latest, s.Version)
	}
	return st
}

func (s *Service) Check(ctx context.Context) error {
	nightlies := s.Nightlies(ctx)
	r, err := s.Source.Latest(ctx, nightlies)
	if errors.Is(err, release.ErrUnsigned) || errors.Is(err, release.ErrSignature) {
		s.Log.Error("update: the release was refused", "err", err)
		return problem("bad_release", "There is a new version of Acorn, but the server does not trust it.", "Its signature is missing or wrong, so nothing was installed. Try again later, and report it if this stays.")
	}
	if err != nil {
		s.Log.Warn("update: look for a new version", "err", err)
		return problem(codeUnreachable, "The server cannot look for new versions right now.", "It needs the internet for that. Try again later.")
	}
	if nightlies != s.Nightlies(ctx) {
		return s.Check(ctx)
	}
	s.mu.Lock()
	s.latest, s.checked = r.Version, s.now()
	s.mu.Unlock()
	if s.seen(ctx).Version != r.Version {
		s.keepSeen(ctx, seen{Version: r.Version, Since: s.now()})
	}
	return nil
}

func (s *Service) waits(ctx context.Context) bool {
	v, _ := s.Store.Setting(ctx, whenIdleKey)
	return v != ""
}

func (s *Service) Start(ctx context.Context, whenIdle bool) error {
	w := s.Way()
	if !w.Can {
		return problem("not_possible", w.Reason, strings.TrimSpace(w.Hint+" "+w.Command))
	}
	if s.report().State == Running {
		return problem(codeRunning, "An update is already running.", "Wait until it is done.")
	}
	if err := s.Check(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	latest := s.latest
	s.mu.Unlock()
	if !release.Newer(latest, s.Version) {
		return problem(codeUpToDate, "Acorn "+s.Version+" is the newest version.", "There is nothing to install.")
	}
	if whenIdle && len(s.busy(ctx)) > 0 {
		return s.Store.SetSetting(ctx, whenIdleKey, "1")
	}
	return s.begin(ctx, latest, whenIdle)
}

func (s *Service) Cancel(ctx context.Context) error {
	if s.report().State == Running {
		return problem(codeRunning, "An update that has started cannot be stopped.", "It takes a minute or two. If it fails, the version from before comes back.")
	}
	if err := s.Store.DeleteSetting(ctx, whenIdleKey); err != nil {
		return err
	}
	if err := os.Remove(s.path()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *Service) begin(ctx context.Context, to string, whenIdle bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ReadReport(s.path()).State == Running {
		return problem(codeRunning, "An update is already running.", "Wait until it is done.")
	}
	if err := s.Store.DeleteSetting(ctx, whenIdleKey); err != nil {
		return err
	}
	r := Report{Progress: Progress{State: Running, From: s.Version, To: to, Step: "Starting"}, Started: domain.Now(), WhenIdle: whenIdle}
	if err := r.Write(s.path()); err != nil {
		return err
	}
	s.Log.Info("update: start", "from", s.Version, "to", to, "service", s.Way().Service)
	if err := s.Launch(s.Way(), s.DataDir); err != nil {
		s.Log.Error("update: start", "err", err)
		r.State, r.Step, r.Message = Failed, "", "The update could not start: "+err.Error()
		r.Told = true
		_ = r.Write(s.path())
		return problem("not_possible", r.Message, "Run this on the server: acorn update")
	}
	return nil
}

func (s *Service) Run(ctx context.Context) {
	s.afterTimer(ctx)
	if w := s.Way(); w.AutoBefore {
		if v, err := s.Store.Setting(ctx, autoKey); err == nil && v == "" {
			if err := KeepAuto(ctx, s.Store, true); err != nil {
				s.Log.Error("update: keep the choice of the installation", "err", err)
			}
		}
	}
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
	}
}

func (s *Service) Tick(ctx context.Context) {
	r := s.report()
	if r.WhenIdle && !r.Told && (r.State == Done || r.State == Failed) {
		r.Told = true
		if err := r.Write(s.path()); err == nil {
			if r.State == Done {
				s.Tell(ctx, "Acorn was updated", "The server runs Acorn "+r.To+" now.")
			} else {
				s.Tell(ctx, "The update did not work", r.Message)
			}
		}
	}
	if r.State == Running {
		return
	}
	need, asked := quietTicks, s.waits(ctx)
	if !asked {
		need = s.quietFor(ctx)
	}
	if need == 0 || !asked && s.now().Before(s.nextTry) {
		s.quiet = 0
		if s.Way().Nightly {
			s.tellTimer(false, false, "")
		}
		return
	}
	if len(s.busy(ctx)) > 0 {
		s.quiet = 0
	} else {
		s.quiet++
	}
	if !asked && !s.Way().Can {
		s.tellTimer(true, s.quiet >= need, s.seen(ctx).Version)
		return
	}
	if s.quiet < need {
		return
	}
	s.quiet = 0
	if !asked {
		s.startAuto(ctx)
	} else if err := s.Start(ctx, true); err != nil {
		s.notStarted(ctx, err)
	}
}

func (s *Service) notStarted(ctx context.Context, err error) {
	note := "The server could not start it. Its log says why."
	var p *runtime.Problem
	if errors.As(err, &p) {
		if p.Code == codeUnreachable {
			return
		}
		note = p.Error()
	}
	s.Log.Warn("update: start when idle", "err", err)
	if err := s.Store.DeleteSetting(ctx, whenIdleKey); err != nil {
		s.Log.Error("update: forget the wish to update", "err", err)
		return
	}
	if p != nil && (p.Code == codeUpToDate || p.Code == codeRunning) {
		return
	}
	s.Tell(ctx, "The update did not work", note)
}

func launch(w Way, dataDir string) error {
	args := []string{w.Program, "update", "--data", dataDir, "--service", w.Service, "--report", ReportPath(dataDir)}
	if w.Service == MacService {
		// launchd ends the processes of a service that are in its group.
		c := exec.Command(args[0], args[1:]...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := c.Start(); err != nil {
			return err
		}
		go func() { _ = c.Wait() }()
		return nil
	}
	// systemd ends all processes of a service, so the update becomes one of
	// its own. The settings of this server go with it in a file: arguments are
	// in the list of processes, and every user of the machine can ask systemd
	// for the environment of a unit.
	settings := filepath.Join(dataDir, "update.env")
	if err := os.WriteFile(settings, environmentFile(os.Environ()), 0o600); err != nil {
		return err
	}
	defer os.Remove(settings)
	// With "exec", systemd-run returns when the program runs, so when the file
	// was read.
	run := []string{"--quiet", "--collect", "--unit=" + strings.TrimSuffix(w.Service, ".service") + "-app-update",
		"--property=Type=exec", "--property=EnvironmentFile=" + settings, "--"}
	if out, err := exec.Command("systemd-run", append(systemctlArgs(w.User, run...), args...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func environmentFile(environ []string) []byte {
	var out bytes.Buffer
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	for _, e := range environ {
		if name, value, _ := strings.Cut(e, "="); strings.HasPrefix(name, "ACORN_") || name == "PATH" || name == "HOME" || name == "SSL_CERT_FILE" {
			fmt.Fprintf(&out, "%s=\"%s\"\n", name, quote.Replace(value))
		}
	}
	return out.Bytes()
}
