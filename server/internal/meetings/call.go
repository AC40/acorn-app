package meetings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/meetings/attendee"
	"acorn/internal/store"
)

// earlyBy is how long before the start a bot is sent: it needs some seconds
// to start its browser.
const earlyBy = 60 * time.Second

// JoinRequest asks for a bot in a call.
type JoinRequest struct {
	URL     string     `json:"url"`
	BotID   string     `json:"botId"`
	Title   string     `json:"title"`
	JoinAt  *time.Time `json:"joinAt"`
	EventID string     `json:"eventId"`

	eventEnd *time.Time
	people   []string
}

// Join sends a bot to a call, now or later. made is false when one is on its
// way there already.
func (s *Service) Join(ctx context.Context, req JoinRequest) (m domain.Meeting, made bool, err error) {
	l, ok := FindLink(req.URL)
	if !ok {
		if l, ok = ParseLink(req.URL); !ok {
			return m, false, fault(400, "not_a_meeting_link", "This is not a link to a call that a bot can join.", "Use a link from Google Meet, Microsoft Teams, Zoom or Webex.")
		}
	}
	if err := s.canJoin(ctx, l.Platform); err != nil {
		return m, false, err
	}
	bot, err := s.botFor(ctx, req.BotID)
	if err != nil {
		return m, false, err
	}
	s.makeMu.Lock()
	defer s.makeMu.Unlock()
	open, err := s.Store.Meetings(ctx, store.MeetingFilter{Open: true})
	if err != nil {
		return m, false, err
	}
	later := req.JoinAt != nil && req.JoinAt.After(s.Now().Add(earlyBy))
	for _, r := range open {
		if r.Source != domain.MeetingBot || r.URL != l.URL && (req.EventID == "" || r.EventID != req.EventID) {
			continue
		}
		if r.State != domain.MeetingScheduled {
			if later && r.EventID != req.EventID {
				continue // the next date of a call that repeats under one link
			}
			return r.Meeting, false, nil
		}
		sameEvent := req.EventID != "" && r.EventID == req.EventID
		if later && !sameEvent && r.JoinAt != nil && !r.JoinAt.Equal(*req.JoinAt) {
			continue
		}
		// Planned already: a "now" brings it forward.
		out, err := s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
			r.JoinAt = req.JoinAt
			if !later {
				r.State, r.JoinAt, r.Detail = domain.MeetingJoining, nil, "Starting"
			}
			if req.BotID != "" {
				r.BotID = bot.ID
			}
			return nil
		})
		s.watch(r.ID)
		return out.Meeting, false, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = PlatformName(l.Platform) + " call"
	}
	r := s.newRecord(bot.ID, title, domain.MeetingBot)
	r.Platform, r.URL, r.EventID = l.Platform, l.URL, req.EventID
	r.Work.EventEnd, r.Work.People = req.eventEnd, req.people
	r.State, r.Detail = domain.MeetingJoining, "Starting"
	if later {
		at := req.JoinAt.UTC()
		r.State, r.JoinAt, r.Detail = domain.MeetingScheduled, &at, "Planned"
	}
	r, err = s.create(ctx, r)
	return r.Meeting, err == nil, err
}

// canJoin says why a bot cannot join calls of a platform now.
func (s *Service) canJoin(ctx context.Context, platform string) error {
	switch {
	case !s.on(ctx):
		return errOff()
	case platform == domain.PlatformCal:
		return fault(409, "cal_link", "A bot cannot join Cal.com Video.", "Record the call with Acorn on your Mac, or connect Cal.com in Settings › Meetings to get its recordings.")
	case !joinable(platform):
		return fault(409, "cannot_join", "A bot cannot join this kind of call.", "Record it with Acorn on your Mac.")
	}
	j := s.joiner()
	if j == nil {
		return fault(409, "joiner_not_set_up", "Joining calls is not set up yet.", "Open Settings › Meetings and set it up.")
	}
	if platform == domain.PlatformZoom && j.own && !s.setup.zoomReady() {
		return fault(409, "needs_zoom_keys", "Zoom lets a bot in only with keys of your own Zoom app.", "Add them in Settings › Meetings. It takes about five minutes.")
	}
	return nil
}

