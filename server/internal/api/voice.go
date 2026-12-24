package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"acorn/internal/auth"
	"acorn/internal/features"
	"acorn/internal/voice"
)

// Voice mode (see internal/voice and docs/PROTOCOL.md "Voice").
func (s *Server) voiceRoutes() {
	s.device("GET /api/voice", s.voiceInfo)
	s.device("PATCH /api/voice/settings", s.voiceSettings)
	s.device("GET /api/voice/voices", s.voiceVoices)
	s.device("POST /api/voice/transcribe", s.voiceTranscribe)
	s.device("POST /api/voice/speech", s.voiceSpeech)
	s.device("GET /api/voice/terms", s.voiceTerms)
	s.device("POST /api/voice/terms", s.voiceTermSave)
	s.device("PATCH /api/voice/terms/{term}", s.voiceTermSave)
	s.device("DELETE /api/voice/terms/{term}", s.voiceTermDelete)
	s.device("POST /api/threads/{id}/voice", s.voiceStart)

	// The voice worker (a process the server starts) uses these with its
	// own secret, never a device or bot token.
	s.voiceWorker("GET /api/internal/voice/sessions/{id}", s.voiceWorkerConfig)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/turn", s.voiceWorkerTurn)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/cancel", s.voiceWorkerCancel)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/log", s.voiceWorkerLog)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/tasks", s.voiceWorkerTask)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/news", s.voiceWorkerNews)
	s.voiceWorker("DELETE /api/internal/voice/sessions/{id}/tasks/{task}", s.voiceWorkerTaskStop)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/recall", s.voiceWorkerRecall)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/remember", s.voiceWorkerRemember)
	s.voiceWorker("DELETE /api/internal/voice/sessions/{id}", s.voiceWorkerEnd)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks", s.voiceWorkerAsks)
	s.voiceWorker("GET /api/internal/voice/sessions/{id}/asks/next", s.voiceWorkerNextAsk)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks/{ask}/answer", s.voiceWorkerAnswer)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks/{ask}/commit", s.voiceWorkerCommit)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks/{ask}/leave", s.voiceWorkerLeave)
}

func (s *Server) voiceService() (*voice.Service, error) {
	if s.Voice == nil {
		return nil, ErrNotConfigured
	}
	return s.Voice, nil
}

// voiceInUse is voiceService for what the user does with voice; its settings
// can be read and changed while voice is turned off.
func (s *Server) voiceInUse(r *http.Request) (*voice.Service, error) {
	if err := features.Check(r.Context(), s.Store, features.Voice); err != nil {
		return nil, err
	}
	return s.voiceService()
}

func (s *Server) voiceWorker(pattern string, h handlerFunc) {
	s.mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.voiceService()
		if err != nil {
			writeErr(w, r, err)
			return
		}
		tok := bearer(r)
		if tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(v.WorkerSecret())) != 1 {
			writeErr(w, r, errf(401, "unauthorized", "Invalid voice worker secret.", ""))
			return
		}
		s.wrap(h).ServeHTTP(w, r)
	}))
}

// voiceErr maps voice errors to API errors.
func voiceErr(err error) error {
	var ve *voice.Error
	if errors.As(err, &ve) {
		return errf(ve.Status, ve.Code, ve.Message, ve.Hint)
	}
	return err
}

func (s *Server) voiceInfo(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceService()
	if err != nil {
		return err
	}
	set, err := v.Settings(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"status": v.Status(r.Context()), "settings": set, "models": voice.Models, "talkers": v.TalkerChoices(r.Context()),
		"followsTalk": v.FollowsTalk(r.Context())})
	return nil
}

func (s *Server) voiceSettings(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceService()
	if err != nil {
		return err
	}
	var in voice.SettingsPatch
	if err := decode(r, &in); err != nil {
		return err
	}
	set, err := v.SaveSettings(r.Context(), in)
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, set)
	return nil
}

func (s *Server) voiceVoices(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceService()
	if err != nil {
		return err
	}
	list, err := v.Voices(r.Context())
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, list)
	return nil
}

