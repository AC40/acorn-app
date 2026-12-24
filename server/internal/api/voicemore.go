package api

import (
	"net/http"
	"net/url"

	"acorn/internal/domain"
	"acorn/internal/voice"
)

// voiceSpeech reads a piece of text aloud: {text, botId?, voiceId?} → mp3.
func (s *Server) voiceSpeech(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceService()
	if err != nil {
		return err
	}
	var in struct {
		Text    string `json:"text"`
		BotID   string `json:"botId"`
		VoiceID string `json:"voiceId"`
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
	out, err := v.Speak(r.Context(), in.Text, bot, in.VoiceID)
	if err != nil {
		return voiceErr(err)
	}
	w.Header().Set("Content-Type", "audio/mpeg")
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
	writeJSON(w, 200, list)
	return nil
}

func (s *Server) voiceTermSave(w http.ResponseWriter, r *http.Request) error {
	var in voice.TermInput
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.glossary.SaveTerm(r.Context(), r.PathValue("term"), in)
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, t)
	return nil
}

func (s *Server) voiceTermDelete(w http.ResponseWriter, r *http.Request) error {
	if err := s.glossary.DeleteTerm(r.Context(), r.PathValue("term")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// --- approvals in a call (see voice/asks.go) ---

func (s *Server) voiceWorkerAsks(w http.ResponseWriter, r *http.Request) error {
	return s.voiceStream(w, r, s.Voice.WatchAsks)
}

func (s *Server) voiceWorkerNextAsk(w http.ResponseWriter, r *http.Request) error {
	ask, n, err := s.Voice.NextAsk(r.Context(), r.PathValue("id"), r.URL.Query().Get("again") == "1")
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, map[string]any{"ask": ask, "count": n})
	return nil
}

func (s *Server) voiceWorkerAnswer(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text  string      `json:"text"`
		While voice.While `json:"while"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.Voice.Answered(r.Context(), r.PathValue("id"), r.PathValue("ask"), in.Text, in.While)
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) voiceWorkerCommit(w http.ResponseWriter, r *http.Request) error {
	out, err := s.Voice.CommitAsk(r.Context(), r.PathValue("id"), r.PathValue("ask"))
	if err != nil {
		return voiceErr(err)
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) voiceWorkerLeave(w http.ResponseWriter, r *http.Request) error {
	if err := s.Voice.LeaveAsk(r.PathValue("id"), r.PathValue("ask")); err != nil {
		return voiceErr(err)
	}
	w.WriteHeader(204)
	return nil
}
