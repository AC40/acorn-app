package meetings

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/voice"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	status, body := 500, map[string]any{"code": "internal", "message": "Something went wrong on the server.", "hint": "Try again."}
	var f *Fault
	var off errOffset
	var miss errMissing
	switch {
	case errors.As(err, &f):
		status, body = f.Status, map[string]any{"code": f.Problem.Code, "message": f.Problem.Message, "hint": f.Problem.Hint}
	case errors.As(err, &off):
		status, body = 409, map[string]any{"code": "wrong_offset", "message": "The upload goes on at another place.", "hint": "", "details": map[string]any{"received": off.received}}
	case errors.As(err, &miss):
		status, body = 409, map[string]any{"code": "audio_missing", "message": "The audio is not complete yet.", "hint": "Send the rest first.", "details": map[string]any{"parts": miss.parts}}
	case errors.Is(err, store.ErrNotFound):
		status, body = 404, map[string]any{"code": "not_found", "message": "This meeting does not exist.", "hint": "It may have been deleted."}
	default:
		if r.Context().Err() == nil {
			s.Log.Error("meetings: request", "path", r.URL.Path, "err", err)
		}
	}
	writeJSON(w, status, map[string]any{"error": body})
}

func read(w http.ResponseWriter, r *http.Request, v any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		return fault(413, "too_large", "The request is too large.", "")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fault(400, "invalid", "The request is not valid.", err.Error())
	}
	return nil
}

