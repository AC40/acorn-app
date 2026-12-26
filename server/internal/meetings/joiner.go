package meetings

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/meetings/attendee"
	"acorn/internal/meetings/stack"
)

// joiner is the program that joins calls: Acorn's own stack, or an Attendee of
// the user.
type joiner struct {
	own         bool
	client      *attendee.Client
	callbackKey string
	files       string // which files of Acorn the own stack was made with
}

// joinerCache is the joiner as it was last read.
type joinerCache struct {
	j        *joiner
	remote   bool      // the user's; the own stack is not looked for
	noRemote bool      // the user has none
	ownStamp time.Time // of connection.json
}

// joinerHealth is what the joiner last said about itself.
type joinerHealth struct {
	status    attendee.Status
	reachable bool
	missed    bool // the last question had no answer
	refused   bool // the key was not accepted
	checkedAt time.Time
}

// installation is a setup of the own stack that goes on now.
type installation struct {
	step     string
	progress float64
	cancel   context.CancelFunc
	done     chan struct{} // closed when it is over
}

type setupState struct {
	changing sync.Mutex // one change of the stored lists and settings at a time
	// removing keeps an update of its own from bringing back a joiner that the
	// user takes away just now.
	removing sync.Mutex

	mu       sync.Mutex
	joiner   joinerCache
	health   joinerHealth
	install  *installation // nil: none goes on
	failed   string        // why the last one did not work
	docker   *stack.Docker
	dockerAt time.Time

	calProblem *domain.Problem
	stored     *Storage // nil: not measured since the last change
	last       string   // the setup as last published
}

func (st *setupState) zoomReady() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.health.status.Zoom
}

func (st *setupState) isInstalling() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.install != nil
}

// reachesAcorn is false when the containers said that they cannot reach this
// server (it listens only on 127.0.0.1, or a firewall is in between).
func (st *setupState) reachesAcorn() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.health.status.Acorn == nil || *st.health.status.Acorn
}

func (s *Service) joinerDir() string { return filepath.Join(s.DataDir, stack.Folder) }

type remoteJoiner struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

// joiner returns the program that joins calls, or nil. "acorn meetings
// setup" can have made or changed it meanwhile, so the file is looked at.
func (s *Service) joiner() *joiner {
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	c := &st.joiner
	if !c.remote && !c.noRemote {
		r, err := load[remoteJoiner](context.Background(), s.Store.OpenSetting, keyRemote)
		if err != nil { // the own stack must not take the place of the user's
			s.Log.Error("meetings: read the joiner", "err", err)
			return nil
		}
		if r.URL != "" {
			c.j, c.remote = &joiner{client: &attendee.Client{URL: r.URL, Key: r.Key}}, true
		}
		c.noRemote = r.URL == ""
	}
	if c.remote {
		return c.j
	}
	info, err := os.Stat(filepath.Join(s.joinerDir(), "connection.json"))
	if err != nil {
		c.j, c.ownStamp = nil, time.Time{}
		return nil
	}
	if !info.ModTime().Equal(c.ownStamp) {
		c.ownStamp, c.j, st.health.checkedAt = info.ModTime(), nil, time.Time{}
		own, err := stack.Load(s.joinerDir())
		switch {
		case err != nil:
			s.Log.Error("meetings: read the joiner", "err", err)
		case own.Ready:
			c.j = &joiner{own: true, callbackKey: own.CallbackKey, files: own.Files, client: &attendee.Client{URL: own.URL, Key: own.Key, Storage: own.Storage, StorageAddr: own.StorageAddr}}
		}
	}
	return c.j
}

func (s *Service) forgetJoiner() {
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	st.joiner, st.health = joinerCache{}, joinerHealth{}
}

