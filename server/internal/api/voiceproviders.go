package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"acorn/internal/httpx"
)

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

func (s *Server) voiceWorkerSpeech(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Input string `json:"input"`
	}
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
			return httpx.Err(http.StatusPaymentRequired, e.Code, e.Message, e.Hint)
		}
		return err
	}
	if err != nil && r.Context().Err() == nil {
		breakOffAnswer()
	}
	return nil
}

func (s *Server) voiceWorkerSpeechWarm(w http.ResponseWriter, r *http.Request) error {
	if err := s.Voice.WarmSpeech(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
