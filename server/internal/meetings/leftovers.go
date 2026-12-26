package meetings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"acorn/internal/domain"
	"acorn/internal/meetings/attendee"
	"acorn/internal/store"
)

// A leftover is a bot at the joiner that no open meeting follows any more: of
// a call that was cancelled, deleted, or is saved here. It must leave, and
// its data there must go. The list is stored and worked on until the joiner
// confirms, so neither a restart nor a joiner that is away leaves a bot in a
// call.
type leftover struct {
	Joiner string `json:"joiner,omitempty"` // the bot, "" while only its key is known
	Key    string `json:"key,omitempty"`    // an answer to "make a bot" may have been lost
	// Meeting is where it belongs. With Keep it was deleted before its
	// recording was here: that comes first, because deleted things can be
	// brought back.
	Meeting string    `json:"meeting"`
	Keep    bool      `json:"keep,omitempty"`
	At      time.Time `json:"at"`
}

const keyLeftovers = "meetings_leftovers"

// lostFor is how long a bot that nobody answered for is looked for.
const lostFor = 2 * time.Minute

func leftoversOf(ctx context.Context, st *store.Store) ([]leftover, error) {
	return load[[]leftover](ctx, st.Setting, keyLeftovers)
}

func (s *Service) changeLeftovers(ctx context.Context, fn func([]leftover) []leftover) {
	ctx = context.WithoutCancel(ctx)
	s.leftMu.Lock()
	defer s.leftMu.Unlock()
	list, err := leftoversOf(ctx, s.Store)
	if err == nil {
		err = s.Store.SetSetting(ctx, keyLeftovers, string(domain.MustJSON(domain.NonNil(fn(list)))))
	}
	if err != nil {
		s.Log.Error("meetings: change what is left at the joiner", "err", err)
	}
}

// forgetLeftovers is for the end of a joiner: the next one does not know them.
func (s *Service) forgetLeftovers(ctx context.Context) error {
	s.leftMu.Lock()
	defer s.leftMu.Unlock()
	return s.Store.SetSetting(ctx, keyLeftovers, "")
}

func (l leftover) same(o leftover) bool {
	return l.Joiner != "" && l.Joiner == o.Joiner || l.Joiner == "" && o.Joiner == "" && l.Key == o.Key
}

// clear takes a bot away from the joiner, now or as soon as that is possible.
func (s *Service) clear(ctx context.Context, l leftover) {
	if l.Joiner == "" && l.Key == "" {
		return
	}
	l.At = s.Now()
	known := false
	s.changeLeftovers(ctx, func(list []leftover) []leftover {
		if known = slices.ContainsFunc(list, l.same); known {
			return list
		}
		return append(list, l)
	})
	if !known {
		s.spawn(func(ctx context.Context) { s.workOff(ctx, l) })
	}
}

func (s *Service) resumeLeftovers(ctx context.Context) {
	list, err := leftoversOf(ctx, s.Store)
	if err != nil {
		s.Log.Error("meetings: read what is left at the joiner", "err", err)
	}
	for _, l := range list {
		s.spawn(func(ctx context.Context) { s.workOff(ctx, l) })
	}
}

