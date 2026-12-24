// Package meetings brings calls into Acorn: a bot joins them, or a device
// records them; then they are written down, and the bot writes notes.
package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/voice"
)

// Speech writes recordings down.
type Speech interface {
	Ready(ctx context.Context) bool
	Write(ctx context.Context, r voice.ScribeRequest) (voice.ScribeResult, error)
}

// Deps are what the service works with.
type Deps struct {
	Store   *store.Store
	Bus     events.Publisher
	Writer  *threads.Writer
	Speech  Speech
	DataDir string
	// Port is where this server listens; own containers reach it there.
	Port int
	// NoDocker: do not look for Docker (tests must not start containers).
	NoDocker bool
	Log      *slog.Logger

	// Notify puts news into the inbox.
	Notify func(ctx context.Context, botID, title, body string, itemID *string) error
	// Ask lets a bot write without tools (engine.AskBare).
	Ask func(ctx context.Context, botID, system, prompt, source string) (string, error)
	// Tell keeps a line for the bot's chat (engine.TellLater).
	Tell func(ctx context.Context, botID, text string)
	// Give puts a message of the user into the bot's chat.
	Give func(ctx context.Context, botID, text string) error
	// Calendar reads the dates of the user's devices until a time.
	Calendar func(ctx context.Context, until time.Time) (deviceID, deviceName string, list []appevents.Appointment, err error)
	// CalendarFor says whether a bot may use the calendar.
	CalendarFor func(ctx context.Context, botID string) bool
	Approvals   *approvals.Service
	// UserSaid returns the last words of the user in a turn (engine.TurnInfo).
	UserSaid func(ctx context.Context, call tools.Call) []string
	Turn     func(ctx context.Context, call tools.Call) string
	// Readers lists the bots that see what a call of a tool brings (the caller
	// first); nil: only the caller.
	Readers func(ctx context.Context, call tools.Call) ([]string, error)
}

// Service is the meetings feature.
type Service struct {
	Deps
	Now func() time.Time
	// Poll is how often a call is looked at.
	Poll time.Duration

	mu      sync.Mutex
	ctx     context.Context
	follow  map[string]*follower
	locks   map[string]*sync.Mutex
	pending map[string]*time.Timer // events that wait for their second
	lastPub map[string]time.Time
	wg      sync.WaitGroup

	setup    setupState
	upcoming upcomingState
	cardMu   sync.Mutex
	makeMu   sync.Mutex // one new meeting at a time
	scribe   chan struct{}
	leftMu   sync.Mutex   // the list of leftovers
	sending  sync.RWMutex // held while a bot is made; an update of the joiner waits for it
}

type follower struct {
	cancel context.CancelFunc
	kick   chan struct{}
}

// New returns the service. Run starts it.
func New(d Deps) *Service {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{Deps: d, Now: domain.Now, Poll: 2 * time.Second, follow: map[string]*follower{}, locks: map[string]*sync.Mutex{},
		pending: map[string]*time.Timer{}, lastPub: map[string]time.Time{}, scribe: make(chan struct{}, 4)}
}

// Dir is the folder of a meeting.
func (s *Service) Dir(id string) string { return filepath.Join(s.DataDir, "meetings", id) }

// Run goes on with everything that is open, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	s.loadSetup(ctx)
	open, err := s.Store.Meetings(ctx, store.MeetingFilter{Open: true})
	if err != nil {
		s.Log.Error("meetings: read the open ones", "err", err)
	}
	s.sweepFiles(ctx) // before anything writes a new one
	for _, r := range open {
		s.watch(r.ID)
	}
	s.resumeLeftovers(ctx)
	s.resumeNotes(ctx)
	s.runCalendar(ctx) // returns when ctx ends
	s.wg.Wait()
}

// on reports whether the user has meetings turned on.
func (s *Service) on(ctx context.Context) bool { return features.On(ctx, s.Store, features.Meetings) }

