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
	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/httpx"
	"acorn/internal/meetings/stack"
	"acorn/internal/runtime"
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

// Engine is what the service needs of the engine.
type Engine interface {
	// AskBare lets a bot write without tools.
	AskBare(ctx context.Context, botID, system, prompt string, source runtime.UseSource) (string, error)
	// TellLater keeps a line for the bot's chat.
	TellLater(ctx context.Context, botID, text string)
	// TurnOf names the turn of a tool call, and TurnInfo describes it.
	TurnOf(ctx context.Context, call tools.Call) string
	TurnInfo(ctx context.Context, botID, turnID, threadID string) approvals.TurnInfo
	// Readers lists the bots that see what a call of a tool brings (the caller
	// first).
	Readers(ctx context.Context, call tools.Call) ([]string, error)
}

// Deps are what the service works with. Log has a default.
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
	Engine   Engine

	// Notify puts news into the inbox.
	Notify func(ctx context.Context, botID, title, body string, itemID *string) error
	// Give puts a message of the user into the bot's chat.
	Give func(ctx context.Context, botID, text string) error
	// Calendar reads the dates of the user's devices until a time.
	Calendar func(ctx context.Context, until time.Time) (deviceID, deviceName string, list []appevents.Appointment, err error)
	// CalendarFor says whether a bot may use the calendar.
	CalendarFor func(ctx context.Context, botID string) bool
	// Accounts lists the calendar accounts, OfAccount reads the dates of one.
	Accounts  func(ctx context.Context) ([]apple.Account, error)
	OfAccount func(ctx context.Context, accountID string, until time.Time) ([]appevents.Appointment, error)
	Approvals approvals.Checker
}

// Service is the meetings feature.
type Service struct {
	Deps
	Now func() time.Time
	// Poll is how often a call is looked at.
	Poll time.Duration

	mu     sync.Mutex
	ctx    context.Context
	follow map[string]*follower
	locks  map[string]*idLock
	// quiet holds the meetings that the apps heard of a moment ago; true:
	// something new waits to be told.
	quiet map[string]bool
	wg    sync.WaitGroup

	setup    setupState
	upcoming upcomingState
	cardMu   sync.Mutex
	makeMu   sync.Mutex // one new meeting at a time
	scribe   chan struct{}
	leftMu   sync.Mutex   // the list of leftovers
	sending  sync.RWMutex // held while a bot is made; an update of the joiner waits for it

	installStack func(context.Context, *stack.Docker, stack.Options, stack.Progress) (stack.Connection, error)
}

type follower struct {
	cancel context.CancelFunc
	kick   chan struct{}
	// since is the time from which on lines of the call are asked for. Only
	// the follower itself uses it.
	since time.Time
}

type idLock struct {
	sync.Mutex
	users int
}

// New returns the service. Run starts it.
func New(d Deps) *Service {
	deps.Check("meetings", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{Deps: d, Now: domain.Now, Poll: 2 * time.Second, follow: map[string]*follower{}, locks: map[string]*idLock{},
		quiet: map[string]bool{}, installStack: stack.Install, scribe: make(chan struct{}, 4)}
}

// Dir is the folder of a meeting.
func (s *Service) Dir(id string) string { return filepath.Join(s.DataDir, "meetings", id) }

// Run goes on with everything that is open, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	s.loadSetup(ctx)
	open, err := s.Store.Meetings(ctx, store.MeetingFilter{Phase: store.OpenMeetings})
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
	return httpx.Err(409, "feature_off", e.Error(), e.Hint())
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

// --- errors ---

// full is an error as one text, with what to do about it.
func full(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) && e.Hint != "" {
		return e.Message + " " + e.Hint
	}
	return err.Error()
}

func problem(code, msg, hint string, retry bool) *domain.Problem {
	return &domain.Problem{Code: code, Message: msg, Hint: hint, CanRetry: retry}
}

