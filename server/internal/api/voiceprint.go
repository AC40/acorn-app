package api

import (
	"net/http"

	"acorn/internal/httpx"
)

// voiceTeach makes the user's voice print of a recording (the request body).
func (s *Server) voiceTeach(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceInUse(r)
	if err != nil {
		return err
	}
	sound, err := readBody(r, 32<<20)
	if err != nil {
		return tooLarge(err, httpx.Err(413, "voice_print_unreadable", "The recording is too long.", "Speak for about 20 seconds."))
	}
	if len(sound) == 0 {
		return invalidErr("send the recording as the body")
	}
	out, err := v.TeachVoice(r.Context(), sound)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}

// voiceForget deletes the voice print, also while voice is turned off.
func (s *Server) voiceForget(w http.ResponseWriter, r *http.Request) error {
	v, err := s.voiceService()
	if err != nil {
		return err
	}
	if err := v.ForgetVoice(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
