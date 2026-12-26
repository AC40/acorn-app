package botlimits

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"maps"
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

	"acorn/internal/domain"
)

// watch holds the limits without the help of the system: it adds up the
// programs of each bot every two seconds and stops the largest one when they
// take too much. A program that takes all memory within two seconds is faster
// than that. rlimits are no way out: they count for each process alone, and
// Node.js reserves far more address space than it uses.
type watch struct {
	dir string // <data>/run/limits, which no bot can write

	mu    sync.Mutex
	first map[string]string       // file of a command → start time of its process
	bots  map[string]map[int]proc // the programs seen last, by bot
	sizes map[string]Usage
}

// proc is one process. A number is used again after a while, so the start
// time belongs to it.
type proc struct {
	pid, parent, family int // family is the process group
	start               string
	memory              int64
	name                string
}

// programs are what runs for one bot.
type programs struct {
	roots []int  // its commands
	all   []proc // with what they started
}

func newWatch(dir string) *watch {
	_ = os.RemoveAll(dir) // of a server that ran before
	return &watch{dir: dir, first: map[string]string{}, bots: map[string]map[int]proc{}, sizes: map[string]Usage{}}
}

// underWatch notes the number of the process, which stays the same, and lets
// the server go first when the processor is busy or the memory is full.
const underWatch = `echo $$ >"$0"; [ ! -e /proc/self/oom_score_adj ] || echo 500 2>/dev/null >/proc/self/oom_score_adj; exec nice -n 5 "$@"`

func (w *watch) command(group, path string, args []string) (string, []string, error) {
	dir := filepath.Join(w.dir, group)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	return "/bin/sh", append([]string{"-c", underWatch, filepath.Join(dir, hex.EncodeToString(id[:])), path}, args...), nil
}

func (w *watch) usage(group string) Usage {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sizes[group]
}

// started reads which commands run for each bot, and forgets the ended ones.
func (w *watch) started(files []string, all map[int]proc, families map[int][]int) map[string][]int {
	out := map[string][]int{}
	for _, p := range files {
		b, _ := os.ReadFile(p)
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			continue // written in this moment
		}
		now, ok := all[pid]
		start, seen := w.first[p]
		if (!ok || seen && start != now.start) && len(families[pid]) == 0 {
			_ = os.Remove(p)
			delete(w.first, p)
			continue
		}
		if ok && !seen {
			w.first[p] = now.start
		}
		id := filepath.Base(filepath.Dir(p))
		out[id] = append(out[id], pid)
	}
	return out
}

// look finds the programs of each bot, and which process started which. It
// needs w.mu.
func (w *watch) look() (found map[string]programs, children map[int][]int) {
	files, _ := filepath.Glob(filepath.Join(w.dir, "*", "*"))
	if len(files) == 0 && len(w.bots) == 0 {
		return nil, nil // nothing runs
	}
	all := processes()
	if len(all) == 0 {
		return nil, nil
	}
	children, families := map[int][]int{}, map[int][]int{}
	for _, p := range all {
		children[p.parent] = append(children[p.parent], p.pid)
		families[p.family] = append(families[p.family], p.pid)
	}
	// What a command leaves behind goes to another parent, but keeps its
	// group. The group of the server itself does not count.
	delete(families, syscall.Getpgrp())
	roots := w.started(files, all, families)
	for id := range w.bots {
		if _, ok := roots[id]; !ok {
			roots[id] = nil // what its commands left behind still counts
		}
	}
	found = map[string]programs{}
	for id, pids := range roots {
		mine, done := map[int]proc{}, map[int]bool{}
		todo := slices.Clone(pids)
		// A program whose parent ended is still the bot's.
		for pid, p := range w.bots[id] {
			if now, ok := all[pid]; ok && now.start == p.start {
				todo = append(todo, pid)
			}
		}
		for len(todo) > 0 {
			pid := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if done[pid] {
				continue
			}
			done[pid] = true
			p, ok := all[pid]
			if ok {
				mine[pid] = p
				todo = append(todo, families[p.family]...)
			} else {
				todo = append(todo, families[pid]...) // a command that ended
			}
			todo = append(todo, children[pid]...)
		}
		if len(mine) == 0 {
			delete(w.bots, id)
			delete(w.sizes, id)
			continue
		}
		w.bots[id] = mine
		u := Usage{Processes: int64(len(mine))}
		for _, p := range mine {
			u.Memory += p.memory
		}
		w.sizes[id] = u
		found[id] = programs{roots: pids, all: slices.Collect(maps.Values(mine))}
	}
	return found, children
}

