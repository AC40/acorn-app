package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

// maxSpeech is how much text one request may turn into sound. The apps read
// a long answer piece by piece.
const maxSpeech = 3000

// Speech is a piece of text as sound.
type Speech struct {
	Audio     []byte
	Type      string // of Audio: "audio/mpeg" or "audio/wav"
	VoiceID   string
	VoiceName string
}

// voiceFor is the voice of a bot: its own, or the one from Settings. Its own
// model, speed and language stay those from Settings, and so does the
// provider: a voice of another one is left aside.
func voiceFor(set Settings, bot *domain.Bot) Settings {
	if bot == nil || bot.Voice == nil || bot.Voice.ID == "" {
		return set
	}
	if by, err := speechProvider(bot.Voice.Provider); err != nil || by != set.SpeakWith {
		return set
	}
	return set.withVoice(bot.Voice.ID, bot.Voice.Name)
}

// Speak reads text aloud, in the voice of a bot (nil = the voice from
// Settings) or in voiceID of provider, when that is given.
func (s *Service) Speak(ctx context.Context, text string, bot *domain.Bot, provider, voiceID string) (Speech, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Speech{}, httpx.Invalid("There is nothing to read.", "")
	}
	if utf8.RuneCountInString(text) > maxSpeech {
		return Speech{}, httpx.Invalid("That is too much text for one piece.", "Send at most 3000 characters.")
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return Speech{}, err
	}
	set = voiceFor(set, bot)
	if voiceID != "" {
		if err := validVoice(voiceID); err != nil {
			return Speech{}, err
		}
		if set.SpeakWith, err = speechProvider(provider); err != nil {
			return Speech{}, err
		}
		set = set.withVoice(voiceID, "")
	}
	terms, err := s.Terms(ctx)
	if err != nil {
		return Speech{}, err
	}
	return s.speak(ctx, set, Pronounce(text, terms))
}

// speak makes the sound with the provider in set.
func (s *Service) speak(ctx context.Context, set Settings, text string) (Speech, error) {
	if set.SpeakWith != ByElevenLabs {
		return s.speakElsewhere(ctx, set, text)
	}
	in := map[string]any{"text": text, "model_id": set.Model}
	if l := set.only(); l != "" && set.Model != "eleven_multilingual_v2" { // that model takes no language
		in["language_code"] = l
	}
	raw, _ := json.Marshal(in)
	audio, err := s.eleven.ask(ctx, shortCall, "POST", "/v1/text-to-speech/"+set.VoiceID+"?output_format=mp3_44100_128", bytes.NewReader(raw), "application/json")
	if err != nil {
		return Speech{}, err
	}
	return Speech{Audio: audio, Type: "audio/mpeg", VoiceID: set.VoiceID, VoiceName: set.VoiceName}, nil
}

func (s *Service) speakElsewhere(ctx context.Context, set Settings, text string) (Speech, error) {
	e, err := reach(ctx, s.d.Store, set.SpeakWith)
	if err != nil {
		return Speech{}, err
	}
	out := Speech{Type: "audio/mpeg"}
	if set.SpeakWith == ByServer {
		if set, err = s.withServerDefaults(ctx, set); err != nil {
			return Speech{}, err
		}
		out.Audio, err = e.serverSpeaks(ctx, set, text, "mp3")
	} else {
		var l lines
		defer l.close()
		var pcm []byte
		_, err = e.openAISpeaks(ctx, &l, set, text, func(b []byte) error { pcm = append(pcm, b...); return nil })
		out.Audio, out.Type = wav(pcm, openAIRate), "audio/wav"
	}
	if err != nil {
		return Speech{}, err
	}
	out.VoiceID, out.VoiceName = set.voice()
	return out, nil
}