func errOff() error {
	e := &features.OffError{Feature: features.Meetings}
	return fault(409, "feature_off", e.Error(), e.Hint())
}

func (s *Service) runCtx() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx
}

// spawn runs fn beside the caller, for as long as the service runs.
func (s *Service) spawn(fn func(ctx context.Context)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.ctx.Err() != nil {
		return false
	}
	ctx := s.ctx
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn(ctx)
	}()
	return true
}

// --- faults ---

// Fault is an error with words for the user.
type Fault struct {
	Status  int
	Problem domain.Problem
	Details map[string]any
}

func (f *Fault) Error() string {
	if f.Problem.Hint == "" {
		return f.Problem.Message
	}
	return f.Problem.Message + " " + f.Problem.Hint
}

func fault(status int, code, msg, hint string) *Fault {
	return &Fault{Status: status, Problem: domain.Problem{Code: code, Message: msg, Hint: hint}}
}

func problem(code, msg, hint string, retry bool) *domain.Problem {
	return &domain.Problem{Code: code, Message: msg, Hint: hint, CanRetry: retry}
}

// problemOf puts an error into words for a part of a meeting.
func problemOf(err error, code, what string) *domain.Problem {
	var f *Fault
	if errors.As(err, &f) {
		p := f.Problem
		p.CanRetry = true
		return &p
	}
	var v *voice.Error
	if errors.As(err, &v) {
		return problem(v.Code, v.Message, v.Hint, true)
	}
	return problem(code, what, domain.Truncate(err.Error(), 300), true)
}

// --- changing a meeting ---

func (s *Service) lock(id string) func() {
	s.mu.Lock()
	l := s.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// errSame ends a change without writing.
var errSame = errors.New("nothing to change")

// change reads a meeting, lets fn change it, writes it, tells the apps and
// brings the card in the chat up to date.
func (s *Service) change(ctx context.Context, id string, fn func(r *store.MeetingRecord) error) (store.MeetingRecord, error) {
	ctx = context.WithoutCancel(ctx) // half a change is worse than a late one
	defer s.lock(id)()
	r, err := s.record(ctx, id)
	if err != nil {
		return r, err
	}
	was, wasWork, begun := domain.MustJSON(r.Meeting), domain.MustJSON(r.Work), r.StartedAt != nil
	if err := fn(&r); err != nil {
		if errors.Is(err, errSame) {
			return r, nil
		}
		return r, err
	}
	s.rest(&r)
	markMine(&r.Meeting)
	seen := string(was) != string(domain.MustJSON(r.Meeting))
	if !seen && string(wasWork) == string(domain.MustJSON(r.Work)) {
		return r, nil
	}
	if seen {
		r.UpdatedAt = s.Now()
	}
	if err := s.Store.SaveMeeting(ctx, r); err != nil {
		return r, err
	}
	if r.Deleted {
		return r, nil // nobody sees it now
	}
	if seen {
		s.publish(r.Meeting)
		s.card(ctx, &r)
	}
	if !begun && r.StartedAt != nil && r.State == domain.MeetingLive {
		s.tellBegun(ctx, r.Meeting)
	}
	return r, nil
}

// rest keeps the time of pauses out of the length.
func (s *Service) rest(r *store.MeetingRecord) {
	switch paused := r.State == domain.MeetingPaused; {
	case paused && r.Work.PausedAt == nil:
		now := s.Now()
		r.Work.PausedAt = &now
	case !paused && r.Work.PausedAt != nil:
		r.PausedMs += max(0, s.Now().Sub(*r.Work.PausedAt).Milliseconds())
		r.Work.PausedAt = nil
	default:
		return
	}
	if r.EndedAt == nil {
		s.count(r)
	}
}

// count brings the length of what goes on up to now, without the pauses.
func (s *Service) count(r *store.MeetingRecord) {
	if r.StartedAt == nil {
		return
	}
	end := s.Now()
	if r.Work.PausedAt != nil {
		end = *r.Work.PausedAt
	}
	r.DurationMs = max(0, end.Sub(*r.StartedAt).Milliseconds()-r.PausedMs)
}

// publish tells the apps, at most once a second for one meeting. The last
// state always goes out.
func (s *Service) publish(m domain.Meeting) {
	const gap = time.Second
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.pending[m.ID]; t != nil {
		return // it reads the newest state when its time comes
	}
	wait := gap - time.Since(s.lastPub[m.ID])
	if wait <= 0 {
		s.lastPub[m.ID] = time.Now()
		s.Bus.Publish(events.TypeMeetingUpdated, m.Listed())
		return
	}
	id := m.ID
	s.pending[id] = time.AfterFunc(wait, func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.lastPub[id] = time.Now()
		s.mu.Unlock()
		if r, err := s.Store.Meeting(context.Background(), id); err == nil {
			s.Bus.Publish(events.TypeMeetingUpdated, r.Listed())
		}
	})
}

