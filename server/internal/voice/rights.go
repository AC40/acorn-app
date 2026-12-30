package voice

import (
	"context"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

func (s *Service) spoken(ctx context.Context, sess *Session, r domain.ApprovalRequest) approvals.Spoken {
	sp := s.d.Approvals.Speak(ctx, r)
	if r.Kind == approvals.KindQuestion {
		return sp
	}
	need, may := domain.RightsApprove, "This device may only chat"
	if approvals.Lasts(r) {
		need, may = domain.RightsAll, "This device may not do that"
	}
	if d, err := s.d.Store.Device(ctx, sess.DeviceID); sp.ByVoice() && (err != nil || !d.Rights.Cover(need)) {
		sp.Screen = may + ", so answer on another one."
	}
	if sess.inexact && sp.ByVoice() {
		sp.Screen = "The voice of this call may not read it word for word, so please check it yourself."
	}
	return sp
}