func (s *Service) workOff(ctx context.Context, l leftover) {
	for wait := s.Poll; ; wait = min(wait*2, time.Minute) {
		if s.now(func() bool { return s.clearStep(ctx, &l) }) {
			s.changeLeftovers(ctx, func(list []leftover) []leftover { return slices.DeleteFunc(list, l.same) })
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if list, err := leftoversOf(ctx, s.Store); err == nil && !slices.ContainsFunc(list, l.same) {
			return // the joiner was removed
		}
	}
}

// now runs a step; one that breaks is not done.
func (s *Service) now(step func() bool) (done bool) {
	defer func() {
		if p := recover(); p != nil {
			s.Log.Error("meetings: clearing up broke", "panic", fmt.Sprint(p))
			done = false
		}
	}()
	return step()
}

func (s *Service) clearStep(ctx context.Context, l *leftover) (done bool) {
	j := s.joiner()
	if j == nil {
		return false
	}
	if l.Joiner == "" {
		b, err := j.client.ByKey(ctx, l.Key)
		if err != nil {
			return false
		}
		if b.ID == "" {
			return s.Now().Sub(l.At) > lostFor
		}
		s.changeLeftovers(ctx, func(list []leftover) []leftover {
			for i := range list {
				if list[i].same(*l) {
					list[i].Joiner = b.ID
				}
			}
			return list
		})
		l.Joiner = b.ID
	}
	b, err := j.client.Bot(ctx, l.Joiner)
	switch {
	case attendee.StatusOf(err) == 404 || err == nil && b.State == attendee.DataDeleted:
		s.gone(ctx, *l)
		return true
	case err != nil:
		return false
	case !b.Over():
		if b.State == attendee.Leaving || b.State == attendee.PostProcessing {
			return false
		}
		if j.own && (b.State == attendee.Joining || b.State == attendee.Ready) {
			if ok, _ := j.client.Cancel(ctx, l.Joiner); ok {
				return false
			}
		}
		if err := j.client.Leave(ctx, l.Joiner); err != nil && ctx.Err() == nil {
			s.Log.Info("meetings: a bot that should leave", "err", err)
		}
		return false
	}
	if l.Keep {
		if err := s.keepRecording(ctx, *l, j); err != nil {
			if ctx.Err() == nil {
				s.Log.Warn("meetings: the recording of a deleted meeting", "meeting", l.Meeting, "err", err)
			}
			return false
		}
	}
	if err := j.client.DeleteData(ctx, l.Joiner); err != nil && attendee.StatusOf(err) != 404 {
		if ctx.Err() == nil {
			s.Log.Warn("meetings: delete at the joiner", "err", err)
		}
		return false
	}
	s.gone(ctx, *l)
	return true
}

// keepRecording saves what a deleted meeting still had at the joiner.
func (s *Service) keepRecording(ctx context.Context, l leftover, j *joiner) error {
	r, err := s.Store.AnyMeeting(ctx, l.Meeting)
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted for good meanwhile
	}
	if err != nil || r.Audio != nil {
		return err
	}
	if r.Work.JoinerID == "" { // a second try began under a new bot
		return nil
	}
	if err := s.fetch(ctx, r, j); err != nil && !errors.Is(err, attendee.ErrNoRecording) && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	s.lastLines(ctx, r, j)
	return nil
}

// gone notes that the joiner holds nothing of a meeting any more.
func (s *Service) gone(ctx context.Context, l leftover) {
	_, _ = s.again(ctx, func() (store.MeetingRecord, error) {
		return s.changeAny(ctx, l.Meeting, func(r *store.MeetingRecord) error {
			if r.Work.JoinerID != l.Joiner {
				return errSame
			}
			r.Work.JoinerGone = true
			return nil
		})
	})
}

// InUse says what an end of the joiner would destroy: how many bots are on
// their way, in a call or still saving, and how many recordings are only
// there because fetching them failed.
func InUse(ctx context.Context, st *store.Store) (calls, unsaved int, err error) {
	open, err := st.Meetings(ctx, store.MeetingFilter{Phase: store.OpenMeetings})
	if err != nil {
		return 0, 0, err
	}
	for _, r := range open {
		if r.Source == domain.MeetingBot && r.Work.JoinerID != "" {
			calls++
		}
	}
	left, err := leftoversOf(ctx, st)
	if err != nil {
		return 0, 0, err
	}
	for _, l := range left {
		if l.Keep {
			calls++
		}
	}
	failed, err := st.Meetings(ctx, store.MeetingFilter{State: domain.MeetingFailed})
	if err != nil {
		return 0, 0, err
	}
	for _, r := range failed {
		if r.Source == domain.MeetingBot && r.StartedAt != nil && r.Audio == nil && r.Work.JoinerID != "" && !r.Work.JoinerGone {
			unsaved++
		}
	}
	return calls, unsaved, nil
}
