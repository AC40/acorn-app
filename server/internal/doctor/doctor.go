package doctor

import (
	"context"
	"errors"
	"sync"
	"time"
)

type State string

const (
	OK   State = "ok"
	Warn State = "warn"
	Fail State = "fail"
)

type Page string

const (
	PageBackups Page = "backups"
	PageCopies  Page = "copies"
	PageStorage Page = "storage"
	PageAgents  Page = "agents"
)

type Check struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   State  `json:"state"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	CanFix  bool   `json:"canFix"`
	Page    Page   `json:"page,omitempty"`
	Command string `json:"command,omitempty"`

	fix func() error
}

type Probe struct {
	ID, Name string
	Run      func(ctx context.Context) Check
}

const timeout = 8 * time.Second

func Run(ctx context.Context, probes []Probe) []Check {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out := make([]Check, len(probes))
	var wg sync.WaitGroup
	for i, p := range probes {
		wg.Go(func() {
			done := make(chan Check, 1)
			go func() { done <- p.Run(ctx) }()
			select {
			case out[i] = <-done:
			case <-ctx.Done():
				out[i] = Check{State: Warn, Message: "Check timed out.", Hint: "Server may be busy. Try again."}
			}
			out[i].ID, out[i].Name, out[i].CanFix = p.ID, p.Name, out[i].fix != nil
		})
	}
	wg.Wait()
	return out
}

var ErrCannotFix = errors.New("the server cannot mend this by itself")

type Service struct{ Probes []Probe }

func (s *Service) Run(ctx context.Context) []Check { return Run(ctx, s.Probes) }

func (s *Service) Fix(ctx context.Context, id string) error {
	for _, p := range s.Probes {
		if p.ID != id {
			continue
		}
		if c := p.Run(ctx); c.State == OK {
			return nil
		} else if c.fix != nil {
			return c.fix()
		}
		break
	}
	return ErrCannotFix
}
