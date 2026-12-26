package meetings

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
	"acorn/internal/voice"
)

// endpoint answers a request: a status and what goes out as JSON (nil:
// nothing). Status 0 means that it wrote the answer itself.
type endpoint func(w http.ResponseWriter, r *http.Request) (int, any, error)

// body is an endpoint that takes JSON.
func body[In any](status int, fn func(r *http.Request, in In) (any, error)) endpoint {
	return func(w http.ResponseWriter, r *http.Request) (int, any, error) {
		var in In
		if err := httpx.DecodeOptional(r, &in); err != nil {
			return 0, nil, err
		}
		out, err := fn(r, in)
		return status, out, err
	}
}

// act does something with the meeting of the path and answers with it.
func act(status int, fn func(ctx context.Context, id string) (domain.Meeting, error)) endpoint {
	return func(_ http.ResponseWriter, r *http.Request) (int, any, error) {
		m, err := fn(r.Context(), r.PathValue("id"))
		return status, m, err
	}
}

// edit is act with a body.
func edit[In any](status int, fn func(ctx context.Context, id string, in In) (domain.Meeting, error)) endpoint {
	return body(status, func(r *http.Request, in In) (any, error) { return fn(r.Context(), r.PathValue("id"), in) })
}

// setupAfter answers with the setup as it is after fn.
func setupAfter[In any](s *Service, status int, fn func(r *http.Request, in In) error) endpoint {
	return body(status, func(r *http.Request, in In) (any, error) {
		if err := fn(r, in); err != nil {
			return nil, err
		}
		return s.Setup(r.Context()), nil
	})
}

// none is the body of a request that has none.
type none struct{}

