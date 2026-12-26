// Package doctor checks that a server has what it needs. "acorn doctor" and
// the app show the same checks; the running server adds some of its own.
package doctor

import (
	"context"
	"errors"
	"sync"
	"time"
)

// State is how a check went.
type State string

const (
	OK   State = "ok"
	Warn State = "warn" // Acorn works, but not all of it, or not for long
	Fail State = "fail"
)

// Page is a page of the app where the user mends something.
type Page string

const (
	PageBackups Page = "backups"
	PageCopies  Page = "copies" // backups in another place
	PageStorage Page = "storage"
	PageAgents  Page = "agents"
)

// Check is what one check found. It holds no secrets.
type Check struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   State  `json:"state"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	// One way to mend it: the server does it (CanFix; Run sets it), a page of
	// the app (Page), or a command for the server's shell (Command).
	CanFix  bool   `json:"canFix"`
	Page    Page   `json:"page,omitempty"`
	Command string `json:"command,omitempty"`

	fix func() error
}

// Probe makes one check.
type Probe struct {
	ID, Name string
	Run      func(ctx context.Context) Check
}

// timeout is how long one check may take. They run at the same time.
const timeout = 8 * time.Second

// Run makes all checks at once and returns them in their order.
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
				out[i] = Check{State: Warn, Message: "This check took too long.", Hint: "The machine may be very busy. Try again."}
			}
			out[i].ID, out[i].Name, out[i].CanFix = p.ID, p.Name, out[i].fix != nil
		})
	}
	wg.Wait()
	return out
}

// ErrCannotFix: this problem needs the user.
var ErrCannotFix = errors.New("the server cannot mend this by itself")

// Service is the doctor of a running server.
type Service struct{ Probes []Probe }

// Run makes all checks.
func (s *Service) Run(ctx context.Context) []Check { return Run(ctx, s.Probes) }

// Fix looks again and mends what this check finds.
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