func (s *Service) stepScheduled(ctx context.Context, r store.MeetingRecord) time.Duration {
	if r.JoinAt == nil {
		return 0
	}
	now := s.Now()
	if d := r.JoinAt.Add(-earlyBy).Sub(now); d > 0 {
		return min(d, 10*time.Minute) // the clock of a computer that slept jumps
	}
	// The server was off, or slept: a call that is long over is not joined.
	end := r.JoinAt.Add(30 * time.Minute)
	if r.Work.EventEnd != nil {
		end = r.Work.EventEnd.Add(-2 * time.Minute)
	}
	_, err := s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
		if r.State != domain.MeetingScheduled {
			return errSame
		}
		if now.After(end) {
			r.State, r.Detail = domain.MeetingFailed, "Missed"
			r.Problem = problem("missed", "The server was not running when this call started.", "", false)
			return nil
		}
		r.State, r.Detail = domain.MeetingJoining, "Starting"
		return nil
	})
	if err != nil {
		return 10 * time.Second
	}
	return time.Millisecond
}

// joinName is what the others in the call see.
func (s *Service) joinName(ctx context.Context, botID string) string {
	if n := strings.TrimSpace(s.Settings(ctx).JoinName); n != "" {
		return domain.Truncate(n, 80)
	}
	name := "Acorn"
	if b, err := s.Store.Bot(ctx, botID); err == nil {
		name = b.Name
	}
	return domain.Truncate(name, 60) + " · notetaker"
}

