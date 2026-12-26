package voice

import (
	"bytes"
	"context"
	"errors"
	"time"

	"acorn/internal/httpx"
)

// tryText is said and written down by a test.
const tryText = "Hello, this is a test of your voice settings."

// TryHalf is how one side of a test went.
type TryHalf struct {
	Provider SpeechProvider `json:"provider"`
	OK       bool           `json:"ok"`
	Seconds  float64        `json:"seconds"`
	Message  string         `json:"message,omitempty"`
	Hint     string         `json:"hint,omitempty"`
}

// Trial is a test of the chosen providers.
type Trial struct {
	Speaking  TryHalf `json:"speaking"`
	Listening TryHalf `json:"listening"`
	// Heard is what the listening side wrote down.
	Heard string `json:"heard"`
	// Audio is what was spoken.
	Audio []byte `json:"audio,omitempty"`
}

// Try lets the speaking provider say a sentence and the listening one write
// it down. The sentence is English, whatever language is set.
func (s *Service) Try(ctx context.Context) (Trial, error) {
	set, err := s.Settings(ctx)
	if err != nil {
		return Trial{}, err
	}
	set.Language, set.SecondLanguage = "", ""
	out := Trial{Speaking: TryHalf{Provider: set.SpeakWith}, Listening: TryHalf{Provider: set.ListenWith}}
	var sound Speech
	out.Speaking.run(func() (err error) { sound, err = s.speak(ctx, set, tryText); return err })
	if !out.Speaking.OK {
		out.Listening.Message = "Not tested, because there was nothing to listen to."
		return out, ctx.Err()
	}
	out.Audio = sound.Audio
	name := "test.mp3"
	if sound.Type == "audio/wav" {
		name = "test.wav"
	}
	out.Listening.run(func() (err error) {
		out.Heard, err = s.writeDown(ctx, set, name, bytes.NewReader(sound.Audio), true)
		if err == nil && out.Heard == "" {
			err = httpx.Err(502, "speech_error", "It heard no words.", "Try another model.")
		}
		return err
	})
	return out, ctx.Err()
}

func (h *TryHalf) run(f func() error) {
	began := time.Now()
	err := f()
	h.OK, h.Seconds = err == nil, time.Since(began).Seconds()
	var ve *httpx.Error
	if errors.As(err, &ve) {
		h.Message, h.Hint = ve.Message, ve.Hint
	} else if err != nil {
		h.Message = err.Error()
	}
}
