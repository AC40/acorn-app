// Package botlimits keeps the programs of one bot from taking the whole
// server: memory, processes, processor and disk. It wraps every command a bot
// starts, around the sandbox. On Linux with systemd the kernel holds the
// limits (cgroup.go); elsewhere the server looks at the programs every two
// seconds (watch.go).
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

// Kind says how the limits are held.
type Kind string

const (
	KindSystemd Kind = "systemd" // the kernel, through cgroups
	KindWatch   Kind = "watch"   // the server looks every two seconds
)

const (
	gb         = int64(1) << 30
	settingKey = "bot_limits"
	warnedKey  = "bot_limits_disk_warned"

	every       = 2 * time.Second
	quiet       = 10 * time.Minute // between two notes about the same thing
	diskEvery   = 30 * time.Minute // for the warning
	diskHurry   = 30 * time.Second // while a disk limit stops programs
	diskOnAsk   = 5 * time.Minute  // while somebody looks at the page
	groupReview = "review"         // the safety check, which belongs to no bot
)

// Config configures the service.
type Config struct {
	Store   *store.Store
	DataDir string
	// Systemd lets the systemd of the user hold the limits where it can. Else
	// the server watches the programs itself.
	Systemd bool
	// Tell brings an event to the user and to the bot.
	Tell func(context.Context, Event)
	Log  *slog.Logger
}

// Machine is what the server has.
type Machine struct {
	Memory     int64 `json:"memory"`
	Processors int   `json:"processors"`
	Disk       int64 `json:"disk"`
}

// Usage is what the programs of a bot take now. Disk is its folder, -1
// before it was measured.
type Usage struct {
	Memory    int64 `json:"memory"`
	Processes int64 `json:"processes"`
	Disk      int64 `json:"disk"`
}

// State is what clients see.
type State struct {
	Kind Kind `json:"kind"`
	// Can lists the limits that work here: memory, processes, cpu, disk.
	Can     []string `json:"can"`
	Machine Machine  `json:"machine"`
	// Defaults are Acorn's own values, All what the user set for all bots.
	Defaults domain.BotLimits `json:"defaults"`
	All      domain.BotLimits `json:"all"`
	Usage    map[string]Usage `json:"usage"`
}

// Service holds the limits.
type Service struct {
	cfg     Config
	machine Machine

	cg *cgroups // nil: only the watch
	w  *watch

	mu     sync.Mutex
	groups map[string]*group
	asked  time.Time // when a client last looked
}

// group is the programs of one bot.
type group struct {
	id  string // bot id, or groupReview
	dir string

	mu      sync.Mutex
	limits  domain.BotLimits // with no gaps
	applied string           // what the slice has
	seen    counters
	used    time.Time          // the last start of a program
	told    map[Code]time.Time // the last note about each limit
	warned  bool               // about the disk, since the server started

	disk     int64 // -1: not measured
	diskAt   time.Time
	diskTook time.Duration
}

// New returns the service. With Config.Systemd it tries out systemd, and stops
// what a server that crashed left running in the slices of its bots.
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

// Kind says how the limits are held.
func (s *Service) Kind() Kind {
	if s.cg != nil {
		return KindSystemd
	}
	return KindWatch
}

// defaults protect the server and leave a bot room to work.
func (s *Service) defaults() domain.BotLimits { return defaultsFor(s.machine) }

// The steps that the apps offer, in GB (LimitWords in LimitSettings.swift).
// A default is one of them, so that the list in the settings has it too.
var (
	memorySteps = []int64{1, 2, 4, 8, 16, 32, 64, 128}
	diskSteps   = []int64{5, 10, 20, 50, 100, 200, 500, 1000}
)