// send makes the bot at Attendee.
func (s *Service) send(ctx context.Context, r store.MeetingRecord) time.Duration {
	fail := func(p *domain.Problem) time.Duration {
		s.end(ctx, r.ID, p)
		return 0
	}
	s.sending.RLock()
	defer s.sending.RUnlock()
	if s.setup.isInstalling() {
		_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
			if r.State == domain.MeetingJoining {
				r.Detail = "Waiting for an update of the program that joins calls"
			}
			return nil
		})
		return min(5*time.Second, 10*s.Poll)
	}
	if err := s.canJoin(ctx, r.Platform); err != nil {
		return fail(problemOf(err, "", ""))
	}
	j := s.joiner()
	set := s.Settings(ctx)
	wait := set.WaitMinutes
	if wait <= 0 {
		wait = defaultWait
	}
	speech := map[string]any{}
	captions := !j.own || !s.setup.reachesAcorn() || !s.Speech.Ready(ctx)
	lang := set.Language
	if lang == "" && r.Platform == domain.PlatformMeet {
		// Meet takes English unless it is told. In Teams the choice is the
		// same for everybody in the call, so a guess stays away from it.
		lang = s.likelyLanguage(ctx)
	}
	if captions {
		cc := map[string]any{}
		if l := captionLanguage(r.Platform, lang); l != "" {
			switch r.Platform {
			case domain.PlatformMeet:
				cc["google_meet_language"] = l
			case domain.PlatformTeams:
				cc["teams_language"] = l
			}
		}
		speech["meeting_closed_captions"] = cc
	} else {
		speech["custom_async_v2"] = map[string]any{
			"headers":   map[string]string{"Authorization": "Bearer " + j.callbackKey},
			"form_data": map[string]string{"meeting": r.ID},
		}
	}
	spec := map[string]any{
		"meeting_url": r.URL, "bot_name": s.joinName(ctx, r.BotID),
		"recording_settings":     map[string]any{"format": "mp3"},
		"transcription_settings": speech,
		"metadata":               map[string]string{"acorn_meeting": r.ID},
		"deduplication_key":      sendKey(r),
		"automatic_leave_settings": map[string]any{
			"waiting_room_timeout_seconds":                   wait * 60,
			"wait_for_host_to_start_meeting_timeout_seconds": wait * 60,
			"only_participant_in_meeting_timeout_seconds":    90,
			"silence_timeout_seconds":                        1800,
			"max_uptime_seconds":                             12 * 3600,
			"bot_keywords":                                   []string{"notetaker", "recorder", "otter", "fireflies", "fathom", "tl;dv", "read.ai"},
		},
	}
	switch r.Platform {
	case domain.PlatformMeet:
		// Plain clicks: Acorn does not pretend to be a person.
		spec["google_meet_settings"] = map[string]any{"ui_interaction_mode": "robotic"}
	case domain.PlatformZoom:
		spec["zoom_settings"] = map[string]any{"sdk": "web"}
	}
	if t := strings.TrimSpace(set.Announce); t != "" {
		spec["bot_chat_message"] = map[string]any{"to": "everyone", "message": domain.Truncate(t, 1000)}
	}
	// A cancel must not break this off half-way: the bot could be there, and
	// nobody would know. Only the end of the server does.
	cctx, cancel := context.WithTimeout(s.runCtx(), time.Minute)
	defer cancel()
	b, err := j.client.Create(cctx, spec)
	if attendee.StatusOf(err) == 400 && strings.Contains(err.Error(), "eduplication") {
		// The bot is there; the answer with its id got lost.
		if b, err = j.client.ByKey(cctx, sendKey(r)); err == nil && (b.ID == "" || b.Over()) {
			_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error { r.Work.Tries++; return nil })
			return min(time.Second, 10*s.Poll)
		}
	}
	if err != nil {
		if cctx.Err() != nil && s.runCtx().Err() != nil {
			return 0 // goes on after the restart
		}
		if now, err := s.Store.Meeting(context.WithoutCancel(ctx), r.ID); err != nil || now.State != domain.MeetingJoining {
			s.clear(ctx, leftover{Key: sendKey(r), Meeting: r.ID})
			return 0
		}
		st := attendee.StatusOf(err)
		s.Log.Warn("meetings: send a bot", "meeting", r.ID, "err", err)
		switch {
		case st == 400:
			return fail(problem("refused", "The program that joins calls does not accept this link.", domain.Truncate(cleanBody(err), 200), true))
		case st == 401 || st == 403:
			return fail(problem("joiner_refused", "The program that joins calls did not accept Acorn's key.", "Set it up again in Settings › Meetings.", true))
		case s.Now().Sub(r.UpdatedAt) > 2*time.Minute:
			s.clear(ctx, leftover{Key: sendKey(r), Meeting: r.ID})
			return fail(problem("joiner_unreachable", "The program that joins calls does not answer.", "Check it in Settings › Meetings, then try again.", true))
		}
		return min(5*time.Second, 100*s.Poll)
	}
	late := false
	_, err = s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
		if r.State != domain.MeetingJoining {
			late = true
			return errSame
		}
		r.Work.JoinerID, r.Work.JoinerGone, r.Work.Captions = b.ID, false, captions
		r.Work.Tries++
		r.Detail = "Joining"
		return nil
	})
	if err != nil || late { // cancelled or deleted meanwhile
		s.clear(ctx, leftover{Joiner: b.ID, Meeting: r.ID})
		return 0
	}
	return s.Poll
}

// sendKey names one try to send a bot. A second request for the same try, for
// example after an answer that got lost, does not send a second bot.
func sendKey(r store.MeetingRecord) string { return fmt.Sprintf("%s-%d", r.ID, r.Work.Tries) }

func cleanBody(err error) string {
	var e *attendee.Error
	if errors.As(err, &e) {
		return strings.NewReplacer("{", "", "}", "", "[", "", "]", "", `"`, "").Replace(e.Body)
	}
	return err.Error()
}