// check looks at all programs of the bots and stops what is too much. It
// returns which bots reached a limit.
func (w *watch) check(limits map[string]domain.BotLimits) map[string]reached {
	w.mu.Lock()
	defer w.mu.Unlock()
	found, children := w.look()
	out := map[string]reached{}
	for id, p := range found {
		l, ok := limits[id]
		if !ok {
			continue // the server forgot this bot, or has only just started its first command
		}
		u := w.sizes[id]
		switch {
		case *l.Processes > 0 && u.Processes > *l.Processes:
			end(spreading(p.all, p.roots, children))
			out[id] = reached{code: TooManyProcesses, limit: *l.Processes}
		case *l.Memory > 0 && u.Memory > *l.Memory:
			largest := slices.MaxFunc(p.all, func(a, b proc) int { return cmp.Compare(a.memory, b.memory) })
			end([]proc{largest})
			out[id] = reached{code: OverMemory, limit: *l.Memory, program: largest.name}
		}
	}
	return out
}

// end stops programs. Only all at once: what is left would start the rest
// again.
func end(victims []proc) {
	for _, sig := range []syscall.Signal{syscall.SIGSTOP, syscall.SIGKILL} {
		for _, p := range victims {
			_ = syscall.Kill(p.pid, sig)
		}
	}
}

// spreading finds the programs to stop when there are too many: the branch
// that holds most of them, else everything below the bot's commands.
func spreading(list []proc, roots []int, children map[int][]int) []proc {
	byPID := map[int]proc{}
	for _, p := range list {
		byPID[p.pid] = p
	}
	var below func(pid int) []proc
	below = func(pid int) []proc {
		var out []proc
		if p, ok := byPID[pid]; ok {
			out = append(out, p)
		}
		for _, c := range children[pid] {
			out = append(out, below(c)...)
		}
		return out
	}
	at := roots
	var best []proc
	for {
		next := -1
		for _, pid := range at {
			if b := below(pid); len(b)*2 > len(list) {
				next = pid
				if !slices.Contains(roots, pid) {
					best = b
				}
			}
		}
		if next < 0 {
			break
		}
		at = children[next]
	}
	if best != nil {
		return best
	}
	return slices.DeleteFunc(list, func(p proc) bool { return slices.Contains(roots, p.pid) })
}

// kill ends all programs of these bots, or of every bot.
func (w *watch) kill(groups ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for range 20 { // new ones can start meanwhile
		found, _ := w.look()
		n := 0
		for id, p := range found {
			if len(groups) == 0 || slices.Contains(groups, id) {
				end(p.all)
				n += len(p.all)
			}
		}
		if n == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// processes lists what runs on the machine.
func processes() map[int]proc {
	if goruntime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,ppid=,pgid=,rss=,lstart=,comm=")
		cmd.Env = []string{"LC_ALL=C"}
		out, _ := cmd.Output()
		return parsePS(string(out))
	}
	out := map[int]proc{}
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + d.Name() + "/stat")
		if err != nil {
			continue
		}
		// 12 (name) S parent …: the name can hold spaces and brackets.
		s := string(b)
		open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		f := strings.Fields(s[end+1:])
		if open < 0 || end < open || len(f) < 20 || f[0] == "Z" {
			continue
		}
		p := proc{pid: pid, name: s[open+1 : end], start: f[19]}
		p.parent, _ = strconv.Atoi(f[1])
		p.family, _ = strconv.Atoi(f[2])
		status := wordsOf("/proc/" + d.Name() + "/status")
		// Without the libraries and files that programs share.
		p.memory = (status.after("RssAnon:") + status.after("RssShmem:") + status.after("VmSwap:")) << 10
		out[pid] = p
	}
	return out
}

// parsePS reads "pid parent group kilobytes Thu Dec 25 10:11:12 2026 /path of it".
func parsePS(s string) map[int]proc {
	out := map[int]proc{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		p := proc{pid: pid, start: strings.Join(f[4:9], " "), name: filepath.Base(strings.Join(f[9:], " "))}
		p.parent, _ = strconv.Atoi(f[1])
		p.family, _ = strconv.Atoi(f[2])
		kb, _ := strconv.ParseInt(f[3], 10, 64)
		p.memory = kb << 10
		out[pid] = p
	}
	return out
}