// card keeps the card in the bot's chat. A recording gets one when it is
// over, a call when a bot is sent.
func (s *Service) card(ctx context.Context, r *store.MeetingRecord) {
	if s.Writer == nil {
		return
	}
	s.cardMu.Lock()
	defer s.cardMu.Unlock()
	d := domain.MeetingCardData{MeetingID: r.ID, Title: r.Title, Platform: r.Platform, Source: r.Source, State: r.State, Detail: r.Detail,
		StartedAt: r.StartedAt, JoinAt: r.JoinAt, DurationMs: r.DurationMs, PausedMs: r.PausedMs, Notes: r.Notes.State, Summary: r.Notes.Summary, Actions: len(r.Notes.Actions), Problem: r.Problem}
	if !domain.MeetingEnded(r.State) && r.State != domain.MeetingProcessing && r.State != domain.MeetingPaused {
		d.DurationMs = 0 // the app counts from startedAt
	}
	if r.CardItemID != "" {
		it, err := s.Store.Item(ctx, r.CardItemID)
		if err != nil {
			return // the chat was cleared, or the bot is gone
		}
		raw := domain.MustJSON(d)
		if string(raw) == string(it.Data) {
			return
		}
		it.Data = raw
		if err := s.Writer.Update(ctx, &it); err != nil {
			s.Log.Warn("meetings: card", "err", err)
		}
		return
	}
	if r.State == domain.MeetingScheduled || r.State == domain.MeetingCancelled || r.Source != domain.MeetingBot && !domain.MeetingEnded(r.State) {
		return
	}
	bot, err := s.Store.Bot(ctx, r.BotID)
	if err != nil {
		return
	}
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindMeeting, Author: threads.BotAuthor(bot), Status: domain.ItemDone, Data: domain.MustJSON(d)}
	if err := s.Writer.Create(ctx, &it); err != nil {
		s.Log.Warn("meetings: card", "err", err)
		return
	}
	r.CardItemID = it.ID
	if err := s.Store.SaveMeeting(ctx, *r); err != nil {
		s.Log.Warn("meetings: card", "err", err)
	}
}

// tellBegun lets the bot know that a call runs, so that it understands "what
// did I miss?". Titles are left out: other people write them.
func (s *Service) tellBegun(ctx context.Context, m domain.Meeting) {
	if s.Tell != nil {
		s.Tell(ctx, m.BotID, fmt.Sprintf("A call that you take notes of began at %s (meeting id %s). While it runs, meeting_read with id \"live\" gives you what was said so far.", s.Now().UTC().Format("15:04 UTC"), m.ID))
	}
}

// putSegments writes lines and tells the apps.
func (s *Service) putSegments(ctx context.Context, id string, segs []domain.MeetingSegment, replace bool) (store.SegmentChange, error) {
	c, err := s.Store.PutSegments(context.WithoutCancel(ctx), id, segs, replace)
	if err == nil && ctx.Value(deletedToo{}) == nil {
		s.tellSegments(id, c)
	}
	return c, err
}