// stepCall looks at a bot that is on its way or in a call.
func (s *Service) stepCall(ctx context.Context, r store.MeetingRecord) time.Duration {
	if r.Work.JoinerID == "" {
		return s.send(ctx, r)
	}
	j := s.joiner()
	if j == nil {
		s.end(ctx, r.ID, problem("joiner_not_set_up", "Joining calls was turned off while this call ran.", "", false))
		return 0
	}
	b, err := j.client.Bot(ctx, r.Work.JoinerID)
	now := s.Now()
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		if attendee.StatusOf(err) == 404 {
			_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error { r.Work.JoinerGone = true; return nil })
			s.end(ctx, r.ID, problem("lost", "The program that joins calls does not know this call any more.", "", true))
			return 0
		}
		// The bot goes on without us. Give up only when nobody answers for long.
		since := r.UpdatedAt
		if r.Work.LastSeenAt != nil {
			since = *r.Work.LastSeenAt
		}
		if now.Sub(since) > 30*time.Minute {
			s.end(ctx, r.ID, problem("joiner_unreachable", "The program that joins calls has not answered for 30 minutes.", "When it runs again, try again: the recording may still be there.", true))
			return 0
		}
		return 5 * time.Second
	}
	s.lines(ctx, &r, j, b)
	if j.own && b.State == attendee.Joining {
		// Attendee says "joining" before a seat has taken the bot.
		if queued, err := j.client.Queued(ctx, b.ID); err == nil && queued {
			b.State = attendee.Ready
		}
	}
	r, err = s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
		if r.Work.JoinerID != b.ID || domain.MeetingEnded(r.State) || ctx.Err() != nil {
			return errSame
		}
		if r.Work.LastSeenAt == nil || now.Sub(*r.Work.LastSeenAt) > time.Minute {
			r.Work.LastSeenAt = &now
		}
		s.apply(r, b)
		return nil
	})
	if err != nil {
		return 0
	}
	if domain.MeetingEnded(r.State) {
		s.afterEnd(ctx, r)
		return 0
	}
	if r.State == domain.MeetingProcessing {
		return time.Millisecond
	}
	return s.Poll
}

// apply brings a meeting to where its bot is.
func (s *Service) apply(r *store.MeetingRecord, b attendee.Bot) {
	set := func(state, detail string) { r.State, r.Detail = state, detail }
	start := func() {
		if r.StartedAt != nil {
			return
		}
		at := s.Now()
		if e := b.Event("recording_permission_granted"); e != nil {
			at = e.CreatedAt.UTC()
		} else if e := b.Event("joined_meeting"); e != nil {
			at = e.CreatedAt.UTC()
		}
		r.StartedAt, r.Work.ZeroMs = &at, at.UnixMilli()
		r.Transcript.State = domain.PartLive
		r.Transcript.Source = domain.TranscriptScribe
		if r.Work.Captions {
			r.Transcript.Source = domain.TranscriptCaptions
		}
	}
	switch b.State {
	case attendee.Ready, attendee.Scheduled, attendee.Staged:
		set(domain.MeetingJoining, "Waiting for a free seat")
	case attendee.Joining:
		set(domain.MeetingJoining, "Joining")
	case attendee.WaitingRoom:
		set(domain.MeetingWaiting, "Waiting to be let in")
	case attendee.NotRecording:
		set(domain.MeetingWaiting, "In the call. Waiting for the permission to record")
	case attendee.PermissionDenied:
		set(domain.MeetingWaiting, "In the call. The host has not allowed recording")
	case attendee.Recording, "joining_breakout_room", "leaving_breakout_room":
		start()
		set(domain.MeetingLive, "Live")
	case attendee.RecordingPaused:
		start()
		set(domain.MeetingPaused, "Paused")
	case attendee.Leaving:
		r.Detail = "Leaving"
	case attendee.PostProcessing:
		s.over(r, b)
	case attendee.Ended, attendee.DataDeleted, attendee.FatalError:
		s.over(r, b)
	}
	if r.StartedAt != nil && r.EndedAt == nil {
		s.count(r)
	}
}

