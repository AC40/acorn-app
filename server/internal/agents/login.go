package agents

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// loginSpec is the command a login flow runs in a PTY.
type loginSpec struct {
	Command string
	Args    []string
	Env     []string
	Dir     string
	// Check reports whether sign-in has completed (e.g. a credentials file
	// appeared). Used for flows whose program does not exit by itself.
	Check func() bool
}

// loginTimeout ends a flow that nobody completes.
const loginTimeout = 15 * time.Minute

// loginProc runs one flow.
type loginProc struct {
	mu       sync.Mutex
	flow     domain.LoginFlow
	spec     loginSpec
	cmd      *exec.Cmd
	ptmx     *os.File
	raw      []byte
	notify   func(domain.LoginFlow)
	lastSent time.Time
	pending  bool          // emit held an update back
	readDone chan struct{} // all output is read
	exited   chan struct{} // the program has ended, and everybody has heard of it
	onDone   func(domain.LoginFlow)

	// checkEvery is the time between two looks at spec.Check, and grace what
	// the program gets to end by itself after it said yes.
	checkEvery, grace time.Duration
}

// logins are the sign-in flows, at most one at work per agent.
type logins struct {
	notify func(domain.LoginFlow)

	starting sync.Mutex // held by start, so that two of one agent do not overlap
	mu       sync.Mutex
	flows    map[string]*loginProc
}

// start ends the agent's running flow and starts another one.
func (l *logins) start(agentID string, spec loginSpec, onDone func(domain.LoginFlow)) (*loginProc, error) {
	l.starting.Lock()
	defer l.starting.Unlock()
	for _, p := range l.all() {
		if p.snapshot().AgentID == agentID {
			p.finish(domain.LoginCancelled, "Replaced by a new sign-in.")
		}
	}
	p := newLogin(agentID, spec, l.notify, onDone)
	if err := p.start(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	maps.DeleteFunc(l.flows, func(_ string, p *loginProc) bool {
		f := p.snapshot()
		return f.Done() && time.Since(f.StartedAt) > time.Hour
	})
	l.flows[p.flow.ID] = p
	return p, nil
}

func (l *logins) all() []*loginProc {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Collect(maps.Values(l.flows))
}

func (l *logins) get(id string) (*loginProc, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.flows[id]
	if p == nil {
		return nil, &runtime.Problem{Code: "login_not_found", Message: "This sign-in does not exist or has expired.", Status: 404}
	}
	return p, nil
}

// close ends all flows and waits for them.
func (l *logins) close() {
	for _, p := range l.all() {
		p.finish(domain.LoginCancelled, "Server is stopping.")
		<-p.exited
	}
}

const maxRaw = 256 << 10

func newLogin(agentID string, spec loginSpec, notify, onDone func(domain.LoginFlow)) *loginProc {
	cmd := exec.Command(spec.Command, spec.Args...)
	cmd.Env = append(append([]string(nil), spec.Env...), "TERM=xterm-256color", "COLUMNS=1000", "LINES=50")
	cmd.Dir = spec.Dir
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return &loginProc{
		flow:       domain.LoginFlow{ID: "lf_" + hex.EncodeToString(b), AgentID: agentID, State: domain.LoginStarting, StartedAt: time.Now().UTC()},
		spec:       spec,
		cmd:        cmd,
		notify:     notify,
		onDone:     onDone,
		readDone:   make(chan struct{}),
		exited:     make(chan struct{}),
		checkEvery: 2 * time.Second,
		grace:      3 * time.Second,
	}
}

func (p *loginProc) start() error {
	// Wide terminal so long URLs do not wrap.
	ptmx, err := pty.StartWithSize(p.cmd, &pty.Winsize{Cols: 1000, Rows: 50})
	if err != nil {
		return fmt.Errorf("could not start %s: %w", p.spec.Command, err)
	}
	p.ptmx = ptmx
	go p.readLoop()
	go p.waitLoop()
	go p.watch()
	return nil
}

func (p *loginProc) snapshot() domain.LoginFlow {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.flow
}

func (p *loginProc) readLoop() {
	defer close(p.readDone)
	buf := make([]byte, 32<<10)
	for {
		n, err := p.ptmx.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			// Answer terminal queries that TUIs wait on.
			if bytes.Contains(chunk, []byte("\x1b[6n")) {
				_, _ = p.ptmx.Write([]byte("\x1b[1;1R"))
			}
			if bytes.Contains(chunk, []byte("\x1b[c")) || bytes.Contains(chunk, []byte("\x1b[0c")) {
				_, _ = p.ptmx.Write([]byte("\x1b[?1;2c"))
			}
			p.mu.Lock()
			p.raw = append(p.raw, chunk...)
			if len(p.raw) > maxRaw {
				p.raw = append([]byte(nil), p.raw[len(p.raw)-maxRaw:]...)
			}
			p.parseLocked()
			p.mu.Unlock()
			p.emit(false)
		}
		if err != nil {
			return
		}
	}
}