// Handler serves /api/meetings for paired apps (docs/PROTOCOL.md, Meetings).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	on := func(pattern string, h func(w http.ResponseWriter, r *http.Request) (int, any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			status, v, err := h(w, r)
			switch {
			case err != nil:
				s.writeErr(w, r, err)
			case status == 0: // answered already
			case v == nil:
				w.WriteHeader(status)
			default:
				writeJSON(w, status, v)
			}
		})
	}
	// meeting answers with a meeting.
	meeting := func(status int, fn func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error)) func(http.ResponseWriter, *http.Request) (int, any, error) {
		return func(w http.ResponseWriter, r *http.Request) (int, any, error) {
			m, err := fn(r.Context(), w, r, r.PathValue("id"))
			return status, m, err
		}
	}
	setup := func(status int, fn func(ctx context.Context, w http.ResponseWriter, r *http.Request) error) func(http.ResponseWriter, *http.Request) (int, any, error) {
		return func(w http.ResponseWriter, r *http.Request) (int, any, error) {
			if err := fn(r.Context(), w, r); err != nil {
				return 0, nil, err
			}
			return status, s.Setup(r.Context()), nil
		}
	}

	on("GET /api/meetings", s.httpList)
	on("POST /api/meetings", func(w http.ResponseWriter, r *http.Request) (int, any, error) {
		var in JoinRequest
		if err := read(w, r, &in); err != nil {
			return 0, nil, err
		}
		if in.EventID != "" {
			s.fromCalendar(r.Context(), &in)
		}
		m, made, err := s.Join(r.Context(), in)
		if err == nil && in.EventID != "" {
			s.changeCall(r.Context(), in.EventID, func(c *call) { c.MeetingID = m.ID })
		}
		if made {
			return 201, m, err
		}
		return 200, m, err
	})
	on("POST /api/meetings/recordings", func(w http.ResponseWriter, r *http.Request) (int, any, error) {
		var in RecordingRequest
		if err := read(w, r, &in); err != nil {
			return 0, nil, err
		}
		m, err := s.Record(r.Context(), in)
		return 201, m, err
	})
	on("GET /api/meetings/{id}", meeting(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (domain.Meeting, error) {
		return s.Get(ctx, id)
	}))
	on("PATCH /api/meetings/{id}", meeting(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		var in Patch
		if err := read(w, r, &in); err != nil {
			return domain.Meeting{}, err
		}
		return s.Edit(ctx, id, in)
	}))
	on("DELETE /api/meetings/{id}", func(_ http.ResponseWriter, r *http.Request) (int, any, error) {
		return 204, nil, s.Delete(r.Context(), r.PathValue("id"))
	})
	on("POST /api/meetings/{id}/leave", meeting(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (domain.Meeting, error) {
		return s.Leave(ctx, id)
	}))
	on("POST /api/meetings/{id}/abandon", meeting(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (domain.Meeting, error) {
		return s.Abandon(ctx, id)
	}))
	for path, on2 := range map[string]bool{"pause": true, "resume": false} {
		on("POST /api/meetings/{id}/"+path, meeting(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (domain.Meeting, error) {
			return s.Pause(ctx, id, on2)
		}))
	}
	on("POST /api/meetings/{id}/retry", meeting(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (domain.Meeting, error) {
		return s.Retry(ctx, id)
	}))
	on("POST /api/meetings/{id}/transcribe", meeting(202, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, id string) (domain.Meeting, error) {
		return s.Transcribe(ctx, id)
	}))
	on("POST /api/meetings/{id}/notes", meeting(202, func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		var in struct {
			Instructions string `json:"instructions"`
			BotID        string `json:"botId"`
		}
		if err := read(w, r, &in); err != nil {
			return domain.Meeting{}, err
		}
		return s.WriteNotes(ctx, id, in.Instructions, in.BotID)
	}))
	on("GET /api/meetings/{id}/transcript", func(_ http.ResponseWriter, r *http.Request) (int, any, error) {
		id := r.PathValue("id")
		if _, err := s.Store.Meeting(r.Context(), id); err != nil {
			return 0, nil, err
		}
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		segs, removed, rev, err := s.Store.Segments(r.Context(), id, after)
		return 200, map[string]any{"segments": segs, "removed": removed, "rev": rev}, err
	})
	on("POST /api/meetings/{id}/segments", func(w http.ResponseWriter, r *http.Request) (int, any, error) {
		var in struct {
			Segments []DeviceSegment `json:"segments"`
		}
		if err := read(w, r, &in); err != nil {
			return 0, nil, err
		}
		return 204, nil, s.AddSegments(r.Context(), r.PathValue("id"), in.Segments)
	})
	on("PATCH /api/meetings/{id}/segments/{segId}", func(w http.ResponseWriter, r *http.Request) (int, any, error) {
		var in struct {
			Text      *string `json:"text"`
			SpeakerID *string `json:"speakerId"`
		}
		if err := read(w, r, &in); err != nil {
			return 0, nil, err
		}
		g, err := s.EditSegment(r.Context(), r.PathValue("id"), r.PathValue("segId"), in.Text, in.SpeakerID)
		return 200, g, err
	})
	on("PATCH /api/meetings/{id}/speakers/{speakerId}", meeting(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		var in struct {
			Name      *string `json:"name"`
			MergeInto *string `json:"mergeInto"`
			IsMe      *bool   `json:"isMe"`
		}
		if err := read(w, r, &in); err != nil {
			return domain.Meeting{}, err
		}
		return s.EditSpeaker(ctx, id, r.PathValue("speakerId"), in.Name, in.MergeInto, in.IsMe)
	}))
	on("POST /api/meetings/{id}/actions", meeting(201, func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		var in ActionPatch
		if err := read(w, r, &in); err != nil {
			return domain.Meeting{}, err
		}
		return s.AddAction(ctx, id, in)
	}))
	on("PATCH /api/meetings/{id}/actions/{actionId}", meeting(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		var in ActionPatch
		if err := read(w, r, &in); err != nil {
			return domain.Meeting{}, err
		}
		return s.EditAction(ctx, id, r.PathValue("actionId"), in)
	}))
	on("DELETE /api/meetings/{id}/actions/{actionId}", meeting(200, func(ctx context.Context, _ http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		return s.RemoveAction(ctx, id, r.PathValue("actionId"))
	}))
	on("POST /api/meetings/{id}/actions/{actionId}/give", meeting(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		var in struct {
			BotID string `json:"botId"`
		}
		if err := read(w, r, &in); err != nil {
			return domain.Meeting{}, err
		}
		return s.GiveAction(ctx, id, r.PathValue("actionId"), in.BotID)
	}))
	on("PUT /api/meetings/{id}/audio/{part}", func(_ http.ResponseWriter, r *http.Request) (int, any, error) {
		q := r.URL.Query()
		offset, err1 := strconv.ParseInt(q.Get("offset"), 10, 64)
		total, err2 := strconv.ParseInt(q.Get("total"), 10, 64)
		if err1 != nil || err2 != nil {
			return 0, nil, fault(400, "invalid", "offset and total are needed.", "")
		}
		n, err := s.Upload(r.Context(), r.PathValue("id"), r.PathValue("part"), r.Header.Get("Content-Type"), offset, total, r.Body)
		return 200, map[string]int64{"received": n}, err
	})
	on("GET /api/meetings/{id}/audio/{part}", func(_ http.ResponseWriter, r *http.Request) (int, any, error) {
		n, err := s.Received(r.Context(), r.PathValue("id"), r.PathValue("part"))
		return 200, map[string]int64{"received": n}, err
	})
	on("POST /api/meetings/{id}/finish", meeting(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (domain.Meeting, error) {
		var in FinishRequest
		if err := read(w, r, &in); err != nil {
			return domain.Meeting{}, err
		}
		return s.Finish(ctx, id, in)
	}))
	on("GET /api/meetings/{id}/audio", s.httpAudio)
	on("GET /api/meetings/{id}/export", func(w http.ResponseWriter, r *http.Request) (int, any, error) {
		name, kind, body, err := s.Export(r.Context(), r.PathValue("id"), r.URL.Query().Get("format"))
		if err != nil {
			return 0, nil, err
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		_, _ = w.Write(body)
		return 0, nil, nil
	})

	on("GET /api/meetings/upcoming", func(_ http.ResponseWriter, r *http.Request) (int, any, error) {
		switch age := time.Since(s.triedAt()); {
		case r.URL.Query().Get("refresh") != "" && age > 5*time.Second:
			ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
			defer cancel()
			s.Refresh(ctx)
		case age > time.Minute:
			// An iPhone answers only while Acorn is open on it: now it is.
			s.spawn(s.Refresh)
		}
		return 200, map[string]any{"events": s.Upcoming(r.Context()), "sources": s.sources(r.Context())}, nil
	})
	on("PUT /api/meetings/upcoming/{eventId}", func(w http.ResponseWriter, r *http.Request) (int, any, error) {
		var in struct {
			Plan  string `json:"plan"`
			BotID string `json:"botId"`
		}
		if err := read(w, r, &in); err != nil {
			return 0, nil, err
		}
		u, err := s.Plan(r.Context(), r.PathValue("eventId"), in.Plan, in.BotID)
		return 200, u, err
	})

	on("GET /api/meetings/setup", setup(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request) error {
		s.setup.mu.Lock()
		old := s.Now().Sub(s.setup.checkedAt) > 10*time.Second
		s.setup.mu.Unlock()
		if old {
			// An app that goes away meanwhile says nothing about the joiner.
			s.look(context.WithoutCancel(ctx))
			s.publishSetup(ctx) // else the next change back looks like no change
		}
		return nil
	}))
	on("PATCH /api/meetings/settings", setup(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
		var raw json.RawMessage
		if err := read(w, r, &raw); err != nil {
			return err
		}
		return s.ChangeSettings(ctx, raw)
	}))
	on("POST /api/meetings/joiner/install", setup(202, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request) error { return s.Install(ctx) }))
	on("POST /api/meetings/joiner/connect", setup(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
		var in struct {
			URL    string `json:"url"`
			APIKey string `json:"apiKey"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		return s.Connect(ctx, in.URL, in.APIKey)
	}))
	on("POST /api/meetings/joiner/zoom", setup(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		return s.SetZoom(ctx, in.ClientID, in.ClientSecret)
	}))
	on("DELETE /api/meetings/joiner", setup(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request) error { return s.Disconnect(ctx) }))
	on("PUT /api/meetings/cal", setup(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
		var in struct {
			APIKey string `json:"apiKey"`
			URL    string `json:"url"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		return s.ConnectCal(ctx, in.APIKey, in.URL)
	}))
	on("DELETE /api/meetings/cal", setup(200, func(ctx context.Context, _ http.ResponseWriter, _ *http.Request) error { return s.DisconnectCal(ctx) }))
	on("POST /api/meetings/feeds", setup(200, func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
		var in struct {
			URL  string `json:"url"`
			Name string `json:"name"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		return s.AddFeed(ctx, in.URL, in.Name)
	}))
	on("DELETE /api/meetings/feeds/{id}", setup(200, func(ctx context.Context, _ http.ResponseWriter, r *http.Request) error {
		return s.RemoveFeed(ctx, r.PathValue("id"))
	}))
	return mux
}

// fromCalendar fills in what the calendar knows about a call.
func (s *Service) fromCalendar(ctx context.Context, in *JoinRequest) {
	s.upcoming.mu.Lock()
	c := s.copyOf(ctx)
	s.upcoming.mu.Unlock()
	for _, x := range c.Calls {
		if x.ID == in.EventID {
			in.eventEnd, in.people = &x.End, x.People
			if in.Title == "" {
				in.Title = x.Title
			}
			if in.URL == "" {
				in.URL = x.URL
			}
		}
	}
}

func (s *Service) httpList(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	ctx, q := r.Context(), r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	bot := q.Get("botId")
	if words := strings.TrimSpace(q.Get("q")); words != "" {
		hits, more, err := s.Store.SearchMeetings(ctx, words, bot, limit)
		return 200, map[string]any{"hits": domain.NonNil(hits), "more": more}, err
	}
	var before time.Time
	if v := q.Get("before"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return 0, nil, fault(400, "invalid", "before must be a time.", "")
		}
		before = t
	}
	out := []domain.Meeting{}
	state := q.Get("state")
	if state != "ended" && before.IsZero() {
		open, err := s.Store.Meetings(ctx, store.MeetingFilter{BotID: bot, Open: true})
		if err != nil {
			return 0, nil, err
		}
		for _, m := range open {
			out = append(out, m.Listed())
		}
	}
	more := false
	if state != "open" {
		ended, err := s.Store.Meetings(ctx, store.MeetingFilter{BotID: bot, Ended: true, Before: before, Limit: limit + 1})
		if err != nil {
			return 0, nil, err
		}
		if more = len(ended) > limit; more {
			ended = ended[:limit]
		}
		for _, m := range ended {
			out = append(out, m.Listed())
		}
	}
	return 200, map[string]any{"meetings": out, "more": more}, nil
}

func (s *Service) httpAudio(w http.ResponseWriter, r *http.Request) (int, any, error) {
	m, err := s.Store.Meeting(r.Context(), r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	if m.Audio == nil {
		return 0, nil, fault(404, "no_audio", "There is no audio for this meeting.", "")
	}
	path := s.PartPath(m.ID, PartMix, m.Audio.ContentType)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil, fault(404, "audio_gone", "The audio is not on the server.", "It may be missing because this server came from a backup without audio.")
	}
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, nil, err
	}
	w.Header().Set("Content-Type", m.Audio.ContentType)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, st.ModTime().UnixNano(), st.Size()))
	if r.URL.Query().Get("download") != "" {
		name := fileName(m.Begin().Format("2006-01-02")+" "+m.Title) + filepath.Ext(path)
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	}
	http.ServeContent(w, r, "", st.ModTime(), f)
	return 0, nil, nil
}

// CallbackPath is where the own joiner sends speech to be written down.
const CallbackPath = "/api/internal/meetings/transcribe"

// Callback writes pieces of speech down for the joiner. It is not behind the
// key of an app: the containers show their own.
func (s *Service) Callback() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		j := s.joiner()
		given, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.Method != "POST" || j == nil || !j.own || j.callbackKey == "" || subtle.ConstantTimeCompare([]byte(given), []byte(j.callbackKey)) != 1 {
			http.Error(w, "not allowed", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			http.Error(w, "not a form", 400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		m, err := s.Store.Meeting(r.Context(), r.FormValue("meeting"))
		if err != nil {
			writeJSON(w, 200, map[string]any{"status": "error", "error_code": "unknown_meeting"})
			return
		}
		f, head, err := r.FormFile("audio")
		if err != nil {
			http.Error(w, "no audio", 400)
			return
		}
		defer f.Close()
		select {
		case s.scribe <- struct{}{}:
			defer func() { <-s.scribe }()
		case <-r.Context().Done():
			return
		}
		var names []string
		for _, sp := range m.Speakers {
			names = append(names, sp.Name)
		}
		lang := s.Settings(r.Context()).Language
		res, err := s.Speech.Write(r.Context(), voice.ScribeRequest{Name: head.Filename, Audio: f, Language: lang, Names: names})
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			s.refused(r.Context(), m, err)
			var ve *voice.Error
			if errors.As(err, &ve) && ve.Status == 429 {
				http.Error(w, "too many requests", 429) // it comes again
				return
			}
			writeJSON(w, 200, map[string]any{"status": "error", "error_code": "speech_recognition_failed"})
			return
		}
		if l := language2(res.Language); l != "" && l != m.Transcript.Language && len(res.Words) > 6 {
			_, _ = s.change(r.Context(), m.ID, func(r *store.MeetingRecord) error {
				if r.Transcript.Language == "" {
					r.Transcript.Language = l
				}
				return nil
			})
		}
		type word struct {
			Word  string  `json:"word"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		}
		words := []word{}
		for _, x := range res.Words {
			if x.Type == "" || x.Type == "word" {
				words = append(words, word{x.Text, x.Start, x.End})
			}
		}
		writeJSON(w, 200, map[string]any{"status": "done", "result": map[string]any{"transcription": map[string]any{
			"full_transcript": res.Text, "utterances": []any{map[string]any{"words": words}}}}})
	})
}

// refused counts a piece that could not be written down. The whole recording
// is written down after the call then.
func (s *Service) refused(ctx context.Context, m store.MeetingRecord, err error) {
	s.Log.Warn("meetings: write speech down", "meeting", m.ID, "err", err)
	_, _ = s.change(ctx, m.ID, func(r *store.MeetingRecord) error {
		r.Work.Refused++
		p := problemOf(err, "speech_failed", "Some of the speech could not be written down.")
		r.Work.RefusedBy = p.Message
		if r.Transcript.Problem == nil && r.State == domain.MeetingLive {
			p.CanRetry = false
			r.Transcript.Problem = p
		}
		return nil
	})
}
