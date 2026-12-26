package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"acorn/internal/httpx"
)

// Providers of speech besides ElevenLabs (see voice/providers.go).

// voiceServer lists the models of the user's own speech server.
func (s *Server) voiceServer(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceService()
	if err != nil {
		return err
	}
	out, err := v.ServerModels(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}

// voiceTest lets the chosen providers say a sentence and write it down.
func (s *Server) voiceTest(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceInUse(r)
	if err != nil {
		return err
	}
	out, err := v.Try(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}

// voiceWorkerSpeech speaks with OpenAI for the worker. Request and answer are
// those of OpenAI's own POST /audio/speech with stream_format "sse".
func (s *Server) voiceWorkerSpeech(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Input string `json:"input"`
	}
	// OpenAI's client sends more fields than this needs.
	if err := decode(r, &in); err != nil {
		return err
	}
	started := false
	err := s.Voice.OpenAISpeech(r.Context(), r.PathValue("id"), in.Input, func(ev any) error {
		if !started {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			started = true
		}
		raw, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(append([]byte("data: "), raw...), "\n\n"...)); err != nil {
			return err
		}
		return http.NewResponseController(w).Flush()
	})
	if err != nil && !started {
		var e *httpx.Error
		if errors.As(err, &e) && e.Code == "speech_quota" {
			return httpx.Err(http.StatusPaymentRequired, e.Code, e.Message, e.Hint) // the worker tells the user
		}
		return err
	}
	if err != nil && r.Context().Err() == nil {
		panic(http.ErrAbortHandler) // half a sentence: the worker must not take it for all
	}
	return nil
}

// voiceWorkerSpeechWarm opens the connection to OpenAI before the first
// words. LiveKit's client asks for "/" to warm up.
func (s *Server) voiceWorkerSpeechWarm(w http.ResponseWriter, r *http.Request) error {
	if err := s.Voice.WarmSpeech(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