// Handler serves /api/meetings for paired apps (docs/PROTOCOL.md, Meetings).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	for pattern, h := range map[string]endpoint{
		"GET /api/meetings":                 s.httpList,
		"POST /api/meetings":                s.httpJoin,
		"POST /api/meetings/recordings":     body(201, func(r *http.Request, in RecordingRequest) (any, error) { return s.Record(r.Context(), in) }),
		"GET /api/meetings/{id}":            act(200, s.Get),
		"PATCH /api/meetings/{id}":          edit(200, s.Edit),
		"DELETE /api/meetings/{id}":         s.httpDelete,
		"POST /api/meetings/{id}/leave":     act(200, s.Leave),
		"POST /api/meetings/{id}/abandon":   act(200, s.Abandon),
		"POST /api/meetings/{id}/pause":     act(200, s.Pause),
		"POST /api/meetings/{id}/resume":    act(200, s.Resume),
		"POST /api/meetings/{id}/retry":     act(200, s.Retry),
		"POST /api/meetings/{id}/finish":    edit(200, s.Finish),
		"GET /api/meetings/{id}/audio":      s.httpAudio,
		"GET /api/meetings/{id}/export":     s.httpExport,
		"GET /api/meetings/{id}/transcript": s.httpTranscript,

		"POST /api/meetings/{id}/transcribe": act(202, s.Transcribe),
		"POST /api/meetings/{id}/notes": edit(202, func(ctx context.Context, id string, in struct {
			Instructions string `json:"instructions"`
			BotID        string `json:"botId"`
		}) (domain.Meeting, error) {
			return s.WriteNotes(ctx, id, in.Instructions, in.BotID)
		}),
		"POST /api/meetings/{id}/segments": body(204, func(r *http.Request, in struct {
			Segments []DeviceSegment `json:"segments"`
		}) (any, error) {
			return nil, s.AddSegments(r.Context(), r.PathValue("id"), in.Segments)
		}),
		"PATCH /api/meetings/{id}/segments/{segId}": body(200, func(r *http.Request, in struct {
			Text      *string `json:"text"`
			SpeakerID *string `json:"speakerId"`
		}) (any, error) {
			return s.EditSegment(r.Context(), r.PathValue("id"), r.PathValue("segId"), in.Text, in.SpeakerID)
		}),
		"PATCH /api/meetings/{id}/speakers/{speakerId}": body(200, s.httpSpeaker),

		"POST /api/meetings/{id}/actions": edit(201, s.AddAction),
		"PATCH /api/meetings/{id}/actions/{actionId}": body(200, func(r *http.Request, in ActionPatch) (any, error) {
			return s.EditAction(r.Context(), r.PathValue("id"), r.PathValue("actionId"), in)
		}),
		"DELETE /api/meetings/{id}/actions/{actionId}": body(200, func(r *http.Request, _ none) (any, error) {
			return s.RemoveAction(r.Context(), r.PathValue("id"), r.PathValue("actionId"))
		}),
		"POST /api/meetings/{id}/actions/{actionId}/give": body(200, func(r *http.Request, in struct {
			BotID string `json:"botId"`
		}) (any, error) {
			return s.GiveAction(r.Context(), r.PathValue("id"), r.PathValue("actionId"), in.BotID)
		}),

		"PUT /api/meetings/{id}/audio/{part}": s.httpUpload,
		"GET /api/meetings/{id}/audio/{part}": func(_ http.ResponseWriter, r *http.Request) (int, any, error) {
			n, err := s.Received(r.Context(), r.PathValue("id"), r.PathValue("part"))
			return 200, map[string]int64{"received": n}, err
		},

		"GET /api/meetings/upcoming": s.httpUpcoming,
		"PUT /api/meetings/upcoming/{eventId}": body(200, func(r *http.Request, in struct {
			Plan  string `json:"plan"`
			BotID string `json:"botId"`
		}) (any, error) {
			return s.Plan(r.Context(), r.PathValue("eventId"), in.Plan, in.BotID)
		}),

		"GET /api/meetings/setup":           setupAfter(s, 200, func(r *http.Request, _ none) error { s.lookIfOld(r.Context()); return nil }),
		"PATCH /api/meetings/settings":      setupAfter(s, 200, func(r *http.Request, in json.RawMessage) error { return s.ChangeSettings(r.Context(), in) }),
		"POST /api/meetings/joiner/install": setupAfter(s, 202, func(r *http.Request, _ none) error { return s.Install(r.Context()) }),
		"DELETE /api/meetings/joiner":       setupAfter(s, 200, func(r *http.Request, _ none) error { return s.Disconnect(r.Context()) }),
		"DELETE /api/meetings/cal":          setupAfter(s, 200, func(r *http.Request, _ none) error { return s.DisconnectCal(r.Context()) }),
		"DELETE /api/meetings/feeds/{id}":   setupAfter(s, 200, func(r *http.Request, _ none) error { return s.RemoveFeed(r.Context(), r.PathValue("id")) }),
		"PUT /api/meetings/cal":             setupAfter(s, 200, func(r *http.Request, in service) error { return s.ConnectCal(r.Context(), in.APIKey, in.URL) }),
		"POST /api/meetings/joiner/connect": setupAfter(s, 200, func(r *http.Request, in service) error { return s.Connect(r.Context(), in.URL, in.APIKey) }),
		"POST /api/meetings/joiner/zoom": setupAfter(s, 200, func(r *http.Request, in struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		}) error {
			return s.SetZoom(r.Context(), in.ClientID, in.ClientSecret)
		}),
		"POST /api/meetings/feeds": setupAfter(s, 200, func(r *http.Request, in struct {
			URL  string `json:"url"`
			Name string `json:"name"`
		}) error {
			return s.AddFeed(r.Context(), in.URL, in.Name)
		}),
	} {
		mux.Handle(pattern, httpx.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
			status, v, err := h(w, r)
			if errors.Is(err, store.ErrNotFound) {
				return httpx.Err(404, "not_found", "This meeting does not exist.", "It may have been deleted.")
			}
			if err == nil && status != 0 {
				httpx.Write(w, status, v)
			}
			return err
		}))
	}
	return mux
}

// service is where another program is, and its key.
type service struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

func (s *Service) httpJoin(w http.ResponseWriter, r *http.Request) (int, any, error) {
	var in JoinRequest
	if err := httpx.DecodeOptional(r, &in); err != nil {
		return 0, nil, err
	}
	m, made, err := s.Join(r.Context(), in)
	if err != nil {
		return 0, nil, err
	}
	if made {
		return 201, m, nil
	}
	return 200, m, nil
}

func (s *Service) httpDelete(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	return 204, nil, s.Delete(r.Context(), r.PathValue("id"))
}

