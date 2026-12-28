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

type Speech interface {
	Ready(ctx context.Context) bool
	Write(ctx context.Context, r voice.ScribeRequest) (voice.ScribeResult, error)
}

type Engine interface {
	AskBare(ctx context.Context, botID, system, prompt string, source runtime.UseSource) (string, error)
	TellLater(ctx context.Context, botID, text string)
	TurnOf(ctx context.Context, call tools.Call) string
	TurnInfo(ctx context.Context, botID, turnID, threadID string) approvals.TurnInfo
	Readers(ctx context.Context, call tools.Call) ([]string, error)
}

type Deps struct {
	Store    *store.Store
	Bus      events.Publisher
	Writer   *threads.Writer
	Speech   Speech
	DataDir  string
	Port     int
	NoDocker bool
	Log      *slog.Logger
	Engine   Engine

	Notify      func(ctx context.Context, botID, title, body string, itemID *string) error
	Give        func(ctx context.Context, botID, text string) error
	Calendar    func(ctx context.Context, until time.Time) (deviceID, deviceName string, list []appevents.Appointment, err error)
	CalendarFor func(ctx context.Context, botID string) bool
	Accounts    func(ctx context.Context) ([]apple.Account, error)
	OfAccount   func(ctx context.Context, accountID string, until time.Time) ([]appevents.Appointment, error)
	Approvals   approvals.Checker
}

type Service struct {
	Deps
	Now  func() time.Time
	Poll time.Duration

	mu     sync.Mutex
	ctx    context.Context
	follow map[string]*follower
	locks  map[string]*idLock
	quiet  map[string]bool
	wg     sync.WaitGroup

	setup    setupState
	upcoming upcomingState
	cardMu   sync.Mutex
	makeMu   sync.Mutex
	scribe   chan struct{}
	leftMu   sync.Mutex
	sending  sync.RWMutex

	installStack func(context.Context, *stack.Docker, stack.Options, stack.Progress) (stack.Connection, error)
}

type follower struct {
	cancel context.CancelFunc
	kick   chan struct{}
	since  time.Time
}

type idLock struct {
	sync.Mutex
	users int
}

func New(d Deps) *Service {
	deps.Check("meetings", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{Deps: d, Now: domain.Now, Poll: 2 * time.Second, follow: map[string]*follower{}, locks: map[string]*idLock{},
		quiet: map[string]bool{}, installStack: stack.Install, scribe: make(chan struct{}, 4)}
}

func (s *Service) Dir(id string) string { return filepath.Join(s.DataDir, "meetings", id) }

func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	s.loadSetup(ctx)
	open, err := s.Store.Meetings(ctx, store.MeetingFilter{Phase: store.OpenMeetings})
	if err != nil {
		s.Log.Error("meetings: read the open ones", "err", err)
	}
	s.removePartialDownloads()
	s.reportOrphanFolders(ctx)
	for _, r := range open {
		s.watch(r.ID)
	}
	s.resumeLeftovers(ctx)
	s.resumeNotes(ctx)
	s.runCalendar(ctx)
	s.wg.Wait()
}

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

func problemOf(err error, code, what string) *domain.Problem {
	var e *httpx.Error
	if errors.As(err, &e) {
		return problem(e.Code, e.Message, e.Hint, true)
	}
	return problem(code, what, domain.Truncate(err.Error(), 300), true)
}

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

var errSame = errors.New("nothing to change")

func (s *Service) change(ctx context.Context, id string, fn func(r *store.MeetingRecord) error) (store.MeetingRecord, error) {
	return s.changeAny(ctx, id, func(r *store.MeetingRecord) error {
		if r.Deleted {
			return store.ErrNotFound
		}
		return fn(r)
	})
}

func (s *Service) changeAny(ctx context.Context, id string, fn func(r *store.MeetingRecord) error) (store.MeetingRecord, error) {
	ctx = context.WithoutCancel(ctx)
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
		return r, nil
	}
	if seen {
		s.publish(r.Meeting)
		s.card(ctx, &r)
	}
	if !begun && r.StartedAt != nil && r.State == domain.MeetingLive {
		s.tellBegun(ctx, r.BotID, r.ID)
	}
	return r, nil
}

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

