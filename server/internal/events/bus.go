package events

import (
	"encoding/json"
	"log/slog"
	"sync"

	"acorn/internal/domain"
)

const (
	TypeHello            = "hello"
	TypeResync           = "resync"
	TypePong             = "pong"
	TypeBotUpdated       = "bot.updated"
	TypeBotDeleted       = "bot.deleted"
	TypeBotStatus        = "bot.status"
	TypeBotContext       = "bot.context"
	TypeSideUpdated      = "side.updated"
	TypeBotCommands      = "bot.commands"
	TypeSkillsChanged    = "skills.changed"
	TypeItemCreated      = "item.created"
	TypeItemUpdated      = "item.updated"
	TypeItemDelta        = "item.delta"
	TypeTurnStarted      = "turn.started"
	TypeTurnCompleted    = "turn.completed"
	TypeApprovalRequest  = "approval.requested"
	TypeApprovalResolved = "approval.resolved"
	TypeApprovalReminder = "approval.reminder"
	TypeRoutineUpdated   = "routine.updated"
	TypeRoutineDeleted   = "routine.deleted"
	TypeRoutineRun       = "routine.run"
	TypeNotification     = "notification"
	TypeAgentUpdated     = "agent.updated"
	TypeFavoriteModels   = "favorite_models.updated"
	TypeLoginUpdated     = "login.updated"
	TypeConnection       = "connection.updated"
	TypeUsageLimits      = "usage.limits"
	TypePageUpdated      = "page.updated"
	TypePageDeleted      = "page.deleted"
	TypePageAction       = "page.action"
	TypeComputerRequest  = "computer.request"
	TypeComputerCancel   = "computer.cancel"
	TypeGroupUpdated     = "group.updated"
	TypeGroupDeleted     = "group.deleted"
	TypeGroupStatus      = "group.status"
	TypeTaskUpdated      = "task.updated"
	TypeMeetingUpdated   = "meeting.updated"
	TypeMeetingSegments  = "meeting.segments"
	TypeMeetingDeleted   = "meeting.deleted"
	TypeMeetingsSetup    = "meetings.setup"
	TypeMeetingsUpcoming = "meetings.upcoming"
	TypeTaskDeleted      = "task.deleted"

	TypeChatList            = "chat_list.updated"
	TypeNotificationUpdated = "notification.updated"
	TypeNotificationDeleted = "notification.deleted"
	TypeDeletedChanged      = "deleted.changed"

	TypeBackups    = "backups.changed"
	TypeServerDisk = "server.disk"

	TypeFeatures = "features.updated"

	TypeMemoryChanged = "memory.changed"
)

type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	Seq  int64           `json:"seq,omitempty"`
}

type Publisher interface {
	Publish(typ string, data any)
}

type Bus struct {
	mu     sync.Mutex
	bootID string
	seq    int64
	ring   []Event
	oldest int
	count  int
	subs   map[*Sub]struct{}
}

type Sub struct {
	C   chan Event
	bus *Bus
}

func NewBus(size int) *Bus {
	if size <= 0 {
		size = 4096
	}
	return &Bus{bootID: domain.NewID(), ring: make([]Event, size), subs: map[*Sub]struct{}{}}
}

func (b *Bus) BootID() string { return b.bootID }

func (b *Bus) Seq() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

func (b *Bus) Publish(typ string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		slog.Error("event not sent: it cannot be encoded", "type", typ, "error", err)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	ev := Event{Type: typ, Data: raw, Seq: b.seq}
	idx := (b.oldest + b.count) % len(b.ring)
	b.ring[idx] = ev
	if b.count < len(b.ring) {
		b.count++
	} else {
		b.oldest = (b.oldest + 1) % len(b.ring)
	}
	for s := range b.subs {
		select {
		case s.C <- ev:
		default:
			delete(b.subs, s)
			close(s.C)
		}
	}
}

func (b *Bus) Subscribe(since int64, buffer int) (sub *Sub, missed []Event, latest int64, resumed bool) {
	if buffer <= 0 {
		buffer = 1024
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	sub = &Sub{C: make(chan Event, buffer), bus: b}
	b.subs[sub] = struct{}{}
	fromEarlierBoot := since > b.seq
	resumed = !fromEarlierBoot
	if since > 0 && since < b.seq {
		oldestSeq := b.seq - int64(b.count) + 1
		if since+1 < oldestSeq {
			resumed = false
		} else {
			for i := 0; i < b.count; i++ {
				ev := b.ring[(b.oldest+i)%len(b.ring)]
				if ev.Seq > since {
					missed = append(missed, ev)
				}
			}
		}
	}
	return sub, missed, b.seq, resumed
}

func (s *Sub) Close() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if _, live := s.bus.subs[s]; live {
		delete(s.bus.subs, s)
		close(s.C)
	}
}