func (s *Service) tellSegments(id string, c store.SegmentChange) {
	if len(c.Segments)+len(c.Removed) == 0 {
		return
	}
	s.Bus.Publish(events.TypeMeetingSegments, map[string]any{"meetingId": id, "segments": domain.NonNil(c.Segments), "removed": domain.NonNil(c.Removed), "rev": c.Rev})
}

// --- making and removing ---

func (s *Service) newRecord(botID, title, source string) store.MeetingRecord {
	now := s.Now()
	return store.MeetingRecord{Meeting: domain.Meeting{ID: domain.NewID(), BotID: botID, Title: domain.Truncate(strings.TrimSpace(title), 200), Source: source,
		Speakers: []domain.MeetingSpeaker{}, Transcript: domain.MeetingTranscript{State: domain.PartNone},
		Notes: domain.MeetingNotes{State: domain.PartNone, Actions: []domain.MeetingAction{}, Chapters: []domain.MeetingChapter{}}, CreatedAt: now, UpdatedAt: now}}
}

// create stores a new meeting, tells the apps and starts to follow it.
func (s *Service) create(ctx context.Context, r store.MeetingRecord) (store.MeetingRecord, error) {
	if err := s.Store.CreateMeeting(ctx, r); err != nil {
		return r, err
	}
	s.card(ctx, &r)
	s.publish(r.Meeting)
	s.watch(r.ID)
	return r, nil
}

// botFor returns the bot a meeting belongs to: the asked one, else the one
// of the settings, else the one the user talks to most.
func (s *Service) botFor(ctx context.Context, id string) (domain.Bot, error) {
	for _, id := range []string{id, s.Settings(ctx).BotID} {
		if id == "" {
			continue
		}
		b, err := s.Store.Bot(ctx, id)
		if err == nil {
			return b, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return b, err
		}
	}
	list, err := s.Store.Bots(ctx)
	if err != nil {
		return domain.Bot{}, err
	}
	if len(list) == 0 {
		return domain.Bot{}, fault(409, "no_bot", "There is no bot yet that could take the notes.", "Make a bot first.")
	}
	return list[0], nil
}

// Delete puts a meeting among the deleted things. A bot in the call leaves;
// what it recorded is still saved, so that the meeting can come back whole.
func (s *Service) Delete(ctx context.Context, id string) error {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return err
	}
	if r.Source == domain.MeetingBot && !domain.MeetingEnded(r.State) {
		if _, err := s.Leave(ctx, id); err != nil { // the list of leftovers goes on with it
			s.Log.Warn("meetings: leave before deleting", "err", err)
		}
	}
	s.unwatch(id)
	if r, err = s.bury(ctx, id); err != nil {
		return err
	}
	if r.Source == domain.MeetingBot && !r.Work.JoinerGone {
		s.clear(ctx, leftover{Joiner: r.Work.JoinerID, Meeting: id, Keep: r.StartedAt != nil && r.Audio == nil})
	}
	s.Bus.Publish(events.TypeMeetingDeleted, map[string]string{"id": id})
	s.Bus.Publish(events.TypeDeletedChanged, struct{}{})
	return nil
}

// bury ends a meeting where it is and marks it as deleted.
func (s *Service) bury(ctx context.Context, id string) (store.MeetingRecord, error) {
	ctx = context.WithoutCancel(ctx)
	defer s.lock(id)()
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r, err
	}
	if r.Source == domain.MeetingBot && !domain.MeetingEnded(r.State) {
		at := s.Now()
		if r.EndedAt == nil {
			r.EndedAt = &at
		}
		r.State, r.Detail = domain.MeetingCancelled, "Cancelled"
		if r.StartedAt != nil { // after "restore" it goes on from here
			r.State, r.Detail = domain.MeetingProcessing, "Saving the recording"
		}
		if err := s.Store.SaveMeeting(ctx, r); err != nil {
			return r, err
		}
		shown := r
		shown.State, shown.Detail = domain.MeetingCancelled, "Deleted"
		s.card(ctx, &shown)
	}
	return r, s.Store.DeleteMeeting(ctx, id, s.Now())
}