// look asks the joiner how it is.
func (s *Service) look(ctx context.Context) {
	j := s.joiner()
	st := &s.setup
	if j == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var now attendee.Status
	var err error
	if j.own {
		now, err = j.client.Status(ctx)
	} else {
		err = j.client.Check(ctx)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.joiner.j != j {
		return
	}
	h := &st.health
	h.checkedAt = s.Now()
	h.refused = attendee.StatusOf(err) == 401 || attendee.StatusOf(err) == 403
	if err == nil {
		h.reachable, h.missed, h.status = true, false, now
		return
	}
	// A busy server can miss one answer. Only the second miss in a row counts.
	h.reachable = h.reachable && !h.missed && !h.refused
	h.missed = true
}

// lookIfOld is for an app that shows the setup.
func (s *Service) lookIfOld(ctx context.Context) {
	s.setup.mu.Lock()
	old := s.Now().Sub(s.setup.health.checkedAt) > 10*time.Second
	s.setup.mu.Unlock()
	if old {
		// An app that goes away meanwhile says nothing about the joiner.
		s.look(context.WithoutCancel(ctx))
		s.publishSetup(ctx) // else the next change back looks like no change
	}
}

func (s *Service) loadSetup(ctx context.Context) {
	s.spawn(func(ctx context.Context) {
		s.findDocker(ctx)
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		updated := false // once is enough: a failure shows in the setup
		for {
			st := &s.setup
			st.mu.Lock()
			age := s.Now().Sub(st.health.checkedAt)
			bad := !st.health.reachable || st.health.missed
			st.mu.Unlock()
			if age > 3*time.Minute || bad {
				s.look(ctx)
			}
			if !updated {
				updated = s.updateStack(ctx)
			}
			s.publishSetup(ctx)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}

// updateStack starts an update of Acorn's own joiner when it is old. It
// reports whether it tried.
func (s *Service) updateStack(ctx context.Context) bool {
	s.setup.removing.Lock()
	defer s.setup.removing.Unlock()
	if !s.stackIsOld(ctx) {
		return false
	}
	if err := s.Install(ctx); err != nil {
		s.Log.Info("meetings: the joiner is not updated", "err", err)
	}
	return true
}

// stackIsOld reports whether Acorn can bring its own stack up to date now. It
// takes some seconds, because the big part (the image) is the same.
func (s *Service) stackIsOld(ctx context.Context) bool {
	j, st := s.joiner(), &s.setup
	if j == nil || !j.own || j.files == stack.Files() {
		return false
	}
	st.mu.Lock()
	ok := st.health.reachable && st.install == nil && st.docker != nil && st.health.status.Version == stack.Version && st.health.status.Busy == 0
	st.mu.Unlock()
	return ok && !s.busy(ctx)
}

func (s *Service) findDocker(ctx context.Context) *stack.Docker {
	st := &s.setup
	st.mu.Lock()
	d, at := st.docker, st.dockerAt
	st.mu.Unlock()
	if d != nil || time.Since(at) < time.Minute {
		return d
	}
	if !s.NoDocker && stack.Supported() == "" {
		d, _ = stack.FindDocker(ctx, false)
	}
	st.mu.Lock()
	st.docker, st.dockerAt = d, time.Now()
	st.mu.Unlock()
	return d
}

// busy says whether a bot is on its way, in a call, or still saves one.
func (s *Service) busy(ctx context.Context) bool {
	calls, _, err := InUse(ctx, s.Store)
	return err != nil || calls > 0
}

// mayEnd says why the joiner cannot be given up now.
func (s *Service) mayEnd(ctx context.Context) error {
	calls, unsaved, err := InUse(ctx, s.Store)
	switch {
	case err != nil:
		return err
	case calls > 0:
		return httpx.Err(409, "in_a_call", "A bot is in a call now, or still saves one.", "Take it out first, or wait some minutes.")
	case unsaved > 0:
		return httpx.Err(409, "not_saved", "A recording is still only in the program that joins calls.", "Open the meeting that says so and try again, or delete it.")
	}
	return nil
}

// Install sets the own joiner up, or updates it, beside the caller.
func (s *Service) Install(ctx context.Context) error {
	if why := stack.Supported(); why != "" {
		return httpx.Err(409, "not_supported", "This server cannot run the program that joins calls.", why)
	}
	s.setup.mu.Lock()
	s.setup.dockerAt = time.Time{}
	s.setup.mu.Unlock()
	d := s.findDocker(ctx)
	if d == nil {
		return httpx.Err(409, "docker_not_usable", "Acorn may not use Docker on the server.", "Run this on the server: "+setupCommand)
	}
	if s.busy(ctx) {
		return httpx.Err(409, "in_a_call", "A bot is in a call now.", "Wait until the call is over: an update would take it out.")
	}
	run := s.runCtx()
	if run == nil || run.Err() != nil {
		return errStops
	}
	ctx, cancel := context.WithTimeout(run, 90*time.Minute)
	job := &installation{step: "Starting", cancel: cancel, done: make(chan struct{})}
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.install != nil {
		cancel()
		return nil
	}
	if !s.spawn(func(context.Context) {
		defer close(job.done)
		defer cancel()
		s.runInstall(ctx, d, job)
	}) {
		cancel()
		return errStops
	}
	st.install, st.failed = job, ""
	return nil
}

var errStops = errors.New("the server stops")

func (s *Service) runInstall(ctx context.Context, d *stack.Docker, job *installation) {
	st := &s.setup
	over := func(failed string) {
		st.mu.Lock()
		st.install, st.failed = nil, failed
		st.mu.Unlock()
		s.publishSetup(context.WithoutCancel(ctx))
	}
	// A bot that was being made just now is made; from here on they wait.
	s.sending.Lock()
	busy := s.busy(ctx)
	s.sending.Unlock() //nolint:staticcheck // only waits
	if busy {
		over("")
		return
	}
	// Two Acorns on one computer must not share the containers, so a second one
	// has a name of its own. "" is the name used before, or the usual one.
	o := stack.Options{Dir: s.joinerDir(), Project: os.Getenv("ACORN_JOINER_PROJECT"), AcornPort: s.Port}
	_, err := s.installStack(ctx, d, o, func(step string, f float64) {
		st.mu.Lock()
		job.step, job.progress = step, f
		st.mu.Unlock()
		s.publishSetup(ctx)
	})
	if err == nil {
		err = s.Store.SealSetting(ctx, keyRemote, "")
	}
	s.forgetJoiner()
	s.look(context.WithoutCancel(ctx)) // the seats and keys are known before the next bot goes
	switch {
	case err == nil:
		over("")
	case ctx.Err() != nil:
		over("It was stopped. Set it up again: it goes on where it was.")
	default:
		s.Log.Error("meetings: set up the joiner", "err", err)
		over(domain.Truncate(err.Error(), 600))
	}
}

// Connect uses an Attendee that is there already.
func (s *Service) Connect(ctx context.Context, address, key string) error {
	address, key = strings.TrimRight(strings.TrimSpace(address), "/"), strings.TrimSpace(key)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return httpx.Invalid("This is not an address.", "It looks like https://app.attendee.dev.")
	}
	if key == "" {
		return httpx.Invalid("The key is missing.", "Make one in Attendee under Settings › API Keys.")
	}
	address = strings.TrimSuffix(address, "/api/v1")
	if err := s.mayEnd(ctx); err != nil {
		return err
	}
	c := &attendee.Client{URL: address, Key: key}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.Check(cctx); err != nil {
		switch st := attendee.StatusOf(err); {
		case st == 401 || st == 403:
			return httpx.Err(400, "joiner_refused", "Attendee does not accept this key.", "Make a new one in Attendee under Settings › API Keys.")
		case st == 0:
			return httpx.Err(502, "joiner_unreachable", "Nothing answers at this address.", "Check the address, and that the server can reach it.")
		default:
			return httpx.Err(502, "joiner_unreachable", "There is no Attendee at this address.", domain.Truncate(err.Error(), 200))
		}
	}
	if err := s.Store.SealSetting(ctx, keyRemote, string(domain.MustJSON(remoteJoiner{address, key}))); err != nil {
		return err
	}
	if err := s.forgetLeftovers(ctx); err != nil {
		return err
	}
	s.forgetJoiner()
	s.look(ctx)
	s.publishSetup(ctx)
	return nil
}

// Disconnect forgets the joiner. An own one is stopped; its image stays, so
// that a new setup is quick.
func (s *Service) Disconnect(ctx context.Context) error {
	if err := s.mayEnd(ctx); err != nil {
		return err
	}
	st := &s.setup
	st.removing.Lock()
	defer st.removing.Unlock()
	st.mu.Lock()
	job := st.install
	st.mu.Unlock()
	if job != nil { // else it would set up again what is removed here
		job.cancel()
		select {
		case <-job.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	st.mu.Lock()
	st.failed = "" // the user stopped it: that is no failure
	st.mu.Unlock()
	remote, err := s.Store.Setting(ctx, keyRemote)
	if err != nil {
		return err
	}
	if remote != "" {
		if err := s.Store.SealSetting(ctx, keyRemote, ""); err != nil {
			return err
		}
	} else if _, err := os.Stat(s.joinerDir()); err == nil {
		d := s.findDocker(ctx)
		_, err := os.Stat(filepath.Join(s.joinerDir(), "compose.yaml"))
		if d == nil && err == nil { // else a setup broke off early: only files
			return httpx.Err(409, "docker_not_usable", "Acorn may not use Docker on the server.", "Run this on the server: acorn meetings remove")
		}
		if err := stack.Stop(ctx, d, s.joinerDir(), true); err != nil {
			return httpx.Err(502, "docker_failed", "The containers could not be stopped.", domain.Truncate(err.Error(), 300))
		}
	}
	if err := s.forgetLeftovers(ctx); err != nil {
		return err
	}
	s.forgetJoiner()
	s.publishSetup(ctx)
	return nil
}

// SetZoom gives the joiner the keys of the user's Zoom app. Acorn keeps no
// copy.
func (s *Service) SetZoom(ctx context.Context, id, secret string) error {
	j := s.joiner()
	if j == nil {
		return httpx.Err(409, "joiner_not_set_up", "Joining calls is not set up yet.", "Set it up first.")
	}
	if !j.own {
		return httpx.Err(409, "zoom_elsewhere", "This Attendee is not Acorn's own.", "Put the Zoom keys in there, under Settings › Credentials.")
	}
	id, secret = strings.TrimSpace(id), strings.TrimSpace(secret)
	if (id == "") != (secret == "") {
		return httpx.Invalid("Both the client ID and the client secret are needed.", "They are in the Zoom App Marketplace, in your app under App Credentials.")
	}
	if err := j.client.SetZoom(ctx, id, secret); err != nil {
		return httpx.Err(502, "joiner_unreachable", "The program that joins calls did not take the keys.", "Try again.")
	}
	s.look(ctx)
	s.publishSetup(ctx)
	return nil
}
