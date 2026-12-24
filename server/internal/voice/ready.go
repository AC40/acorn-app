package voice

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

// waitWorker returns true once the worker behind the health page at url can
// take calls. LiveKit offers a call only to workers that are registered when
// the call begins: a call that comes too early (just after a start) would
// stay silent for good.
func waitWorker(ctx context.Context, url string, limit time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return false
		}
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// WaitWorker waits until calls can be taken.
func (s *Supervisor) WaitWorker(ctx context.Context) bool {
	return waitWorker(ctx, "http://127.0.0.1:"+strconv.Itoa(s.lkPorts.http+3)+"/", 15*time.Second)
}
