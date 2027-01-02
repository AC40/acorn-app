package botlimits

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

type Kind string

const (
	KindSystemd Kind = "systemd"
	KindWatch   Kind = "watch"
)

const (
	gb         = int64(1) << 30
	settingKey = "bot_limits"
	warnedKey  = "bot_limits_disk_warned"

	every       = 2 * time.Second
	quiet       = 10 * time.Minute
	diskEvery   = 30 * time.Minute
	diskHurry   = 30 * time.Second
	diskOnAsk   = 5 * time.Minute
	groupReview = "review"
)

type Config struct {
	Store   *store.Store
	DataDir string
	Systemd bool
	Tell    func(context.Context, Event)
	Log     *slog.Logger
}

type Machine struct {
	Memory     int64 `json:"memory"`
	Processors int   `json:"processors"`
	Disk       int64 `json:"disk"`
}

type Usage struct {
	Memory    int64 `json:"memory"`
	Processes int64 `json:"processes"`
	Disk      int64 `json:"disk"`
}

type State struct {
	Kind     Kind             `json:"kind"`
	Can      []string         `json:"can"`
	Machine  Machine          `json:"machine"`
	Defaults domain.BotLimits `json:"defaults"`
	All      domain.BotLimits `json:"all"`
	Usage    map[string]Usage `json:"usage"`
}

type Service struct {
	cfg     Config
	machine Machine

	cg *cgroups
	w  *watch

	mu     sync.Mutex
	groups map[string]*group
	asked  time.Time
}

type group struct {
	id  string
	dir string

	mu      sync.Mutex
	limits  domain.BotLimits
	applied string
	seen    counters
	used    time.Time
	told    map[Code]time.Time
	warned  bool

	disk     int64
	diskAt   time.Time
	diskTook time.Duration
}

func New(cfg Config) *Service {
	deps.Check("botlimits", cfg, "Log")
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	s := &Service{cfg: cfg, machine: readMachine(cfg.DataDir), w: newWatch(filepath.Join(cfg.DataDir, "run", "limits")), groups: map[string]*group{}}
	if !cfg.Systemd {
		return s
	}
	cg, err := newCgroups(cfg.DataDir, s.defaults())
	if err != nil {
		cfg.Log.Info("limits: the server watches the programs of the bots itself", "why", err)
		return s
	}
	s.cg = cg
	cfg.Log.Info("limits: systemd holds the limits of the bots", "cgroup", cg.root)
	return s
}

func (s *Service) Kind() Kind {
	if s.cg != nil {
		return KindSystemd
	}
	return KindWatch
}

func (s *Service) defaults() domain.BotLimits { return defaultsFor(s.machine) }

var (
	memorySteps = []int64{1, 2, 4, 8, 16, 32, 64, 128}
	diskSteps   = []int64{5, 10, 20, 50, 100, 200, 500, 1000}
)

func defaultsFor(m Machine) domain.BotLimits {
	memory, disk := 4*gb, 5*gb
	if m.Memory > 0 {
		memory = nearest(memorySteps, m.Memory*6/10, m.Memory)
	}
	if m.Disk > 0 {
		disk = nearest(diskSteps, m.Disk/4, m.Disk)
	}
	return domain.BotLimits{
		Memory:    domain.Ptr(memory),
		Processes: domain.Ptr(int64(4096)),
		CPU:       domain.Ptr(int64(0)),
		Disk:      domain.Ptr(disk),
		DiskStop:  domain.Ptr(false),
	}
}

func nearest(steps []int64, want, most int64) int64 {
	best := steps[0] * gb
	for _, step := range steps[1:] {
		n := step * gb
		if n <= most && max(n-want, want-n) < max(best-want, want-best) {
			best = n
		}
	}
	return best
}

func (s *Service) All(ctx context.Context) (domain.BotLimits, error) {
	var l domain.BotLimits
	v, err := s.cfg.Store.Setting(ctx, settingKey)
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), &l)
	}
	if err != nil {
		return domain.BotLimits{}, fmt.Errorf("read the limits of all bots: %w", err)
	}
	return l, nil
}

func (s *Service) SetAll(ctx context.Context, l domain.BotLimits) error {
	if err := s.cfg.Store.SetSetting(ctx, settingKey, string(domain.MustJSON(l))); err != nil {
		return err
	}
	s.review(context.WithoutCancel(ctx))
	return nil
}

