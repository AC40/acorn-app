package api

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"

	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/features"
	"acorn/internal/httpx"
	"acorn/internal/voice"
)

// Voice mode (see internal/voice and docs/PROTOCOL.md "Voice").
func (s *Server) voiceRoutes() {
	s.device("GET /api/voice", s.voiceInfo)
	s.device("PATCH /api/voice/settings", s.voiceSettings)
	s.device("GET /api/voice/voices", s.voiceVoices)
	s.device("POST /api/voice/transcribe", s.voiceTranscribe)
	s.device("POST /api/voice/speech", s.voiceSpeech)
	s.device("GET /api/voice/server", s.voiceServer)
	s.device("POST /api/voice/test", s.voiceTest)
	s.device("POST /api/voice/print", s.voiceTeach)
	s.device("DELETE /api/voice/print", s.voiceForget)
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
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/usage", s.voiceWorkerUsage)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/tasks", s.voiceWorkerTask)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/news", s.voiceWorkerNews)
	s.voiceWorker("DELETE /api/internal/voice/sessions/{id}/tasks/{task}", s.voiceWorkerTaskStop)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/recall", s.voiceWorkerRecall)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/remember", s.voiceWorkerRemember)
	s.voiceWorker("DELETE /api/internal/voice/sessions/{id}", s.voiceWorkerEnd)
	s.voiceWorker("GET /api/internal/voice/sessions/{id}/openai/{$}", s.voiceWorkerSpeechWarm)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/openai/audio/speech", s.voiceWorkerSpeech)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks", s.voiceWorkerAsks)
	s.voiceWorker("GET /api/internal/voice/sessions/{id}/asks/next", s.voiceWorkerNextAsk)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks/{ask}/answer", s.voiceWorkerAnswer)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks/{ask}/commit", s.voiceWorkerCommit)
	s.voiceWorker("POST /api/internal/voice/sessions/{id}/asks/{ask}/leave", s.voiceWorkerLeave)
}

func (s *Server) voiceService() (*voice.Service, error) {
	if s.Voice == nil {
		return nil, errNotConfigured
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

func (s *Server) voiceWorker(pattern string, h httpx.HandlerFunc) {
	s.public(pattern, func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.voiceService()
		if err != nil {
			return err
		}
		tok := bearer(r)
		if tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(v.WorkerSecret())) != 1 {
			return httpx.Err(401, "unauthorized", "Invalid voice worker secret.", "")
		}
		r, done := s.untilStop(r) // some of them stream for as long as the call
		defer done()
		return h(w, r)
	})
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
	httpx.Write(w, 200, map[string]any{"status": v.Status(r.Context()), "settings": set, "models": voice.Models, "talkers": v.TalkerChoices(r.Context()),
		"followsTalk": v.FollowsTalk(r.Context()), "providers": v.Providers(r.Context()), "voicePrint": v.PrintInfo(r.Context())})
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
		return err
	}
	httpx.Write(w, 200, set)
	return nil
}

func (s *Server) voiceVoices(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceService()
	if err != nil {
		return err
	}
	list, err := v.VoicesOf(r.Context(), r.URL.Query().Get("provider"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, list)
	return nil
}

// voiceTranscribe takes a recording (the request body) and returns {text}.
func (s *Server) voiceTranscribe(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceInUse(r)
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, 100<<20)
	name := cmp.Or(r.URL.Query().Get("name"), "memo.m4a")
	text, err := v.Transcribe(r.Context(), name, r.Body)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]string{"text": text})
	return nil
}

// voiceSpeech reads a piece of text aloud: {text, botId?, provider?, voiceId?}
// → mp3 or wav.
func (s *Server) voiceSpeech(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceInUse(r)
	if err != nil {
		return err
	}
	var in struct {
		Text    string `json:"text"`
		BotID   string `json:"botId"`
		VoiceID string `json:"voiceId"`
		// Provider is whose voice VoiceID is ("" = ElevenLabs).
		Provider string `json:"provider"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	var bot *domain.Bot
	if in.BotID != "" {
		// A deleted bot has no voice of its own any more; its words still read.
		if b, err := s.Store.Bot(r.Context(), in.BotID); err == nil {
			bot = &b
		}
	}
	out, err := v.Speak(r.Context(), in.Text, bot, in.Provider, in.VoiceID)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", out.Type)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Acorn-Voice", url.PathEscape(out.VoiceName))
	_, err = w.Write(out.Audio)
	return err
}

func (s *Server) voiceTerms(w http.ResponseWriter, r *http.Request) error {
	list, err := s.glossary.Terms(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, list)
	return nil
}

func (s *Server) voiceTermSave(w http.ResponseWriter, r *http.Request) error {
	var in voice.TermInput
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.glossary.SaveTerm(r.Context(), r.PathValue("term"), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, t)
	return nil
}

func (s *Server) voiceTermDelete(w http.ResponseWriter, r *http.Request) error {
	if err := s.glossary.DeleteTerm(r.Context(), r.PathValue("term")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) voiceStart(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceInUse(r)
	if err != nil {
		return err
	}
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	chat, ok := th.(botThread)
	if !ok {
		return httpx.Err(409, "voice_group", "Voice mode works with one bot at a time.", "Open the bot's own thread to talk to it.")
	}
	join, err := v.Start(r.Context(), chat.bot, auth.DeviceFrom(r.Context()), r.Host)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, join)
	return nil
}

func (s *Server) voiceWorkerConfig(w http.ResponseWriter, r *http.Request) error {
	cfg, err := s.Voice.Config(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, cfg)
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
	return s.voiceStream(w, r, func(ctx context.Context, id, _ string, emit func(voice.TurnEvent) error) error {
		return s.Voice.News(ctx, id, emit)
	})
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
		return err
	}
	if err != nil && r.Context().Err() == nil {
		_ = enc.Encode(voice.TurnEvent{Type: voice.EventError, Text: err.Error()})
	}
	return nil
}

func (s *Server) voiceWorkerTaskStop(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, map[string]bool{"cancelled": s.Voice.StopTask(r.PathValue("id"), r.PathValue("task"))})
	return nil
}

// voiceWorkerLog writes a spoken line into the bot's thread.
func (s *Server) voiceWorkerLog(w http.ResponseWriter, r *http.Request) error {
	var in voice.Line
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Voice.Log(r.Context(), r.PathValue("id"), in); err != nil {
		return err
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
		return err
	}
	httpx.Write(w, 200, map[string]string{"text": out})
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
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) voiceWorkerCancel(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, map[string]bool{"cancelled": s.Voice.Cancel(r.Context(), r.PathValue("id"))})
	return nil
}

func (s *Server) voiceWorkerEnd(w http.ResponseWriter, r *http.Request) error {
	s.Voice.End(r.PathValue("id"))
	w.WriteHeader(204)
	return nil
}