func (s *Service) httpTranscript(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	id := r.PathValue("id")
	if _, err := s.Store.Meeting(r.Context(), id); err != nil {
		return 0, nil, err
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	segs, removed, rev, err := s.Store.Segments(r.Context(), id, after)
	return 200, map[string]any{"segments": segs, "removed": removed, "rev": rev}, err
}

type speakerPatch struct {
	Name      *string `json:"name"`
	MergeInto string  `json:"mergeInto"`
	IsMe      *bool   `json:"isMe"`
}

func (s *Service) httpSpeaker(r *http.Request, in speakerPatch) (any, error) {
	id, speaker := r.PathValue("id"), r.PathValue("speakerId")
	if in.MergeInto == "" {
		return s.EditSpeaker(r.Context(), id, speaker, in.Name, in.IsMe)
	}
	if in.Name != nil || in.IsMe != nil {
		return nil, httpx.Invalid("mergeInto stands alone.", "Put the speakers together first, then change the one that stays.")
	}
	return s.MergeSpeakers(r.Context(), id, speaker, in.MergeInto)
}

func (s *Service) httpUpload(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	q := r.URL.Query()
	offset, err1 := strconv.ParseInt(q.Get("offset"), 10, 64)
	total, err2 := strconv.ParseInt(q.Get("total"), 10, 64)
	if err1 != nil || err2 != nil {
		return 0, nil, httpx.Invalid("offset and total are needed.", "")
	}
	n, err := s.Upload(r.Context(), r.PathValue("id"), r.PathValue("part"), r.Header.Get("Content-Type"), offset, total, r.Body)
	return 200, map[string]int64{"received": n}, err
}

func (s *Service) httpExport(w http.ResponseWriter, r *http.Request) (int, any, error) {
	name, kind, body, err := s.Export(r.Context(), r.PathValue("id"), r.URL.Query().Get("format"))
	if err != nil {
		return 0, nil, err
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	_, _ = w.Write(body)
	return 0, nil, nil
}

func (s *Service) httpUpcoming(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	ctx := r.Context()
	switch age := time.Since(s.triedAt()); {
	case r.URL.Query().Get("refresh") != "" && age > 5*time.Second:
		rctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		s.Refresh(rctx)
	case age > time.Minute:
		// An iPhone answers only while Acorn is open on it: now it is.
		s.spawn(s.Refresh)
	}
	calls, err := s.Upcoming(ctx)
	if err != nil {
		return 0, nil, err
	}
	sources, err := s.sources(ctx)
	return 200, map[string]any{"events": calls, "sources": sources}, err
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
			return 0, nil, httpx.Invalid("before must be a time.", "")
		}
		before = t
	}
	out := []domain.Meeting{}
	state := q.Get("state")
	if state != "ended" && before.IsZero() {
		open, err := s.Store.Meetings(ctx, store.MeetingFilter{BotID: bot, Phase: store.OpenMeetings})
		if err != nil {
			return 0, nil, err
		}
		for _, m := range open {
			out = append(out, m.Listed())
		}
	}
	more := false
	if state != "open" {
		ended, err := s.Store.Meetings(ctx, store.MeetingFilter{BotID: bot, Phase: store.EndedMeetings, Before: before, Limit: limit + 1})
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
		return 0, nil, httpx.Err(404, "no_audio", "There is no audio for this meeting.", "")
	}
	path := s.PartPath(m.ID, PartMix, m.Audio.ContentType)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil, httpx.Err(404, "audio_gone", "The audio is not on the server.", "It may be missing because this server came from a backup without audio.")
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
			httpx.Write(w, 200, map[string]any{"status": "error", "error_code": "unknown_meeting"})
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
			var refusal *httpx.Error
			if errors.As(err, &refusal) && refusal.Status == 429 {
				http.Error(w, "too many requests", http.StatusTooManyRequests) // it comes again
				return
			}
			httpx.Write(w, 200, map[string]any{"status": "error", "error_code": "speech_recognition_failed"})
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
		httpx.Write(w, 200, map[string]any{"status": "done", "result": map[string]any{"transcription": map[string]any{
			"full_transcript": res.Text, "utterances": []any{map[string]any{"words": words}}}}})
	})
}

// refused counts a piece that could not be written down. The whole recording
// is written down after the call then.
func (s *Service) refused(ctx context.Context, m store.MeetingRecord, err error) {
	s.Log.Warn("meetings: write speech down", "meeting", m.ID, "err", err)
	_, _ = s.change(ctx, m.ID, func(r *store.MeetingRecord) error {
		r.Work.Refused++
		if r.Transcript.Problem == nil && r.State == domain.MeetingLive {
			r.Transcript.Problem = problemOf(err, "speech_failed", "Some of the speech could not be written down.")
			r.Transcript.Problem.CanRetry = false
		}
		return nil
	})
}