func (p *loginProc) waitLoop() {
	err := p.cmd.Wait()
	select {
	case <-p.readDone:
	case <-time.After(time.Second): // a program it left behind keeps the terminal open
	}
	p.mu.Lock()
	if !p.flow.Done() {
		if err == nil || (p.spec.Check != nil && p.spec.Check()) {
			p.flow.State = domain.LoginSucceeded
			p.flow.Message = strp("Signed in.")
		} else {
			p.flow.State = domain.LoginFailed
			msg := "The sign-in program ended: " + err.Error()
			if tail := lastLines(p.flow.Output, 3); tail != "" {
				msg += ". " + tail
			}
			p.flow.Message = strp(msg)
		}
		p.flow.NeedsInput = false
	}
	p.mu.Unlock()
	_ = p.ptmx.Close()
	p.emit(true)
	if p.onDone != nil {
		p.onDone(p.snapshot())
	}
	close(p.exited)
}

// watch polls the completion check and the timeout.
func (p *loginProc) watch() {
	deadline := time.NewTimer(loginTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(p.checkEvery)
	defer tick.Stop()
	for {
		select {
		case <-p.exited:
			return
		case <-deadline.C:
			p.finish(domain.LoginFailed, "Sign-in timed out. Start it again.")
			return
		case <-tick.C:
			p.flush()
			if p.spec.Check != nil && p.spec.Check() {
				st := p.snapshot().State
				if st == domain.LoginWaitingUser || st == domain.LoginVerifying {
					// Give the program a moment to finish on its own.
					select {
					case <-p.exited:
						return
					case <-time.After(p.grace):
					}
					p.finish(domain.LoginSucceeded, "Signed in.")
					return
				}
			}
		}
	}
}

// finish ends the flow with a state and stops the program.
func (p *loginProc) finish(state, msg string) {
	p.mu.Lock()
	if p.flow.Done() {
		p.mu.Unlock()
		return
	}
	p.flow.State = state
	p.flow.Message = strp(msg)
	p.flow.NeedsInput = false
	p.mu.Unlock()
	p.kill()
}

func (p *loginProc) kill() {
	if p.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
	}
}

// input writes one line to the terminal.
func (p *loginProc) input(text string) error {
	p.mu.Lock()
	if p.flow.Done() {
		p.mu.Unlock()
		return &runtime.Problem{Code: "login_ended", Message: "This sign-in has already ended."}
	}
	p.flow.State = domain.LoginVerifying
	p.flow.NeedsInput = false
	p.flow.Message = strp("Checking the code…")
	p.mu.Unlock()
	text = strings.TrimRight(text, "\r\n")
	if _, err := p.ptmx.Write([]byte(text)); err != nil {
		return err
	}
	// Separate Enter so TUIs that treat a burst as paste still submit.
	time.Sleep(150 * time.Millisecond)
	_, err := p.ptmx.Write([]byte("\r"))
	p.emit(true)
	return err
}

func (p *loginProc) emit(force bool) {
	if p.notify == nil {
		return
	}
	p.mu.Lock()
	if !force && time.Since(p.lastSent) < 250*time.Millisecond {
		p.pending = true
		p.mu.Unlock()
		return
	}
	p.pending = false
	p.lastSent = time.Now()
	f := p.flow
	p.mu.Unlock()
	p.notify(f)
}