func (s *Service) For(ctx context.Context, botID string) (domain.BotLimits, error) {
	all, err := s.All(ctx)
	if err != nil {
		return domain.BotLimits{}, err
	}
	below := all.Over(s.defaults())
	if botID == groupReview {
		return below, nil
	}
	b, err := s.cfg.Store.Bot(ctx, botID)
	if err != nil {
		return domain.BotLimits{}, err
	}
	if b.Limits != nil {
		return b.Limits.Over(below), nil
	}
	return below, nil
}

func (s *Service) State(ctx context.Context) (State, error) {
	all, err := s.All(ctx)
	if err != nil {
		return State{}, err
	}
	st := State{Kind: s.Kind(), Can: []string{"memory", "processes", "disk"}, Machine: s.machine, Defaults: s.defaults(), All: all, Usage: map[string]Usage{}}
	if s.cg != nil && s.cg.cpu {
		st.Can = append(st.Can, "cpu")
	}
	s.mu.Lock()
	s.asked = time.Now()
	s.mu.Unlock()
	for _, g := range s.list() {
		if g.id != groupReview {
			st.Usage[g.id] = s.usage(g)
		}
	}
	return st, nil
}

func (s *Service) usage(g *group) Usage {
	u := s.w.usage(g.id)
	if s.cg != nil {
		c := s.cg.usage(g.id)
		u.Memory, u.Processes = u.Memory+c.Memory, u.Processes+c.Processes
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	u.Disk = g.disk
	return u
}

func (s *Service) Note(ctx context.Context, botID string) string {
	l, err := s.For(ctx, botID)
	if err != nil {
		s.cfg.Log.Warn("limits: a bot does not hear of its limits", "bot", botID, "err", err)
		return ""
	}
	var parts []string
	if *l.Memory > 0 {
		parts = append(parts, size(*l.Memory)+" of memory")
	}
	if *l.Processes > 0 {
		parts = append(parts, fmt.Sprintf("%d processes", *l.Processes))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Your programs together may use " + strings.Join(parts, " and ") + `. A program that ends with "Killed" or exit code 137 went over the memory: do the work in smaller parts.`
}

func (s *Service) Wrap(dir string, inner runtime.WrapFunc) runtime.WrapFunc {
	return func(path string, args []string) (string, []string) {
		path, args = inner.Apply(path, args)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		g := s.group(ctx, dir)
		if s.held(ctx, g) {
			return s.cg.command(g.id, path, args)
		}
		p, a, err := s.w.command(g.id, path, args)
		if err != nil {
			s.cfg.Log.Warn("limits: a command of a bot runs without limits", "bot", g.id, "err", err)
			return path, args
		}
		return p, a
	}
}

func (s *Service) group(ctx context.Context, dir string) *group {
	id := s.owner(ctx, dir)
	limits, err := s.For(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[id]
	if g == nil {
		g = &group{id: id, disk: -1, limits: s.defaults(), told: map[Code]time.Time{}}
		if s.cg != nil {
			g.seen = s.cg.counters(id)
		}
		s.groups[id] = g
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dir, g.used = dir, time.Now()
	if err != nil {
		s.cfg.Log.Warn("limits: the limits of a bot cannot be read; the ones before stay", "bot", id, "err", err)
		return g
	}
	g.limits = limits
	return g
}

func (s *Service) owner(ctx context.Context, dir string) string {
	if filepath.Base(filepath.Dir(dir)) != "bots" {
		return groupReview
	}
	b, err := s.cfg.Store.Bot(ctx, filepath.Base(dir))
	if err == nil {
		return b.ID
	}
	if !errors.Is(err, store.ErrNotFound) {
		for _, g := range s.list() {
			if g.folder() == dir {
				return g.id
			}
		}
	}
	return groupReview
}

func (g *group) folder() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dir
}

func (s *Service) list() []*group {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*group, 0, len(s.groups))
	for _, g := range s.groups {
		out = append(out, g)
	}
	return out
}

func (s *Service) held(ctx context.Context, g *group) bool {
	if s.cg == nil || !s.cg.alive() {
		return false
	}
	if err := s.apply(ctx, g); err != nil {
		s.cfg.Log.Warn("limits: systemd did not take the limits of a bot; the server watches it", "bot", g.id, "err", err)
		return false
	}
	return true
}

func (s *Service) apply(ctx context.Context, g *group) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	want := properties(g.limits, s.machine.Processors)
	key := strings.Join(want, " ")
	if g.applied == key && s.cg.has(g.id) {
		return nil
	}
	if err := s.cg.set(ctx, g.id, want); err != nil {
		return err
	}
	g.applied = key
	return nil
}

func (s *Service) review(ctx context.Context) {
	for _, g := range s.list() {
		l, err := s.For(ctx, g.id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			s.forget(g)
		case err != nil:
			s.cfg.Log.Warn("limits: the limits of a bot cannot be read; the ones before stay", "bot", g.id, "err", err)
		default:
			g.mu.Lock()
			g.limits = l
			g.mu.Unlock()
			s.held(ctx, g)
		}
	}
}

func (s *Service) forget(g *group) {
	if s.usage(g).Processes > 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Since(g.used) > 2*every {
		delete(s.groups, g.id)
	}
}

func (s *Service) Run(ctx context.Context) {
	var disks sync.WaitGroup
	defer disks.Wait()
	disks.Go(func() { s.runDisk(ctx) })
	t := time.NewTicker(every)
	defer t.Stop()
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if i%5 == 0 {
			s.review(ctx)
		}
		s.tick(ctx)
	}
}

