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

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

const (
	versionPrefix   = "v-"
	oldPrefix       = "old-"
	autoUpdateWait  = 24 * time.Hour
	autoUpdateTries = 2
	checkStart      = 90 * time.Second
)

var flatInstalls = map[string][]string{
	"node_modules": {"node_modules", "package.json", "package-lock.json"},
	"bin":          {"bin", "uv-tools"},
}

func updatable(in *install, a registryAgent) bool {
	return newerVersion(a.Version, in.Version)
}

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

func (s *Service) use(id string) (in *install, release func(), ok bool) {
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
				s.pruneInBackground(id)
			}
		})
	}
}

func (s *Service) newVersionDir(a registryAgent) (string, func()) {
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

func (s *Service) topOf(in *install) string {
	rel, err := filepath.Rel(s.agentDir(in.ID), in.Command)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return ""
	}
	top, _, _ := strings.Cut(rel, string(filepath.Separator))
	return top
}

func (s *Service) pruneInBackground(id string) {
	s.background(func(context.Context) { s.prune(id) })
}

func (s *Service) prune(id string) {
	s.useMu.Lock()
	retired := s.retireUnusedLocked(id)
	s.useMu.Unlock()
	for _, dir := range retired {
		_ = os.RemoveAll(dir)
	}
}

func (s *Service) retireUnusedLocked(id string) (retired []string) {
	dir := s.agentDir(id)
	in, ok := s.readInstall(id)
	keep := ""
	if ok {
		keep = s.topOf(in)
	}
	if keep == "" {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, oldPrefix) {
			retired = append(retired, filepath.Join(dir, n))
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
			retired = append(retired, old)
		}
	}
	return retired
}

func (s *Service) InstalledVersion(id string) string {
	in, ok := s.readInstall(id)
	if !ok {
		return ""
	}
	return in.Version + " " + in.Command
}

func (s *Service) Update(ctx context.Context, id string) error {
	a, started, err := s.startUpdate(ctx, id)
	if err != nil || !started {
		return err
	}
	s.notify(id)
	s.background(func(ctx context.Context) { _ = s.update(ctx, a) })
	return nil
}

func (s *Service) updateWait(ctx context.Context, id string) error {
	a, started, err := s.startUpdate(ctx, id)
	if err != nil || !started {
		return err
	}
	s.notify(id)
	return s.update(ctx, a)
}

func (s *Service) startUpdate(ctx context.Context, id string) (a registryAgent, started bool, err error) {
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
		return a, false, &runtime.Problem{Code: "agent_current", Message: a.Name + " is up to date.", Status: 409}
	}
	st.updating, st.updateError = true, ""
	return a, true, nil
}

func (s *Service) update(ctx context.Context, a registryAgent) error {
	s.updateMu.Lock()
	_, err := s.installAgent(ctx, a, s.starts)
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
	pctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
	defer cancel()
	_, _ = s.probe(pctx, a.ID)
	return nil
}

func (s *Service) starts(ctx context.Context, in *install) error {
	ctx, cancel := context.WithTimeout(ctx, checkStart)
	defer cancel()
	a, err := s.startAgent(ctx, in, s.cfg.AgentHome, s.agentDir(in.ID), s.profileEnv(in.ID))
	if err != nil {
		return &runtime.Problem{Code: "update_failed", Message: "Version " + in.Version + " does not start.", Hint: err.Error()}
	}
	return a.Close()
}

func (s *Service) CheckUpdates(ctx context.Context) ([]domain.AgentInfo, error) {
	if err := s.reg.refresh(ctx); err != nil {
		return nil, &runtime.Problem{Code: "registry_unreachable", Message: "The list of agents could not be loaded.",
			Hint: "Check the server's internet connection, then try again. (" + err.Error() + ")", Status: 502}
	}
	s.announce(ctx)
	return s.List(ctx), nil
}

func (s *Service) announce(ctx context.Context) {
	for _, id := range s.installed() {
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

type waitingRelease struct {
	Version string    `json:"version"`
	Due     time.Time `json:"due"`
	Tries   int       `json:"tries"`
}

func (s *Service) releasesPath() string { return filepath.Join(s.cfg.DataDir, "updates.json") }

func (s *Service) RunUpdates(ctx context.Context) {
	for _, id := range s.installed() {
		s.prune(id)
	}
	wait := 5 * time.Minute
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
	for _, id := range s.installed() {
		a, ok := s.find(ctx, id)
		in, installed := s.readInstall(id)
		if !ok || !installed || !updatable(in, a) {
			delete(waiting, id)
			continue
		}
		w := waiting[id]
		if w.Version != a.Version {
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
		if err := s.updateWait(ctx, id); err != nil && errors.Is(err, context.Canceled) {
			return
		}
	}
}