// flush sends the update that emit held back.
func (p *loginProc) flush() {
	p.mu.Lock()
	pending := p.pending
	p.mu.Unlock()
	if pending {
		p.emit(true)
	}
}

var (
	urlRe        = regexp.MustCompile(`https?://[^\s"'<>\x60]+`)
	deviceCodeRe = regexp.MustCompile(`\b([A-Z0-9]{4,5}-[A-Z0-9]{4,5})\b`)
	codeLineRe   = regexp.MustCompile(`(?i:one-time code|user code|device code|enter (?:the |this )?code)[^A-Za-z0-9]{1,10}([A-Z0-9][A-Z0-9-]{3,11})\b`)
	inputRe      = regexp.MustCompile(`(?i)(paste|enter|input)[^\n]{0,40}(code|token|key)|code here|authorization code`)
)

// parseLocked updates URL, code and input state from the output.
func (p *loginProc) parseLocked() {
	text := acp.StripANSI(string(p.raw))
	out := text
	if len(out) > 4096 {
		out = out[len(out)-4096:]
	}
	p.flow.Output = out
	if u := pickURL(text); u != "" && (p.flow.URL == nil || *p.flow.URL != u) {
		p.flow.URL = strp(u)
	}
	if c := pickCode(text); c != "" {
		p.flow.UserCode = strp(c)
	}
	if p.flow.State == domain.LoginStarting && p.flow.URL != nil {
		p.flow.State = domain.LoginWaitingUser
		if p.flow.UserCode != nil {
			p.flow.Message = strp("Open the link and enter the code " + *p.flow.UserCode + ".")
		} else {
			p.flow.Message = strp("Open the link and sign in.")
		}
	}
	if p.flow.State == domain.LoginWaitingUser && p.flow.UserCode != nil && p.flow.NeedsInput {
		// "Enter this one-time code" came in before the code itself and read
		// like a prompt: the code goes into the browser, not in here.
		p.flow.NeedsInput, p.flow.InputPrompt = false, nil
		p.flow.Message = strp("Open the link and enter the code " + *p.flow.UserCode + ".")
	}
	if p.flow.State == domain.LoginWaitingUser && p.flow.UserCode == nil {
		// Look for an input prompt after the URL.
		after := text
		if p.flow.URL != nil {
			if i := strings.LastIndex(text, *p.flow.URL); i >= 0 {
				after = text[i:]
			}
		}
		if loc := inputRe.FindStringIndex(after); loc != nil {
			line := lineAround(after, loc[0])
			p.flow.NeedsInput = true
			p.flow.InputPrompt = strp(line)
			p.flow.Message = strp("Open the link, sign in, then paste the code shown on the page.")
		}
	}
}

func pickURL(text string) string {
	var best string
	for _, u := range urlRe.FindAllString(text, -1) {
		u = strings.TrimRight(u, ".,);]'\"")
		low := strings.ToLower(u)
		if strings.Contains(low, "localhost") || strings.Contains(low, "127.0.0.1") {
			continue
		}
		if best == "" {
			best = u
		}
		for _, k := range []string{"oauth", "authorize", "login", "device", "auth", "signin", "sign-in"} {
			if strings.Contains(low, k) {
				return u
			}
		}
	}
	return best
}

func pickCode(text string) string {
	if m := codeLineRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	// Only accept bare XXXX-XXXX codes that are not part of a URL.
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "://") {
			continue
		}
		if m := deviceCodeRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return ""
}

func lineAround(s string, i int) string {
	start := strings.LastIndex(s[:i], "\n") + 1
	end := strings.Index(s[i:], "\n")
	if end < 0 {
		end = len(s)
	} else {
		end += i
	}
	return strings.TrimSpace(s[start:end])
}

func lastLines(s string, n int) string {
	var keep []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if strings.TrimSpace(l) != "" {
			keep = append(keep, strings.TrimSpace(l))
		}
	}
	if len(keep) > n {
		keep = keep[len(keep)-n:]
	}
	return strings.Join(keep, " ")
}

func strp(s string) *string { return &s }
