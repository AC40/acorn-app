package agents

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"acorn/internal/acp"
)

// Updates of installed agents.
//
// Each version lies in a folder of its own (<dataDir>/<id>/v-<version>). An
// update installs the new one beside the old one, starts it once to see that
// it answers, and only then points the manifest to it. So a bot that is at
// work goes on with the files it started from, and an update that fails
// changes nothing. A folder goes away when nobody runs from it any more.

const (
	versionPrefix = "v-"
	oldPrefix     = "old-"
	// A release can be taken back. One that is installed without a question
	// must have been the newest for a day.
	autoUpdateWait = 24 * time.Hour
	// autoUpdateTries is how often a release that does not install is tried.
	autoUpdateTries = 2
	// checkStart bounds the first start of a new version.
	checkStart = 90 * time.Second
)

// Files that earlier versions of Acorn installed straight into the agent's
// folder, by the first part of the command's path.
var flatInstalls = map[string][]string{
	"node_modules": {"node_modules", "package.json", "package-lock.json"},
	"bin":          {"bin", "uv-tools"},
}

// updatable says whether the registry has a newer version than the installed one.
func updatable(in *Install, a RegistryAgent) bool {
	return in.Type != "local" && newerVersion(a.Version, in.Version)
}

// newerVersion compares two versions as semantic versioning does. Versions
// that are no numbers are newer when they are different.
func newerVersion(a, b string) bool {
	if a == "" || a == b {
		return false
	}
	na, pa, oka := parseVersion(a)
	nb, pb, okb := parseVersion(b)
	if !oka || !okb {
		return true
	}
	for i := range max(len(na), len(nb)) {
		var x, y int
		if i < len(na) {
			x = na[i]
		}
		if i < len(nb) {
			y = nb[i]
		}
		if x != y {
			return x > y
		}
	}
	return comparePre(pa, pb) > 0
}

func parseVersion(v string) (nums []int, pre string, ok bool) {
	v, _, _ = strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "+")
	v, pre, _ = strings.Cut(v, "-")
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, "", false
		}
		nums = append(nums, n)
	}
	return nums, pre, true
}

// comparePre orders what follows the "-": nothing is the finished release.
func comparePre(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	return slices.CompareFunc(strings.Split(a, "."), strings.Split(b, "."), func(x, y string) int {
		nx, ex := strconv.Atoi(x)
		ny, ey := strconv.Atoi(y)
		switch {
		case ex == nil && ey == nil:
			return nx - ny
		case ex == nil:
			return -1
		case ey == nil:
			return 1
		}
		return strings.Compare(x, y)
	})
}

// --- folders ---

// use returns the installed version and keeps its files until release is called.
func (s *Service) use(id string) (in *Install, release func(), ok bool) {
	s.useMu.Lock()
	defer s.useMu.Unlock()
	in, ok = s.readInstall(id)
	if !ok {
		return nil, nil, false
	}
	return in, s.holdLocked(id, filepath.Join(s.agentDir(id), s.topOf(in))), true
}

func (s *Service) holdLocked(id, dir string) func() {
	s.inUse[dir]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.useMu.Lock()
			last := s.inUse[dir] == 1
			if s.inUse[dir]--; last {
				delete(s.inUse, dir)
			}
			s.useMu.Unlock()
			if last {
				go s.prune(id) // a bot may wait for this to end
			}
		})
	}
}

// newVersionDir names a free folder for a version and holds it.
func (s *Service) newVersionDir(a RegistryAgent) (string, func()) {
	s.useMu.Lock()
	defer s.useMu.Unlock()
	base := filepath.Join(s.agentDir(a.ID), versionPrefix+sanitize(a.Version))
	dir := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			break
		}
		dir = base + "-" + strconv.Itoa(i)
	}
	return dir, s.holdLocked(a.ID, dir)
}

