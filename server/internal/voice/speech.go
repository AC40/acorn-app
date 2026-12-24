package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
)

// maxSpeech is how much text one request may turn into sound. The apps read
// a long answer piece by piece.
const maxSpeech = 3000

// Speech is a piece of text as sound.
type Speech struct {
	Audio     []byte // mp3
	VoiceID   string
	VoiceName string
}

// voiceFor is the ElevenLabs voice of a bot: its own, or the one from
// Settings. Its own model, speed and language stay those from Settings.
func voiceFor(set Settings, bot *domain.Bot) Settings {
	if bot != nil && bot.Voice != nil && bot.Voice.ID != "" {
		set.VoiceID, set.VoiceName = bot.Voice.ID, bot.Voice.Name
	}
	return set
}

// Speak reads text aloud with ElevenLabs, in the voice of a bot (nil = the
// voice from Settings) or in voiceID, when that is given.
func (s *Service) Speak(ctx context.Context, text string, bot *domain.Bot, voiceID string) (Speech, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Speech{}, &Error{400, "invalid_input", "There is nothing to read.", ""}
	}
	if utf8.RuneCountInString(text) > maxSpeech {
		return Speech{}, &Error{400, "invalid_input", "That is too much text for one piece.", "Send at most 3000 characters."}
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return Speech{}, err
	}
	set = voiceFor(set, bot)
	if voiceID != "" {
		if len(voiceID) > 64 || strings.ContainsAny(voiceID, "/?# ") {
			return Speech{}, &Error{400, "invalid_input", "That voice id is not valid.", "Pick a voice from the list."}
		}
		set.VoiceID, set.VoiceName = voiceID, ""
	}
	terms, err := s.Terms(ctx)
	if err != nil {
		return Speech{}, err
	}
	in := map[string]any{"text": Pronounce(text, terms), "model_id": set.Model}
	if set.Language != "" && set.Model != "eleven_multilingual_v2" { // that model takes no language
		in["language_code"] = set.Language
	}
	raw, _ := json.Marshal(in)
	audio, err := s.elevenLabs(ctx, "POST", "/v1/text-to-speech/"+set.VoiceID+"?output_format=mp3_44100_128", bytes.NewReader(raw), "application/json")
	if err != nil {
		return Speech{}, err
	}
	return Speech{Audio: audio, VoiceID: set.VoiceID, VoiceName: set.VoiceName}, nil
}