// over ends the call part. What was recorded goes on to be worked on.
func (s *Service) over(r *store.MeetingRecord, b attendee.Bot) {
	if r.StartedAt != nil || b.RecordingState != "" && b.RecordingState != "not_started" {
		if r.StartedAt == nil {
			at := r.CreatedAt
			if e := b.Event("joined_meeting"); e != nil {
				at = e.CreatedAt.UTC()
			}
			r.StartedAt, r.Work.ZeroMs = &at, at.UnixMilli()
		}
		if r.EndedAt == nil {
			at := s.Now()
			for _, k := range []string{"meeting_ended", "left_meeting", "leave_requested"} {
				if e := b.Event(k); e != nil {
					at = e.CreatedAt.UTC()
					break
				}
			}
			r.EndedAt = &at
			r.DurationMs = max(0, at.Sub(*r.StartedAt).Milliseconds())
		}
		r.State, r.Detail = domain.MeetingProcessing, "Saving the recording"
		return
	}
	if !b.Over() {
		r.Detail = "Leaving"
		return
	}
	at := s.Now()
	r.EndedAt = &at
	sub := ""
	for i := len(b.Events) - 1; i >= 0; i-- {
		if sub = b.Events[i].SubType; sub != "" {
			break
		}
	}
	if sub == "leave_requested_before_bot_joined" || sub == "user_requested" {
		r.State, r.Detail, r.Problem = domain.MeetingCancelled, "Stopped before it got in", nil
		return
	}
	r.State, r.Detail = domain.MeetingFailed, "Could not join"
	r.Problem = joinProblem(sub, r.Platform)
}

// joinProblem puts Attendee's reasons into words.
func joinProblem(sub, platform string) *domain.Problem {
	name := PlatformName(platform)
	switch sub {
	case "request_to_join_denied":
		return problem("denied", "The bot was not let in.", "Ask the host to let it in, then try again.", true)
	case "waiting_room_timeout_exceeded":
		return problem("not_let_in", "Nobody let the bot in.", "Tell the host that a notetaker comes, then try again. In Settings › Meetings you can make it wait longer.", true)
	case "meeting_not_started_waiting_for_host":
		return problem("not_started", "The host did not start the call.", "Try again when it runs.", true)
	case "meeting_not_found":
		return problem("not_found", "There is no call at this link.", "Check the link. It may be old, or the call may be over.", true)
	case "meeting_ended_before_bot_joined":
		return problem("ended", "The call was over before the bot got in.", "", true)
	case "unable_to_connect_to_meeting":
		return problem("cannot_connect", "The bot could not get into the call.", "The link may lack the password. Copy the whole link from the invitation.", true)
	case "login_required":
		return problem("login_required", "This call is open only to people who are signed in.", "Ask the host to let guests in, or record the call with Acorn on your Mac.", true)
	case "blocked_by_captcha":
		return problem("captcha", name+" asked for proof that a person joins, and the bot does not answer that.", "Record the call with Acorn on your Mac, or try again later.", true)
	case "zoom_authorization_failed":
		return problem("zoom_keys", "Zoom did not accept the keys of your Zoom app.", "Check them in Settings › Meetings.", true)
	case "unpublished_zoom_app", "zoom_app_cannot_join_anonymously", "authorized_user_not_in_meeting_timeout_exceeded":
		return problem("zoom_app", "Zoom lets your Zoom app only into calls of your own account.", "For calls of others, record with Acorn on your Mac, or get your Zoom app approved by Zoom.", true)
	case "zoom_meeting_status_failed", "zoom_sdk_internal_error":
		return problem("zoom_error", "Zoom had a problem.", "Try again.", true)
	case "bot_not_launched":
		return problem("no_seat", "No seat was free for the bot.", "End another call first, or add seats in Settings › Meetings.", true)
	case "ui_element_not_found":
		return problem("page_changed", name+" looks different from what the bot knows.", "Try again. If it fails again, update Acorn, and record on your Mac until then.", true)
	}
	return problem("join_failed", "The bot could not join the call.", "Try again.", true)
}