// problemOf puts an error into words for a part of a meeting.
func problemOf(err error, code, what string) *domain.Problem {
	var e *httpx.Error
	if errors.As(err, &e) {
		return problem(e.Code, e.Message, e.Hint, true)
	}
	return problem(code, what, domain.Truncate(err.Error(), 300), true)
}

// --- changing a meeting ---

func (s *Service) lock(id string) (unlock func()) {
	s.mu.Lock()
	l := s.locks[id]
	if l == nil {
		l = &idLock{}
		s.locks[id] = l
	}
	l.users++
	s.mu.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		s.mu.Lock()
		defer s.mu.Unlock()
		if l.users--; l.users == 0 {
			delete(s.locks, id)
		}
	}
}

// errSame ends a change without writing.
var errSame = errors.New("nothing to change")

// change reads a meeting, lets fn change it, writes it, tells the apps and
// brings the card in the chat up to date.
func (s *Service) change(ctx context.Context, id string, fn func(r *store.MeetingRecord) error) (store.MeetingRecord, error) {
	return s.changeAny(ctx, id, func(r *store.MeetingRecord) error {
		if r.Deleted {
			return store.ErrNotFound
		}
		return fn(r)
	})
}

// changeAny is change for meetings among the deleted things too: what a bot
// recorded is still saved there, because they can come back.
func (s *Service) changeAny(ctx context.Context, id string, fn func(r *store.MeetingRecord) error) (store.MeetingRecord, error) {
	ctx = context.WithoutCancel(ctx) // half a change is worse than a late one
	defer s.lock(id)()
	r, err := s.Store.AnyMeeting(ctx, id)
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

// again repeats a write whose result nobody would make a second time, until it
// works: a full disk must not end a call or lose its notes. It gives up when
// the meeting is gone or ctx ends.
func (s *Service) again(ctx context.Context, write func() (store.MeetingRecord, error)) (store.MeetingRecord, error) {
	for {
		r, err := write()
		if err == nil || errors.Is(err, store.ErrNotFound) || ctx.Err() != nil {
			return r, err
		}
		s.Log.Error("meetings: write", "err", err)
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-time.After(s.soon()):
		}
	}
}

// insist is change that goes on until it works (see again).
func (s *Service) insist(ctx context.Context, id string, fn func(r *store.MeetingRecord) error) (store.MeetingRecord, error) {
	return s.again(ctx, func() (store.MeetingRecord, error) { return s.change(ctx, id, fn) })
}

// soon is the wait after something failed.
func (s *Service) soon() time.Duration { return min(10*time.Second, 100*s.Poll) }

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
	s.mu.Lock()
	_, wait := s.quiet[m.ID]
	s.quiet[m.ID] = wait
	s.mu.Unlock()
	if wait {
		return
	}
	s.Bus.Publish(events.TypeMeetingUpdated, m.Listed())
	if !s.spawn(func(ctx context.Context) { s.publishRest(ctx, m.ID) }) {
		s.mu.Lock()
		delete(s.quiet, m.ID)
		s.mu.Unlock()
	}
}

// publishRest tells once a second what came meanwhile, until nothing does.
func (s *Service) publishRest(ctx context.Context, id string) {
	for {
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
		s.mu.Lock()
		more := s.quiet[id]
		s.quiet[id] = false
		last := !more || ctx.Err() != nil
		if last {
			delete(s.quiet, id)
		}
		s.mu.Unlock()
		if more {
			if r, err := s.Store.Meeting(context.WithoutCancel(ctx), id); err == nil {
				s.Bus.Publish(events.TypeMeetingUpdated, r.Listed())
			}
		}
		if last {
			return
		}
	}
}

// card keeps the card in the bot's chat. A recording gets one when it is
// over, a call when a bot is sent.
func (s *Service) card(ctx context.Context, r *store.MeetingRecord) {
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
	s.Engine.TellLater(ctx, m.BotID, fmt.Sprintf("A call that you take notes of began at %s (meeting id %s). While it runs, meeting_read with id \"live\" gives you what was said so far.", s.Now().UTC().Format("15:04 UTC"), m.ID))
}