func (s *Service) insist(ctx context.Context, id string, fn func(r *store.MeetingRecord) error) (store.MeetingRecord, error) {
	return s.again(ctx, func() (store.MeetingRecord, error) { return s.change(ctx, id, fn) })
}

func (s *Service) soon() time.Duration { return min(10*time.Second, 100*s.Poll) }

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

func (s *Service) card(ctx context.Context, r *store.MeetingRecord) {
	s.cardMu.Lock()
	defer s.cardMu.Unlock()
	d := domain.MeetingCardData{MeetingID: r.ID, Title: r.Title, Platform: r.Platform, Source: r.Source, State: r.State, Detail: r.Detail,
		StartedAt: r.StartedAt, JoinAt: r.JoinAt, DurationMs: r.DurationMs, PausedMs: r.PausedMs, Notes: r.Notes.State, Summary: r.Notes.Summary, Actions: len(r.Notes.Actions), Problem: r.Problem}
	if !domain.MeetingEnded(r.State) && r.State != domain.MeetingProcessing && r.State != domain.MeetingPaused {
		d.DurationMs = 0
	}
	if r.CardItemID != "" {
		it, err := s.Store.Item(ctx, r.CardItemID)
		if err != nil {
			return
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

func (s *Service) tellBegun(ctx context.Context, botID, meetingID string) {
	s.Engine.TellLater(ctx, botID, fmt.Sprintf("A call that you take notes of began at %s (meeting id %s). While it runs, meeting_read with id \"live\" gives you what was said so far.", s.Now().UTC().Format("15:04 UTC"), meetingID))
}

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
	if !r.Deleted {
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

func (s *Service) newRecord(botID, title, source string) store.MeetingRecord {
	now := s.Now()
	return store.MeetingRecord{Meeting: domain.Meeting{ID: domain.NewID(), BotID: botID, Title: domain.Truncate(strings.TrimSpace(title), 200), Source: source,
		Speakers: []domain.MeetingSpeaker{}, Transcript: domain.MeetingTranscript{State: domain.PartNone},
		Notes: domain.MeetingNotes{State: domain.PartNone, Actions: []domain.MeetingAction{}, Chapters: []domain.MeetingChapter{}}, CreatedAt: now, UpdatedAt: now}}
}

func (s *Service) create(ctx context.Context, r store.MeetingRecord) (store.MeetingRecord, error) {
	if err := s.Store.CreateMeeting(ctx, r); err != nil {
		return r, err
	}
	s.card(ctx, &r)
	s.publish(r.Meeting)
	s.watch(r.ID)
	return r, nil
}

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

func (s *Service) knownBot(ctx context.Context, id string) error {
	_, err := s.Store.Bot(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return httpx.Err(404, "bot_not_found", "This bot does not exist.", "It may have been deleted. Choose another one.")
	}
	return err
}

func (s *Service) Delete(ctx context.Context, id string) error {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return err
	}
	if r.Source == domain.MeetingBot && !domain.MeetingEnded(r.State) {
		if _, err := s.Leave(ctx, id); err != nil {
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
		if r.StartedAt != nil {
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

func (s *Service) Restored(ctx context.Context, id string) {
	func() {
		defer s.lock(id)()
		if r, err := s.Store.Meeting(ctx, id); err == nil && r.CardItemID != "" {
			s.card(context.WithoutCancel(ctx), &r)
		}
	}()
	s.watch(id)
}

func (s *Service) Drop(id string) error {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return fmt.Errorf("%q is not the id of a meeting", id)
	}
	defer s.setup.forgetStorage()
	return os.RemoveAll(s.Dir(id))
}

func (s *Service) removePartialDownloads() {
	tmp, _ := filepath.Glob(filepath.Join(s.DataDir, "meetings", "*", "*.part*"))
	for _, p := range tmp {
		_ = os.Remove(p)
	}
}

func (s *Service) reportOrphanFolders(ctx context.Context) {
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

func (s *Service) watch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.ctx.Err() != nil {
		return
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
			return 0
		}
		return s.stepCall(ctx, r, f)
	case domain.MeetingProcessing:
		if r.Source != domain.MeetingBot && r.Source != domain.MeetingCal && r.Audio == nil {
			return 0
		}
		return s.finish(ctx, r, f)
	}
	return 0
}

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
