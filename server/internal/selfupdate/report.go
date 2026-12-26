package selfupdate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"acorn/internal/domain"
)

// State is where an update stands.
type State string

// States of an update.
const (
	Idle    State = "idle"
	Waiting State = "waiting" // for the bots to be done
	Running State = "running"
	Done    State = "done"
	Failed  State = "failed"
)

// Progress is how far an update is.
type Progress struct {
	State   State  `json:"state"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Step    string `json:"step,omitempty"`
	Message string `json:"message,omitempty"`
}

// reportFile is in the data folder: the server before the update, "acorn
// update" and the server after it all know it.
const reportFile = "update.json"

// Report is what happened with an update.
type Report struct {
	Progress
	Started time.Time `json:"started"`
	At      time.Time `json:"at"`
	// PID is the process of "acorn update".
	PID int `json:"pid,omitempty"`
	// WhenIdle: nobody was looking, so the user gets a note at the end.
	WhenIdle bool `json:"whenIdle,omitempty"`
	Told     bool `json:"told,omitempty"`
}

// ReportPath is where the report of a data folder lies.
func ReportPath(dataDir string) string { return filepath.Join(dataDir, reportFile) }

// ReadReport returns the last report; without one the state is idle.
func ReadReport(path string) Report {
	idle := Report{Progress: Progress{State: Idle}}
	r := idle
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &r) != nil || r.State == "" {
			return idle
		}
	}
	return r
}

// Write puts the report in place in one step: the server reads it all the time.
func (r Report) Write(path string) error {
	r.At = domain.Now()
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// brokeOff: it says "running", but nobody works on it any more.
func (r Report) brokeOff(now time.Time) bool {
	if r.State != Running {
		return false
	}
	if r.PID == 0 { // "acorn update" was started and did not get to work
		return now.Sub(r.At) > time.Minute
	}
	return syscall.Kill(r.PID, 0) == syscall.ESRCH || now.Sub(r.Started) > time.Hour
}

// Reporter is how "acorn update" tells the app what it does. Without a path
// it tells nobody.
type Reporter struct {
	Path string
	r    Report
}

// Begin takes over the report the server began. It is the first thing "acorn
// update" does: a report that nobody has taken over counts as broken off.
func (p *Reporter) Begin(from string) {
	if p.Path == "" {
		return
	}
	p.r = ReadReport(p.Path)
	p.r.State, p.r.From, p.r.PID, p.r.Message = Running, from, os.Getpid(), ""
	if p.r.Started.IsZero() {
		p.r.Started = domain.Now()
	}
	_ = p.r.Write(p.Path)
}

// Found says which version it installs.
func (p *Reporter) Found(to string) {
	if p.Path != "" {
		p.r.To = to
		_ = p.r.Write(p.Path)
	}
}

// Step says what happens now.
func (p *Reporter) Step(step string) {
	if p.Path != "" {
		p.r.Step = step
		_ = p.r.Write(p.Path)
	}
}

// End says how it ended.
func (p *Reporter) End(err error) {
	if p.Path == "" {
		return
	}
	p.r.State, p.r.Step, p.r.Message = Done, "", ""
	if err != nil {
		p.r.State, p.r.Message = Failed, err.Error()
	}
	_ = p.r.Write(p.Path)
}