// end closes a meeting that cannot go on.
func (s *Service) end(ctx context.Context, id string, p *domain.Problem) {
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		if domain.MeetingEnded(r.State) {
			return errSame
		}
		at := s.Now()
		r.EndedAt, r.Problem = &at, p
		r.State, r.Detail = domain.MeetingFailed, "Could not join"
		if r.StartedAt != nil {
			r.Detail = "Not saved"
		}
		return nil
	})
	if err == nil {
		s.afterEnd(ctx, r)
	}
}

// afterEnd cleans up after a call that gave nothing, and tells the user.
func (s *Service) afterEnd(ctx context.Context, r store.MeetingRecord) {
	if r.Work.JoinerID != "" && !r.Work.JoinerGone && r.StartedAt == nil {
		s.clear(ctx, leftover{Joiner: r.Work.JoinerID, Meeting: r.ID})
	}
	if r.State == domain.MeetingFailed {
		what := "Could not join: "
		if r.StartedAt != nil {
			what = "Something went wrong: "
		}
		s.tell(ctx, r.ID, what+r.Title, strings.TrimSpace(r.Problem.Message+" "+r.Problem.Hint))
	}
}

// tell puts news about a meeting into the inbox, once.
func (s *Service) tell(ctx context.Context, id, title, body string) {
	first := false
	r, err := s.change(ctx, id, func(r *store.MeetingRecord) error {
		if r.Work.Told {
			return errSame
		}
		first, r.Work.Told = true, true
		return nil
	})
	if err != nil || !first || s.Notify == nil {
		return
	}
	if err := s.Notify(context.WithoutCancel(ctx), r.BotID, title, body, domain.StrPtr(r.CardItemID)); err != nil {
		s.Log.Warn("meetings: notify", "err", err)
	}
}

// lines fetches what was said since the last look, and who is there.
func (s *Service) lines(ctx context.Context, r *store.MeetingRecord, j *joiner, b attendee.Bot) {
	if b.RecordingState == "" || b.RecordingState == "not_started" || r.StartedAt == nil {
		return
	}
	asked := s.Now()
	us, err := j.client.Transcript(ctx, b.ID, s.sinceFor(r.ID))
	if err != nil {
		return // the next look brings it
	}
	s.sawUntil(r.ID, asked)
	parts, perr := j.client.Participants(ctx, b.ID)
	evs, eerr := j.client.ParticipantEvents(ctx, b.ID)
	mine := s.joinName(ctx, r.BotID)
	known := s.meNames(ctx)
	var ids map[string]string
	fresh, err := s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
		if perr == nil && eerr == nil {
			here := map[string]bool{}
			for _, e := range evs {
				switch e.Type {
				case "join":
					here[e.Name] = true
				case "leave":
					here[e.Name] = false
				}
			}
			for i := range r.Speakers {
				r.Speakers[i].Here = false
			}
			for _, p := range parts {
				if p.Name == "" || p.Name == mine {
					continue
				}
				sp := speakerFor(&r.Meeting, p.Name, known)
				sp.Here = sp.Here || here[p.Name]
			}
		}
		ids = map[string]string{}
		for _, u := range us {
			ids[u.SpeakerName] = speakerFor(&r.Meeting, u.SpeakerName, known).ID
		}
		return nil
	})
	if err != nil {
		return
	}
	segs := utteranceLines(us, ids, zeroFor(fresh.Work))
	if len(segs) == 0 {
		return
	}
	c, err := s.putSegments(ctx, r.ID, segs, false)
	if err != nil {
		s.Log.Error("meetings: write lines", "err", err)
		s.forgetSince(r.ID)
		return
	}
	_, _ = s.change(ctx, r.ID, func(r *store.MeetingRecord) error { r.Transcript.Segments = c.Count; return nil })
}

// speakerFor finds the speaker that has a name at the source, or adds one.
func speakerFor(m *domain.Meeting, label string, me []string) *domain.MeetingSpeaker {
	for i := range m.Speakers {
		if m.Speakers[i].Label == label {
			return &m.Speakers[i]
		}
	}
	name := strings.TrimSpace(label)
	if name == "" {
		name = "Somebody"
	}
	n := len(m.Speakers) + 1
	id := fmt.Sprintf("s%d", n)
	for m.Speaker(id) != nil {
		n++
		id = fmt.Sprintf("s%d", n)
	}
	m.Speakers = append(m.Speakers, domain.MeetingSpeaker{ID: id, Name: name, Label: label, IsMe: slices.Contains(me, strings.ToLower(name))})
	return &m.Speakers[len(m.Speakers)-1]
}

