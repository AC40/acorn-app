package voice

import (
	"context"
	"errors"

	"acorn/internal/httpx"
	"acorn/internal/usage"
)

// Used takes what a call used since it began (see usage.RecordCall).
func (s *Service) Used(ctx context.Context, id string, uses []usage.CallUse) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	for i := range uses {
		uses[i].Own = uses[i].Kind == usage.Hears && sess.ownHears || uses[i].Kind == usage.Speaks && sess.ownSpeaks
	}
	sess.mu.Unlock()
	name := ""
	if b, err := s.d.Store.Bot(ctx, sess.BotID); err == nil {
		name = b.Name
	}
	return s.d.Usage.RecordCall(ctx, usage.Call{ID: sess.ID, BotID: sess.BotID, BotName: name, Started: sess.Started}, uses)
}

// noNewCall says why a spending limit lets no call start. A call that runs
// goes on.
func noNewCall(err error) error {
	var over *usage.OverLimit
	if !errors.As(err, &over) {
		return err
	}
	return httpx.Err(409, over.UserCode(), over.UserMessage(), "A call costs money, too. "+over.UserHint())
}