// writeLines changes a meeting together with the lines that fn returns, and
// tells the apps. With replace, all other lines go away. It works on deleted
// meetings too.
func (s *Service) writeLines(ctx context.Context, id string, replace bool, fn func(r *store.MeetingRecord) ([]domain.MeetingSegment, error)) (store.MeetingRecord, error) {
	var c store.SegmentChange
	r, err := s.changeAny(ctx, id, func(r *store.MeetingRecord) error {
		segs, err := fn(r)
		if err != nil || len(segs) == 0 && !replace {
			return err
		}
		if c, err = s.Store.PutSegments(context.WithoutCancel(ctx), id, segs, replace); err != nil {
			return err
		}
		r.Transcript.Segments = c.Count
		return nil
	})
	if !r.Deleted { // also after an error: the lines may be written, and only the meeting not
		s.tellSegments(id, c)
	}
	return r, err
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
		return domain.Bot{}, errNoBot
	}
	return list[0], nil
}

var errNoBot = httpx.Err(409, "no_bot", "There is no bot yet that could take the notes.", "Make a bot first.")

// knownBot makes sure that a bot which the user chose is there.
func (s *Service) knownBot(ctx context.Context, id string) error {
	_, err := s.Store.Bot(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return httpx.Err(404, "bot_not_found", "This bot does not exist.", "It may have been deleted. Choose another one.")
	}
	return err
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
	defer s.setup.forgetStorage()
	return os.RemoveAll(s.Dir(id))
}

// sweepFiles removes half-written files of steps that a stop interrupted.
// Folders without a meeting stay: they can come from a backup that was put
// back, and audio is never removed on a guess.
func (s *Service) sweepFiles(ctx context.Context) {
	tmp, _ := filepath.Glob(filepath.Join(s.DataDir, "meetings", "*", "*.part*"))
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
			if wait := s.safeStep(ctx, id, f); wait > 0 {
				select {
				case <-ctx.Done():
				case <-f.kick:
					continue
				case <-time.After(wait):
					continue
				}
			}
			if s.stopped(ctx, id, f) {
				return
			}
		}
	}()
}

// stopped takes a follower off the list, unless something kicked it while its
// last step ran.
func (s *Service) stopped(ctx context.Context, id string, f *follower) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() == nil {
		select {
		case <-f.kick:
			return false
		default:
		}
	}
	if s.follow[id] == f {
		delete(s.follow, id)
	}
	return true
}

func (s *Service) unwatch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.follow[id]; f != nil {
		f.cancel()
		delete(s.follow, id)
	}
}

func (s *Service) safeStep(ctx context.Context, id string, f *follower) (wait time.Duration) {
	defer func() {
		if p := recover(); p != nil {
			s.Log.Error("meetings: a step broke", "meeting", id, "panic", fmt.Sprint(p))
			wait = 30 * time.Second
		}
	}()
	return s.step(ctx, id, f)
}

// step does what a meeting needs now and returns when to look again (0 =
// never).
func (s *Service) step(ctx context.Context, id string, f *follower) time.Duration {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, store.ErrNotFound) {
			s.Log.Error("meetings: read", "meeting", id, "err", err)
			return s.soon()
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
		return s.stepCall(ctx, r, f)
	case domain.MeetingProcessing:
		if r.Source != domain.MeetingBot && r.Source != domain.MeetingCal && r.Audio == nil {
			return 0 // the device still sends the audio
		}
		return s.finish(ctx, r, f)
	}
	return 0
}

// load reads a value from the settings of the store (read is Setting or
// OpenSetting). What was never stored is the zero value, without an error.
func load[T any](ctx context.Context, read func(ctx context.Context, key string) (string, error), key string) (v T, err error) {
	raw, err := read(ctx, key)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &v)
	}
	if err != nil {
		return v, fmt.Errorf("the setting %s: %w", key, err)
	}
	return v, nil
}