const lineLength = 320

// captionLag is how long after the first word a caption shows (measured in a
// Teams call: 1.4 to 2 s). A jump to a line must not miss its beginning.
const captionLag = 1500

func zeroFor(w store.MeetingWork) int64 {
	if w.Captions {
		return w.ZeroMs + captionLag
	}
	return w.ZeroMs
}

// utteranceLines turns utterances into lines. A long one is cut at the end
// of a sentence, so that the reader can jump into it.
func utteranceLines(us []attendee.Utterance, ids map[string]string, zeroMs int64) []domain.MeetingSegment {
	var out []domain.MeetingSegment
	for _, u := range us {
		if u.Transcription == nil {
			continue
		}
		text := strings.TrimSpace(u.Transcription.Transcript)
		if text == "" {
			continue
		}
		key := fmt.Sprintf("%s:%d", u.SpeakerUUID, u.TimestampMs)
		start := max(0, u.TimestampMs-zeroMs)
		g := domain.MeetingSegment{Key: key, SpeakerID: ids[u.SpeakerName], StartMs: start, EndMs: start + max(u.DurationMs, 200), Text: text, Final: true}
		w := u.Transcription.Words
		if len(text) <= lineLength || len(w) < 8 {
			out = append(out, g)
			continue
		}
		var words []timedWord
		for _, x := range w {
			words = append(words, timedWord{x.Word, start + int64(x.Start*1000), start + int64(x.End*1000)})
		}
		for i, p := range cutWords(words) {
			g.Key = fmt.Sprintf("%s:%d", key, i)
			if i == 0 {
				g.Key = key
			}
			g.Text, g.StartMs, g.EndMs = p.text, p.start, p.end
			out = append(out, g)
		}
	}
	return out
}

type timedWord struct {
	text       string
	start, end int64
}

type piece struct {
	text       string
	start, end int64
}

// cutWords joins words to pieces that end with a sentence.
func cutWords(words []timedWord) []piece {
	var out []piece
	var b strings.Builder
	var p piece
	flush := func() {
		if t := strings.TrimSpace(b.String()); t != "" {
			p.text = t
			out = append(out, p)
		}
		b.Reset()
		p = piece{}
	}
	for _, w := range words {
		t := strings.TrimSpace(w.text)
		if t == "" {
			continue
		}
		if b.Len() == 0 {
			p.start = w.start
		} else {
			b.WriteByte(' ')
		}
		b.WriteString(t)
		p.end = w.end
		if n := b.Len(); n > lineLength/2 && strings.ContainsAny(t[len(t)-1:], ".?!") || n > 2*lineLength {
			flush()
		}
	}
	flush()
	return out
}

// --- what the user can do with a call ---

