package channels

import (
	"context"
	"encoding/json"

	"acorn/internal/domain"
	"acorn/internal/events"
)

const followBuffer = 4096

func (s *Service) follow(sub *events.Sub, last int64) {
	for {
		select {
		case <-s.accepting.Done():
			sub.Close()
			return
		case ev, ok := <-sub.C:
			if ok {
				s.handleEvent(ev)
				last = ev.Seq
				continue
			}
		}
		var missed []events.Event
		var now int64
		var all bool
		sub, missed, now, all = s.Bus.Subscribe(last, followBuffer)
		s.Log.Warn("channels: event stream dropped; following again", "missed", len(missed), "all", all)
		if !all {
			last = now
			s.forgetTurns()
			s.sweepApprovalCards()
		}
		for _, ev := range missed {
			s.handleEvent(ev)
			last = ev.Seq
		}
	}
}

type turnEvent struct {
	ThreadID    string             `json:"threadId"`
	BotID       string             `json:"botId"`
	TurnID      string             `json:"turnId"`
	Trigger     domain.TurnTrigger `json:"trigger"`
	Status      domain.TurnStatus  `json:"status"`
	InputItemID string             `json:"inputItemId"`
	ForUser     *bool              `json:"forUser"`
}

func (s *Service) handleEvent(ev events.Event) {
	defer func() {
		if v := recover(); v != nil {
			s.Log.Error("channels: event handler panicked", "type", ev.Type, "panic", v)
		}
	}()
	switch ev.Type {
	case events.TypeTurnStarted:
		var t turnEvent
		if json.Unmarshal(ev.Data, &t) == nil {
			s.turnStarted(t)
		}
	case events.TypeTurnCompleted:
		var t turnEvent
		if json.Unmarshal(ev.Data, &t) == nil {
			s.turnCompleted(t)
		}
	case events.TypeApprovalRequest:
		var r domain.ApprovalRequest
		if json.Unmarshal(ev.Data, &r) == nil {
			s.inOrder(r.ID, func(ctx context.Context) {
				ar, err := s.Store.ApprovalRequest(ctx, r.ID)
				if err != nil {
					s.Log.Warn("channels: approval card not sent", "approval", r.ID, "err", err)
					return
				}
				s.approvalRequested(ctx, ar)
			})
		}
	case events.TypeApprovalResolved:
		var r domain.ApprovalRequest
		if json.Unmarshal(ev.Data, &r) == nil {
			s.inOrder(r.ID, func(ctx context.Context) {
				if ar, err := s.Store.ApprovalRequest(ctx, r.ID); err == nil {
					r = ar
				}
				s.finishCards(ctx, r)
			})
		}
	case events.TypeNotification:
		var n domain.Notification
		if json.Unmarshal(ev.Data, &n) == nil {
			s.notification(n)
		}
	case events.TypeBotDeleted, events.TypeBotUpdated:
		var d struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			s.botChanged(d.ID, ev.Type == events.TypeBotDeleted)
		}
	}
}

func (s *Service) botChanged(botID string, deleted bool) {
	for _, r := range s.all() {
		if r.BotID != botID {
			continue
		}
		s.mu.Lock()
		runs := s.runners[r.ID] != nil
		s.mu.Unlock()
		if runs == deleted {
			s.restart(r.ID)
		}
	}
}