// topOf is the entry of the agent's folder that holds an install ("" when it
// lies elsewhere).
func (s *Service) topOf(in *Install) string {
	rel, err := filepath.Rel(s.agentDir(in.ID), in.Command)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return ""
	}
	top, _, _ := strings.Cut(rel, string(filepath.Separator))
	return top
}

// prune removes the versions of an agent that nobody uses. They get another
// name first, so that no new session starts from a folder that is going away.
func (s *Service) prune(id string) {
	dir := s.agentDir(id)
	s.useMu.Lock()
	in, ok := s.readInstall(id)
	if !ok || in.Type == "local" {
		s.useMu.Unlock()
		return // nothing says which files Acorn installed
	}
	keep := s.topOf(in)
	entries, _ := os.ReadDir(dir)
	var gone []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, oldPrefix) {
			gone = append(gone, filepath.Join(dir, n))
			continue
		}
		top := n
		for t, files := range flatInstalls {
			if slices.Contains(files, n) {
				top = t
			}
		}
		_, flat := flatInstalls[top]
		if !flat && !strings.HasPrefix(n, versionPrefix) && !strings.HasPrefix(n, "bin-") {
			continue
		}
		if top == keep || s.inUse[filepath.Join(dir, top)] > 0 {
			continue
		}
		old := filepath.Join(dir, oldPrefix+strconv.FormatInt(time.Now().UnixNano(), 36)+"-"+n)
		if os.Rename(filepath.Join(dir, n), old) == nil {
			gone = append(gone, old)
		}
	}
	s.useMu.Unlock()
	for _, g := range gone {
		_ = os.RemoveAll(g)
	}
}

// --- update ---

// InstalledVersion names what the next session of an agent runs on. It
// changes with every update, so that a live session can be opened again.
func (s *Service) InstalledVersion(id string) string {
	in, ok := s.readInstall(id)
	if !ok {
		return ""
	}
	return in.Version + " " + in.Command
}

// Update installs the newest version of an installed agent in the background
// and returns at once (updating=true).
func (s *Service) Update(ctx context.Context, id string) (AgentInfo, error) {
	a, started, err := s.startUpdate(ctx, id)
	if err != nil {
		return AgentInfo{}, err
	}
	if started {
		s.notify(id)
		go func() { _ = s.update(context.Background(), a) }()
	}
	return s.info(a), nil
}

// UpdateWait is Update that waits for the end.
func (s *Service) UpdateWait(ctx context.Context, id string) error {
	a, started, err := s.startUpdate(ctx, id)
	if err != nil || !started {
		return err
	}
	s.notify(id)
	return s.update(ctx, a)
}