// voiceTranscribe takes a recording (the request body, or a multipart
// "file") and returns {text}.
func (s *Server) voiceTranscribe(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceInUse(r)
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, 100<<20)
	name := "memo.m4a"
	body := r.Body
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		f, hdr, err := r.FormFile("file")
		if err != nil {
			return invalidErr("send the recording as the field \"file\"")
		}
		defer f.Close()
		body, name = f, hdr.Filename
	} else if n := r.URL.Query().Get("name"); n != "" {
		name = n
	}
	text, err := v.Transcribe(r.Context(), name, body)
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, map[string]string{"text": text})
	return nil
}

func (s *Server) voiceStart(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceInUse(r)
	if err != nil {
		return err
	}
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	if o.group != nil {
		return errf(409, "voice_group", "Voice mode works with one bot at a time.", "Open the bot's own thread to talk to it.")
	}
	join, err := v.Start(r.Context(), *o.bot, auth.DeviceFrom(r.Context()), r.Host)
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, join)
	return nil
}

func (s *Server) voiceWorkerConfig(w http.ResponseWriter, r *http.Request) error {
	cfg, err := s.Voice.Config(r.Context(), r.PathValue("id"))
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, cfg)
	return nil
}

// voiceWorkerTurn sends the user's words to the bot's brain and streams the
// reply. Closing the request does not stop the turn; the worker calls cancel
// for that.
func (s *Server) voiceWorkerTurn(w http.ResponseWriter, r *http.Request) error {
	return s.voiceStream(w, r, s.Voice.Turn)
}

// voiceWorkerTask hands work from a call to the bot's brain and streams it.
func (s *Server) voiceWorkerTask(w http.ResponseWriter, r *http.Request) error {
	return s.voiceStream(w, r, s.Voice.Task)
}

// voiceWorkerNews streams what background tasks brought during a call.
func (s *Server) voiceWorkerNews(w http.ResponseWriter, r *http.Request) error {
	return s.voiceStream(w, r, s.Voice.News)
}

// voiceStream answers with JSON lines (one voice.TurnEvent per line) until
// the turn ends.
func (s *Server) voiceStream(w http.ResponseWriter, r *http.Request,
	run func(ctx context.Context, id, text string, emit func(voice.TurnEvent) error) error) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	fl, _ := w.(http.Flusher)
	started := false
	enc := json.NewEncoder(w)
	err := run(r.Context(), r.PathValue("id"), in.Text, func(ev voice.TurnEvent) error {
		if !started {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(200)
			started = true
		}
		if err := enc.Encode(ev); err != nil {
			return err
		}
		if fl != nil {
			fl.Flush()
		}
		return nil
	})
	if err != nil && !started {
		return voiceErr(err)
	}
	if err != nil && r.Context().Err() == nil {
		_ = enc.Encode(voice.TurnEvent{Type: "error", Text: voiceErr(err).Error()})
	}
	return nil
}

func (s *Server) voiceWorkerTaskStop(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]bool{"cancelled": s.Voice.StopTask(r.PathValue("id"), r.PathValue("task"))})
	return nil
}

// voiceWorkerLog writes a spoken line into the bot's thread.
func (s *Server) voiceWorkerLog(w http.ResponseWriter, r *http.Request) error {
	var in voice.Line
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Voice.Log(r.Context(), r.PathValue("id"), in); err != nil {
		return voiceErr(err)
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) voiceWorkerRecall(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.Voice.Recall(r.Context(), r.PathValue("id"), in.Text)
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, map[string]string{"text": out})
	return nil
}

func (s *Server) voiceWorkerRemember(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Voice.Remember(r.Context(), r.PathValue("id"), in.Text); err != nil {
		return voiceErr(err)
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) voiceWorkerCancel(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]bool{"cancelled": s.Voice.Cancel(r.Context(), r.PathValue("id"))})
	return nil
}

func (s *Server) voiceWorkerEnd(w http.ResponseWriter, r *http.Request) error {
	s.Voice.End(r.PathValue("id"))
	w.WriteHeader(204)
	return nil
}