// Restored goes on with a meeting that came back from the deleted things.
func (s *Service) Restored(ctx context.Context, id string) {
	func() {
		defer s.lock(id)()
		if r, err := s.Store.Meeting(ctx, id); err == nil && r.CardItemID != "" {
			s.card(context.WithoutCancel(ctx), &r)
		}
	}()
	s.watch(id)
}

// Drop removes the files of a meeting that goes for good.
func (s *Service) Drop(id string) error {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return fmt.Errorf("%q is not the id of a meeting", id)
	}
	return os.RemoveAll(s.Dir(id))
}

// sweepFiles removes half-written files of steps that a stop interrupted.
// Folders without a meeting stay: they can come from a backup that was put
// back, and audio is never removed on a guess.
func (s *Service) sweepFiles(ctx context.Context) {
	tmp, _ := filepath.Glob(filepath.Join(s.DataDir, "meetings", "*", "*.part"))
	for _, p := range tmp {
		_ = os.Remove(p)
	}
	known, err := s.Store.MeetingIDs(ctx)
	if err != nil {
		return
	}
	dirs, _ := os.ReadDir(filepath.Join(s.DataDir, "meetings"))
	for _, d := range dirs {
		if d.IsDir() && !known[d.Name()] {
			s.Log.Warn("meetings: a folder with audio belongs to no meeting", "folder", s.Dir(d.Name()))
		}
	}
}

// --- following ---

// watch makes sure that a meeting is followed, and looks at it now.
func (s *Service) watch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.ctx.Err() != nil {
		return // Run picks it up
	}
	if f := s.follow[id]; f != nil {
		select {
		case f.kick <- struct{}{}:
		default:
		}
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	f := &follower{cancel: cancel, kick: make(chan struct{}, 1)}
	s.follow[id] = f
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		for {
			wait := s.safeStep(ctx, id)
			if wait <= 0 {
				// Something may have kicked while the last step ran.
				s.mu.Lock()
				select {
				case <-f.kick:
					s.mu.Unlock()
					continue
				default:
				}
				if s.follow[id] == f {
					delete(s.follow, id)
				}
				s.mu.Unlock()
				return
			}
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				s.mu.Lock()
				if s.follow[id] == f {
					delete(s.follow, id)
				}
				s.mu.Unlock()
				return
			case <-f.kick:
				t.Stop()
			case <-t.C:
			}
		}
	}()
}

func (s *Service) unwatch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.follow[id]; f != nil {
		f.cancel()
		delete(s.follow, id)
	}
}

func (s *Service) safeStep(ctx context.Context, id string) (wait time.Duration) {
	defer func() {
		if p := recover(); p != nil {
			s.Log.Error("meetings: a step broke", "meeting", id, "panic", fmt.Sprint(p))
			wait = 30 * time.Second
		}
	}()
	return s.step(ctx, id)
}

// step does what a meeting needs now and returns when to look again (0 =
// never).
func (s *Service) step(ctx context.Context, id string) time.Duration {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, store.ErrNotFound) {
			s.Log.Error("meetings: read", "meeting", id, "err", err)
			return 10 * time.Second
		}
		return 0
	}
	switch r.State {
	case domain.MeetingScheduled:
		return s.stepScheduled(ctx, r)
	case domain.MeetingJoining, domain.MeetingWaiting, domain.MeetingLive, domain.MeetingPaused:
		if r.Source != domain.MeetingBot {
			return 0 // the device reports
		}
		return s.stepCall(ctx, r)
	case domain.MeetingProcessing:
		if r.Source != domain.MeetingBot && r.Source != domain.MeetingCal && r.Audio == nil {
			return 0 // the device still sends the audio
		}
		return s.finish(ctx, r)
	}
	return 0
}

func decode[T any](raw string) (v T, ok bool) {
	if raw == "" {
		return v, false
	}
	return v, json.Unmarshal([]byte(raw), &v) == nil
}