func (s *Service) tick(ctx context.Context) {
	groups := map[string]*group{}
	limits := map[string]domain.BotLimits{}
	for _, g := range s.list() {
		g.mu.Lock()
		groups[g.id], limits[g.id] = g, g.limits
		g.mu.Unlock()
		if s.cg != nil {
			s.tickSlice(ctx, g, limits[g.id])
		}
	}
	for id, r := range s.w.check(limits) {
		s.tell(ctx, groups[id], r)
	}
}

func (s *Service) tickSlice(ctx context.Context, g *group, l domain.BotLimits) {
	now := s.cg.counters(g.id)
	g.mu.Lock()
	was := g.seen
	g.seen = now
	g.mu.Unlock()
	if now.killed > was.killed {
		s.tell(ctx, g, reached{code: OverMemory, limit: *l.Memory, machineFull: now.oom <= was.oom})
	}
	if now.processes.reachedLimitSince(was.processes) {
		s.tell(ctx, g, reached{code: TooManyProcesses, limit: *l.Processes})
	}
}

func (s *Service) tell(ctx context.Context, g *group, r reached) {
	s.cfg.Log.Warn("limits: a bot reached a limit", "bot", g.id, "limit", r.code, "value", r.limit, "machineFull", r.machineFull, "program", r.program)
	if g.id == groupReview {
		return
	}
	g.mu.Lock()
	again := time.Since(g.told[r.code]) < quiet
	if !again {
		g.told[r.code] = time.Now()
	}
	g.mu.Unlock()
	if again {
		return
	}
	b, err := s.cfg.Store.Bot(ctx, g.id)
	if err != nil {
		s.cfg.Log.Warn("limits: nobody hears of the limit", "bot", g.id, "err", err)
		return
	}
	e := Event{BotID: g.id, Code: r.code}
	e.Text, e.Bot = r.words(b.Name)
	s.cfg.Tell(ctx, e)
}

func (s *Service) Close() {
	s.w.kill()
	if s.cg != nil {
		s.cg.stop()
	}
}

func size(n int64) string {
	if n >= gb {
		return strings.TrimSuffix(strconv.FormatFloat(float64(n)/float64(gb), 'f', 1, 64), ".0") + " GB"
	}
	return strconv.FormatInt(n>>20, 10) + " MB"
}

func readMachine(dir string) Machine {
	m := Machine{Processors: goruntime.NumCPU()}
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) == nil {
		m.Disk = int64(st.Blocks) * int64(st.Bsize)
	}
	if goruntime.GOOS == "darwin" {
		out, _ := exec.Command("/usr/sbin/sysctl", "-n", "hw.memsize").Output()
		m.Memory, _ = strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		return m
	}
	m.Memory = wordsOf("/proc/meminfo").after("MemTotal:") << 10
	if b, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 && n < m.Memory {
			m.Memory = n
		}
	}
	return m
}

type words []string

func wordsOf(file string) words {
	b, _ := os.ReadFile(file)
	return strings.Fields(string(b))
}

func (w words) after(name string) int64 {
	if i := slices.Index(w, name); i >= 0 && i+1 < len(w) {
		n, _ := strconv.ParseInt(w[i+1], 10, 64)
		return n
	}
	return 0
}
