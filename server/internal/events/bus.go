// Package events is the server's event bus (with a global sequence number
// clients use to resume) and the WebSocket hub that fans events out.
package events

import (
	"encoding/json"
	"sync"

	"acorn/internal/domain"
)

// Event types sent to clients.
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
	TypeRoutineUpdated   = "routine.updated"
	TypeRoutineDeleted   = "routine.deleted"
	TypeChiefUpdated     = "chief.updated"
	TypeRoutineRun       = "routine.run"
	TypeNotification     = "notification"
	TypeAgentUpdated     = "agent.updated"
	TypeFavoriteModels   = "favorite_models.updated"
	TypeLoginUpdated     = "login.updated"
	TypeConnection       = "connection.updated"
	TypeUsageLimits      = "usage.limits"
	TypePageUpdated      = "page.updated"
	TypePageDeleted      = "page.deleted"
	TypePageData         = "page.data"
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

	// The arrangement of the bot list, changed notes, and Settings › Deleted.
	TypeChatList            = "chat_list.updated"
	TypeNotificationUpdated = "notification.updated"
	TypeNotificationDeleted = "notification.deleted"
	TypeDeletedChanged      = "deleted.changed"

	// Backups (read GET /api/backups again) and the room on the server's disk.
	TypeBackups    = "backups.changed"
	TypeServerDisk = "server.disk"

	// Which features are turned off (internal/features).
	TypeFeatures = "features.updated"
)

// Event is one message to clients. Data is encoded once at publish time so
// later changes to the source value cannot leak into it.
type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	Seq  int64           `json:"seq,omitempty"`
}

// Publisher is what most packages need from the bus.
type Publisher interface {
	Publish(typ string, data any) Event
}

// Bus assigns sequence numbers, keeps a replay buffer, and fans events out
// to subscribers. A subscriber that falls behind is dropped; its client
// reconnects and resumes from the buffer.
type Bus struct {
	mu     sync.Mutex
	bootID string
	seq    int64
	ring   []Event
	start  int // index of the oldest event in ring
	n      int // events in ring
	subs   map[*Sub]struct{}
}

// Sub is one subscription.
type Sub struct {
	C       chan Event
	bus     *Bus
	dropped bool
}

// NewBus returns a bus that keeps the last size events for resume.
func NewBus(size int) *Bus {
	if size <= 0 {
		size = 4096
	}
	return &Bus{bootID: domain.NewID(), ring: make([]Event, size), subs: map[*Sub]struct{}{}}
}

// BootID changes on every server start; clients compare it to know whether
// their last seq still means anything.
func (b *Bus) BootID() string { return b.bootID }

// Seq returns the last assigned sequence number.
func (b *Bus) Seq() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// Publish sends an event to every subscriber.
func (b *Bus) Publish(typ string, data any) Event {
	raw, err := json.Marshal(data)
	if err != nil {
		raw = []byte("null")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	ev := Event{Type: typ, Data: raw, Seq: b.seq}
	idx := (b.start + b.n) % len(b.ring)
	b.ring[idx] = ev
	if b.n < len(b.ring) {
		b.n++
	} else {
		b.start = (b.start + 1) % len(b.ring)
	}
	for s := range b.subs {
		select {
		case s.C <- ev:
		default:
			s.dropped = true
			delete(b.subs, s)
			close(s.C)
		}
	}
	return ev
}

// Subscribe registers a subscriber. With since > 0 it also returns the
// events after since; ok is false when they are not all in the buffer (the
// client must reload its state). The current seq is returned for hello.
func (b *Bus) Subscribe(since int64, buffer int) (sub *Sub, replay []Event, current int64, ok bool) {
	if buffer <= 0 {
		buffer = 1024
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	sub = &Sub{C: make(chan Event, buffer), bus: b}
	b.subs[sub] = struct{}{}
	ok = true
	if since > 0 && since < b.seq {
		oldest := b.seq - int64(b.n) + 1
		if since+1 < oldest {
			ok = false
		} else {
			for i := 0; i < b.n; i++ {
				ev := b.ring[(b.start+i)%len(b.ring)]
				if ev.Seq > since {
					replay = append(replay, ev)
				}
			}
		}
	} else if since > b.seq {
		ok = false // seq from an earlier boot
	}
	return sub, replay, b.seq, ok
}

// Close ends the subscription.
func (s *Sub) Close() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if _, live := s.bus.subs[s]; live {
		delete(s.bus.subs, s)
		close(s.C)
	}
}

// Dropped reports whether the bus dropped the subscriber for being slow.
func (s *Sub) Dropped() bool {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	return s.dropped
}