func defaultsFor(m Machine) domain.BotLimits {
	memory, disk := 4*gb, 5*gb // when the size of the machine is unknown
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

// nearest returns the step closest to want that is not over most, in bytes.
// Between two steps it takes the smaller one. A machine below the first step
// gets the first step.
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

// All returns what the user set for all bots.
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

// SetAll replaces what is set for all bots.
func (s *Service) SetAll(ctx context.Context, l domain.BotLimits) error {
	if err := s.cfg.Store.SetSetting(ctx, settingKey, string(domain.MustJSON(l))); err != nil {
		return err
	}
	// The limits are saved, so they count also when the client hangs up now.
	s.review(context.WithoutCancel(ctx))
	return nil
}

// For returns the limits of a bot with no gaps.
func (s *Service) For(ctx context.Context, botID string) (domain.BotLimits, error) {
	all, err := s.All(ctx)
	if err != nil {
		return domain.BotLimits{}, err
	}
	below := all.Over(s.defaults())
	if botID == groupReview { // a bot can have this word as its handle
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

// State returns everything a settings page shows.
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

// Note is the line about the limits in a bot's system prompt.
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

// Wrap returns what starts a command of a bot under its limits. dir is the
// folder of the bot, inner its sandbox (nil = none).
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
		if err != nil { // a full disk must not stop the bots
			s.cfg.Log.Warn("limits: a command of a bot runs without limits", "bot", g.id, "err", err)
			return path, args
		}
		return p, a
	}
}

// group returns the group of the bot with the folder dir, with its limits as
// they are now.
func (s *Service) group(ctx context.Context, dir string) *group {
	id := s.owner(ctx, dir)
	limits, err := s.For(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[id]
	if g == nil {
		g = &group{id: id, disk: -1, limits: s.defaults(), told: map[Code]time.Time{}}
		if s.cg != nil {
			// The slice of a bot that was deleted and is back has counted before.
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

// owner is the id of the bot whose folder dir is, or groupReview.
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

// held gives the slice of a bot its limits. false: systemd does not hold them
// now, so the watch does.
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

// review brings changed settings to the programs that run.
func (s *Service) review(ctx context.Context) {
	for _, g := range s.list() {
		l, err := s.For(ctx, g.id)
		switch {
		case errors.Is(err, store.ErrNotFound): // a deleted bot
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

// forget drops the group of a deleted bot when none of its programs runs.
func (s *Service) forget(g *group) {
	if s.usage(g).Processes > 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Since(g.used) > 2*every { // else the watch may not have seen its program yet
		delete(s.groups, g.id)
	}
}

// Run watches the limits until ctx ends.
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

// tickSlice looks at what the kernel did since the last time.
func (s *Service) tickSlice(ctx context.Context, g *group, l domain.BotLimits) {
	now := s.cg.counters(g.id)
	g.mu.Lock()
	was := g.seen
	g.seen = now
	g.mu.Unlock()
	if now.killed > was.killed {
		s.tell(ctx, g, reached{code: OverMemory, limit: *l.Memory, machineFull: now.oom <= was.oom})
	}
	if now.refused > was.refused {
		s.tell(ctx, g, reached{code: TooManyProcesses, limit: *l.Processes})
	}
}

// tell says once in a while what a limit did.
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

// Close ends what is left of the bots' programs. Without it a program that
// left the process group of its command would go on, and the next server
// would not know whose it is.
func (s *Service) Close() {
	s.w.kill()
	if s.cg != nil {
		s.cg.stop()
	}
}

// size writes bytes the way the apps do.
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
	// A container can have less than its machine.
	if b, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 && n < m.Memory {
			m.Memory = n
		}
	}
	return m
}

// words are the words of a file of the kernel.
type words []string

// wordsOf reads a file; one that is gone has no words.
func wordsOf(file string) words {
	b, _ := os.ReadFile(file)
	return strings.Fields(string(b))
}

// after reads the number after a name (0 = none).
func (w words) after(name string) int64 {
	if i := slices.Index(w, name); i >= 0 && i+1 < len(w) {
		n, _ := strconv.ParseInt(w[i+1], 10, 64)
		return n
	}
	return 0
}
