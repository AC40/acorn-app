package connections

import (
	"context"
	"time"

	"acorn/internal/gateway"
)

func (c *Service) SignIn(ctx context.Context, in gateway.SignInRequest) (bool, string) {
	return c.signIns.ask(ctx, in)
}

func (c *Service) SignedIn(connID string) { c.signIns.signedIn(connID) }

func (c *Service) WaitForSignIn(d time.Duration) { c.signIns.wait = d }

func (c *Service) Waiting() int {
	c.signIns.mu.Lock()
	defer c.signIns.mu.Unlock()
	n := 0
	for _, l := range c.signIns.waiting {
		n += len(l)
	}
	return n
}
