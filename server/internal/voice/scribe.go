package voice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"strconv"
	"strings"

	"acorn/internal/store"
)

// ScribeModel writes recordings down.
const ScribeModel = "scribe_v3"

// Scribe writes speech down with ElevenLabs. It needs only the key of the
// voice settings, not voice mode.
type Scribe struct {
	eleven *elevenLabs
	terms  *Glossary
}

// NewScribe returns a Scribe.
func NewScribe(st *store.Store) *Scribe {
	return &Scribe{eleven: newElevenLabs(st, ""), terms: NewGlossary(st)}
}

// ScribeRequest is a recording.
type ScribeRequest struct {
	// Bare leaves the glossary out: what the model hears by itself.
	Bare  bool
	Name  string
	Audio io.Reader
	// Diarize tells the speakers apart; Speakers is the most there can be
	// (0 = not known).
	Diarize  bool
	Speakers int
	Language string // "" = detect
	// Names are words that are likely to come up.
	Names []string
}

// ScribeWord is a word with its place in seconds.
type ScribeWord struct {
	Text    string  `json:"text"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Type    string  `json:"type"` // word, spacing, audio_event
	Speaker string  `json:"speaker_id"`
}

// ScribeResult is what was said.
type ScribeResult struct {
	Text     string       `json:"text"`
	Language string       `json:"language_code"`
	Words    []ScribeWord `json:"words"`
}

// Ready reports whether there is a key.
func (s *Scribe) Ready(ctx context.Context) bool {
	k, err := s.eleven.key(ctx)
	return err == nil && k != ""
}

// Write writes a recording down. The audio is streamed, never held.
func (s *Scribe) Write(ctx context.Context, r ScribeRequest) (ScribeResult, error) {
	var out ScribeResult
	var terms []Term
	if !r.Bare {
		var err error
		if terms, err = s.terms.Terms(ctx); err != nil {
			return out, err
		}
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			fields := [][2]string{{"model_id", ScribeModel}, {"tag_audio_events", "false"}, {"timestamps_granularity", "word"}, {"diarize", strconv.FormatBool(r.Diarize)}}
			if r.Language != "" {
				fields = append(fields, [2]string{"language_code", r.Language})
			}
			if r.Diarize && r.Speakers > 0 && r.Speakers <= 32 {
				fields = append(fields, [2]string{"num_speakers", strconv.Itoa(r.Speakers)})
			}
			seen := map[string]bool{}
			add := func(w string) {
				w = strings.Join(strings.Fields(strings.NewReplacer("<", " ", ">", " ", "{", " ", "}", " ", "[", " ", "]", " ", "\\", " ").Replace(w)), " ")
				if w != "" && len(w) < 50 && strings.Count(w, " ") < 5 && !seen[w] && len(seen) < 100 {
					seen[w] = true
					fields = append(fields, [2]string{"keyterms", w})
				}
			}
			for _, t := range terms {
				add(t.Term)
			}
			for _, n := range r.Names {
				add(n)
			}
			for _, f := range fields {
				if err := mw.WriteField(f[0], f[1]); err != nil {
					return err
				}
			}
			fw, err := mw.CreateFormFile("file", r.Name)
			if err != nil {
				return err
			}
			if _, err := io.Copy(fw, r.Audio); err != nil {
				return err
			}
			return mw.Close()
		}()
		pw.CloseWithError(err)
	}()
	raw, err := s.eleven.ask(ctx, longCall, "POST", "/v1/speech-to-text", pr, mw.FormDataContentType())
	pr.CloseWithError(errors.New("the request is over"))
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	out.Text = Correct(strings.TrimSpace(out.Text), terms)
	return out, nil
}

// Transcribe writes a voice memo down, in the language of the voice settings
// and with the provider that listens.
func (s *Service) Transcribe(ctx context.Context, name string, audio io.Reader) (string, error) {
	set, err := s.Settings(ctx)
	if err != nil {
		return "", err
	}
	return s.writeDown(ctx, set, name, audio, false)
}

// writeDown is what a recording says. bare leaves the glossary out.
func (s *Service) writeDown(ctx context.Context, set Settings, name string, audio io.Reader, bare bool) (string, error) {
	if set.ListenWith == ByElevenLabs {
		res, err := s.scribe.Write(ctx, ScribeRequest{Name: name, Audio: audio, Language: set.only(), Bare: bare})
		return res.Text, err
	}
	var terms []Term
	if !bare {
		var err error
		if terms, err = s.Terms(ctx); err != nil {
			return "", err
		}
	}
	e, err := reach(ctx, s.d.Store, set.ListenWith)
	if err != nil {
		return "", err
	}
	if set, err = s.withServerDefaults(ctx, set); err != nil {
		return "", err
	}
	text, err := e.writeDown(ctx, set, terms, name, audio)
	return Correct(text, terms), err
}
