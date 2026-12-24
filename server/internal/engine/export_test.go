package engine

import "time"

// SetFreeAfter shortens the time after which another session answers. Call it
// before the first message.
func (e *Engine) SetFreeAfter(d time.Duration) { e.cfg.FreeAfter = d }
