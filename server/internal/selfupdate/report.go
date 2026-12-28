package selfupdate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"acorn/internal/domain"
)

type State string

const (
	Idle    State = "idle"
	Waiting State = "waiting"
	Running State = "running"
	Done    State = "done"
	Failed  State = "failed"
)

type Progress struct {
	State   State  `json:"state"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Step    string `json:"step,omitempty"`
	Message string `json:"message,omitempty"`
}

const reportFile = "update.json"

type Report struct {
	Progress
	Started  time.Time `json:"started"`
	At       time.Time `json:"at"`
	PID      int       `json:"pid,omitempty"`
	WhenIdle bool      `json:"whenIdle,omitempty"`
	Told     bool      `json:"told,omitempty"`
}

func ReportPath(dataDir string) string { return filepath.Join(dataDir, reportFile) }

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

func (r Report) brokeOff(now time.Time) bool {
	if r.State != Running {
		return false
	}
	if r.PID == 0 {
		return now.Sub(r.At) > time.Minute
	}
	return syscall.Kill(r.PID, 0) == syscall.ESRCH || now.Sub(r.Started) > time.Hour
}

type Reporter struct {
	Path string
	r    Report
}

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

func (p *Reporter) Found(to string) {
	if p.Path != "" {
		p.r.To = to
		_ = p.r.Write(p.Path)
	}
}

func (p *Reporter) Step(step string) {
	if p.Path != "" {
		p.r.Step = step
		_ = p.r.Write(p.Path)
	}
}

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