func (s *Service) startUpdate(ctx context.Context, id string) (a RegistryAgent, started bool, err error) {
	a, ok := s.find(ctx, id)
	if !ok {
		return a, false, notFound(id)
	}
	in, ok := s.readInstall(id)
	if !ok {
		return a, false, notInstalled(id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st(id)
	if st.updating || st.installing {
		return a, false, nil
	}
	if !updatable(in, a) {
		return a, false, &Error{Code: "agent_current", Message: a.Name + " is up to date.", Status: 409}
	}
	st.updating, st.updateError = true, ""
	return a, true, nil
}

func (s *Service) update(ctx context.Context, a RegistryAgent) error {
	s.updateMu.Lock()
	_, err := s.installAgent(ctx, a, nil, s.starts)
	s.updateMu.Unlock()
	s.mu.Lock()
	st := s.st(a.ID)
	st.updating = false
	if err != nil {
		st.updateError = err.Error()
	}
	s.mu.Unlock()
	if err != nil {
		slog.Warn("agents: update", "agent", a.ID, "version", a.Version, "err", err)
		s.notify(a.ID)
		return err
	}
	slog.Info("agents: updated", "agent", a.ID, "version", a.Version)
	if s.cfg.OnUpdated != nil {
		s.cfg.OnUpdated(a.ID)
	}
	s.notify(a.ID)
	// The new version may have other models.
	pctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
	defer cancel()
	_, _ = s.Probe(pctx, a.ID)
	return nil
}

// starts checks that a new version starts and speaks ACP. It needs no sign-in.
func (s *Service) starts(ctx context.Context, in *Install) error {
	ctx, cancel := context.WithTimeout(ctx, checkStart)
	defer cancel()
	a, err := acp.Start(ctx, acp.Command{Path: in.Command, Args: in.Args, Env: s.agentEnv(in, s.cfg.AgentHome, profiles[in.ID].Env), Dir: s.agentDir(in.ID)},
		acp.StartOptions{ClientVer: s.cfg.ClientVersion})
	if err != nil {
		return &Error{Code: "update_failed", Message: "Version " + in.Version + " does not start.", Hint: err.Error()}
	}
	return a.Close()
}

// CheckUpdates asks the registry for new versions now.
func (s *Service) CheckUpdates(ctx context.Context) ([]AgentInfo, error) {
	if src, err := s.RefreshRegistry(ctx); err != nil || src != "network" {
		return nil, &Error{Code: "registry_unreachable", Message: "The list of agents could not be loaded.", Hint: "Check the server's internet connection, then try again.", Status: 502}
	}
	s.announce(ctx)
	return s.List(ctx)
}

// announce tells the apps of updates they have not heard of.
func (s *Service) announce(ctx context.Context) {
	for _, id := range s.Installed() {
		a, ok := s.find(ctx, id)
		in, installed := s.readInstall(id)
		if !ok || !installed || !updatable(in, a) {
			continue
		}
		s.mu.Lock()
		news := s.st(id).announced != a.Version
		s.st(id).announced = a.Version
		s.mu.Unlock()
		if news {
			s.notify(id)
		}
	}
}

// --- without being asked ---

// waitingRelease is a newer version that waits for its day.
type waitingRelease struct {
	Version string    `json:"version"`
	Due     time.Time `json:"due"`
	Tries   int       `json:"tries"`
}

func (s *Service) releasesPath() string { return filepath.Join(s.cfg.DataDir, "updates.json") }

// RunUpdates looks for new versions and, when the user wants it, installs
// them. It also removes versions that a stop of the server left behind.
func (s *Service) RunUpdates(ctx context.Context) {
	for _, id := range s.Installed() {
		s.prune(id)
	}
	wait := 5 * time.Minute // the start of the server is busy enough
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = 30 * time.Minute
		s.updateDue(ctx, time.Now())
	}
}

// updateDue is one round of RunUpdates.
func (s *Service) updateDue(ctx context.Context, now time.Time) {
	s.announce(ctx)
	waiting := map[string]waitingRelease{}
	if b, err := os.ReadFile(s.releasesPath()); err == nil {
		_ = json.Unmarshal(b, &waiting)
	}
	save := func() {
		b, _ := json.MarshalIndent(waiting, "", "  ")
		if err := os.WriteFile(s.releasesPath(), b, 0o644); err != nil {
			slog.Warn("agents: remember new versions", "err", err)
		}
	}
	defer save()
	for _, id := range s.Installed() {
		a, ok := s.find(ctx, id)
		in, installed := s.readInstall(id)
		if !ok || !installed || !updatable(in, a) {
			delete(waiting, id)
			continue
		}
		w := waiting[id]
		if w.Version != a.Version {
			// The day starts again with every other version.
			w = waitingRelease{Version: a.Version, Due: now.Add(autoUpdateWait)}
			waiting[id] = w
		}
		if now.Before(w.Due) || w.Tries >= autoUpdateTries || s.cfg.AutoUpdate == nil || !s.cfg.AutoUpdate(ctx) {
			continue
		}
		w.Tries++
		w.Due = now.Add(autoUpdateWait)
		waiting[id] = w
		save()
		if err := s.UpdateWait(ctx, id); err != nil && errors.Is(err, context.Canceled) {
			return
		}
	}
}