// Leave takes the bot out, or drops the plan.
func (s *Service) Leave(ctx context.Context, id string) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r.Meeting, err
	}
	if domain.MeetingEnded(r.State) || r.State == domain.MeetingProcessing {
		return r.Meeting, nil
	}
	if r.Source != domain.MeetingBot {
		return r.Meeting, fault(409, "recorded_on_device", "This call is recorded on a device.", "Stop the recording there.")
	}
	j := s.joiner()
	queued := r.Work.JoinerID == ""
	if !queued && j != nil && j.own && r.State == domain.MeetingJoining {
		queued, _ = j.client.Cancel(ctx, r.Work.JoinerID)
	}
	if queued {
		again, sent := false, false
		out, err := s.change(ctx, id, func(now *store.MeetingRecord) error {
			// The bot was made in this moment, or it is over.
			if again = now.Work.JoinerID != r.Work.JoinerID || domain.MeetingEnded(now.State); again {
				return errSame
			}
			sent = now.State == domain.MeetingJoining
			at := s.Now()
			now.State, now.Detail, now.EndedAt = domain.MeetingCancelled, "Cancelled", &at
			return nil
		})
		if again && err == nil {
			return s.Leave(ctx, id)
		}
		if sent {
			l := leftover{Joiner: r.Work.JoinerID, Meeting: id}
			if l.Joiner == "" {
				l.Key = sendKey(out)
			}
			s.clear(ctx, l)
		}
		s.watch(id)
		return out.Meeting, err
	}
	if j == nil {
		return r.Meeting, fault(409, "joiner_not_set_up", "Joining calls is not set up.", "Open Settings › Meetings.")
	}
	if err := j.client.Leave(ctx, r.Work.JoinerID); err != nil {
		st := attendee.StatusOf(err)
		if st == 0 || st >= 500 {
			return r.Meeting, fault(502, "joiner_unreachable", "The program that joins calls does not answer.", "Try again. You can also remove the bot in the call itself.")
		}
		// It is leaving, or gone: the next look shows it.
	}
	out, err := s.change(ctx, id, func(r *store.MeetingRecord) error { r.Detail = "Leaving"; return nil })
	s.watch(id)
	return out.Meeting, err
}

// Pause and Resume stop and go on with the recording.
func (s *Service) Pause(ctx context.Context, id string, on bool) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r.Meeting, err
	}
	from, to, detail := domain.MeetingLive, domain.MeetingPaused, "Paused"
	if !on {
		from, to, detail = domain.MeetingPaused, domain.MeetingLive, "Live"
	}
	if r.State == to {
		return r.Meeting, nil
	}
	if r.State != from {
		return r.Meeting, fault(409, "not_live", "This call is not being recorded now.", "")
	}
	if r.Source == domain.MeetingBot {
		j := s.joiner()
		if j == nil {
			return r.Meeting, fault(409, "joiner_not_set_up", "Joining calls is not set up.", "Open Settings › Meetings.")
		}
		do := j.client.Pause
		if !on {
			do = j.client.Resume
		}
		if err := do(ctx, r.Work.JoinerID); err != nil {
			return r.Meeting, fault(502, "joiner_refused", "The recording could not be changed.", "Try again.")
		}
	}
	out, err := s.change(ctx, id, func(r *store.MeetingRecord) error { r.State, r.Detail = to, detail; return nil })
	return out.Meeting, err
}

// Retry goes on with a meeting at the step that failed.
func (s *Service) Retry(ctx context.Context, id string) (domain.Meeting, error) {
	r, err := s.Store.Meeting(ctx, id)
	if err != nil {
		return r.Meeting, err
	}
	switch {
	case r.State == domain.MeetingFailed && r.StartedAt == nil && r.Source == domain.MeetingBot:
		if err := s.canJoin(ctx, r.Platform); err != nil {
			return r.Meeting, err
		}
		r, err = s.change(ctx, id, func(r *store.MeetingRecord) error {
			r.State, r.Detail, r.Problem, r.EndedAt = domain.MeetingJoining, "Starting", nil, nil
			r.Work.JoinerID, r.Work.JoinerGone, r.Work.Told, r.Work.LastSeenAt = "", false, false, nil
			r.Work.Tries++ // what is left of the last try goes away by its own key
			return nil
		})
	case r.State == domain.MeetingFailed || r.Problem != nil && r.Problem.CanRetry:
		r, err = s.change(ctx, id, func(r *store.MeetingRecord) error {
			r.State, r.Detail, r.Problem = domain.MeetingProcessing, "Saving the recording", nil
			r.Work.Told = false
			return nil
		})
	case r.Transcript.State == domain.PartFailed || r.Transcript.Problem != nil:
		return s.Transcribe(ctx, id)
	case r.Notes.State == domain.PartFailed:
		return s.WriteNotes(ctx, id, r.Work.NotesWish, "")
	default:
		return r.Meeting, nil
	}
	s.watch(id)
	return r.Meeting, err
}
