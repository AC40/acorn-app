package voice

import (
	"context"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// spoken puts a request into words for this call. A device that only chats
// decides nothing, aloud no more than by a tap. The rights are read each time,
// because they can change while the call runs.
func (s *Service) spoken(ctx context.Context, sess *Session, r domain.ApprovalRequest) approvals.Spoken {
	sp := approvals.Speak(r)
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
