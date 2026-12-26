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

// whenIdleKey keeps the wish "update when no bot works" over a restart.
const whenIdleKey = "update:when_idle"

// Codes of problems that mean something to Tick.
const (
	codeUnreachable = "unreachable"
	codeUpToDate    = "up_to_date"
	codeRunning     = "update_running"
)

func problem(code, message, hint string) error {
	return &runtime.Problem{Code: code, Message: message, Hint: hint, Status: http.StatusConflict}
}

// Status is what the app shows.
type Status struct {
	Version string `json:"version"`
	// Latest is the newest version, when somebody looked.
	Latest    string     `json:"latest,omitempty"`
	Newer     bool       `json:"newer"`
	CheckedAt *time.Time `json:"checkedAt"`

	Way
	// Auto: new versions are installed at night without being asked.
	Auto bool `json:"auto"`
	// Nightlies: new versions include the nightly ones.
	Nightlies bool `json:"nightlies"`

	// Busy is what an update would interrupt, in words.
	Busy []string `json:"busy"`

	Progress
	At *time.Time `json:"at"`
}

// Options are what the service needs.
type Options struct {
	Store   *store.Store
	DataDir string
	Version string
	Source  release.Source
	Log     *slog.Logger
	// Way is how this server runs.
	Way func() Way
	// Busy names what works now.
	Busy func(ctx context.Context) ([]string, error)
	// Tell leaves a note in the inbox.
	Tell func(ctx context.Context, title, body string)
	// Launch starts "acorn update". Default: a process outside of this service.
	Launch func(w Way, dataDir string) error
}

// Service updates the server.
type Service struct {
	Options
	mu      sync.Mutex
	latest  string
	checked time.Time
	quiet   int // how often in a row nothing worked

	now      func() time.Time // tests have their own
	nextLook time.Time        // for a new version, without being asked
	nextTry  time.Time        // of an update without being asked
}

// New makes the service.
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

// report reads the last report and ends one that nobody works on.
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

// busy names what an update would interrupt. When nobody can say, that counts
// as work: a restart at the wrong moment does more harm than a wait.
func (s *Service) busy(ctx context.Context) []string {
	b, err := s.Busy(ctx)
	if err != nil {
		s.Log.Warn("update: look for work that runs", "err", err)
		return []string{"something that Acorn cannot look up"}
	}
	return b
}

// Status is where things stand.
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

// Check looks for a new version.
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
		return s.Check(ctx) // the choice changed on the way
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

// Start updates now, or as soon as nothing works any more.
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

// Cancel forgets the wish to update later, or the result of the last update.
// An update that runs goes on: to stop it halfway would do harm.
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
		r.Told = true // by the answer
		_ = r.Write(s.path())
		return problem("not_possible", r.Message, "Run this on the server: acorn update")
	}
	return nil
}

// Run starts an update that waits or that nobody has to ask for, and tells the user how one ended that
// nobody watched.
func (s *Service) Run(ctx context.Context) {
	s.afterTimer(ctx)
	if w := s.Way(); w.AutoBefore {
		// The choice from the installation, now where the app can change it.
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

// Tick is one look of Run.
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
	// Between two steps of a bot nothing works for a moment.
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

// notStarted ends the wish for an update that cannot start, and says so: the
// user chose to wait and looks at something else.
func (s *Service) notStarted(ctx context.Context, err error) {
	note := "The server could not start it. Its log says why."
	var p *runtime.Problem
	if errors.As(err, &p) {
		if p.Code == codeUnreachable {
			return // the next look tries again
		}
		note = p.Error()
	}
	s.Log.Warn("update: start when idle", "err", err)
	if err := s.Store.DeleteSetting(ctx, whenIdleKey); err != nil {
		s.Log.Error("update: forget the wish to update", "err", err)
		return // it is still there, so the next look comes here again
	}
	if p != nil && (p.Code == codeUpToDate || p.Code == codeRunning) {
		return // the user has what he wanted
	}
	s.Tell(ctx, "The update did not work", note)
}

// launch starts "acorn update" so that it does not end with this service.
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

// environmentFile has the settings of this server in the form of systemd
// (systemd.exec(5), EnvironmentFile).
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
