package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// elevenLabsURL can be changed by tests, and by ACORN_ELEVENLABS_URL (the
// address the voice worker uses, which ends in /v1).
var elevenLabsURL = elevenLabsAddress(os.Getenv("ACORN_ELEVENLABS_URL"))

func elevenLabsAddress(env string) string {
	if env == "" {
		return "https://api.elevenlabs.io"
	}
	return strings.TrimSuffix(strings.TrimRight(env, "/"), "/v1")
}

var httpClient = &http.Client{Timeout: 2 * time.Minute}

// Voice is an ElevenLabs voice for the picker.
type Voice struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Category    string            `json:"category"` // premade, cloned, generated, professional
	Description *string           `json:"description"`
	PreviewURL  *string           `json:"previewUrl"`
	Labels      map[string]string `json:"labels"`
}

func (s *Service) elevenLabs(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	key, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, &Error{409, "voice_needs_key", "Voice mode needs an ElevenLabs key.", "Add it in Settings › Voice."}
	}
	return askElevenLabs(ctx, httpClient, key, method, path, body, contentType)
}

// askElevenLabs sends one request and turns a refusal into words.
func askElevenLabs(ctx context.Context, client *http.Client, key, method, path string, body io.Reader, contentType string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, elevenLabsURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("xi-api-key", key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, &Error{502, "elevenlabs_unreachable", "ElevenLabs could not be reached.", err.Error()}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode != 200 {
		var e struct {
			Detail struct {
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"detail"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := strings.TrimSpace(e.Detail.Message)
		if msg == "" {
			msg = fmt.Sprintf("ElevenLabs answered %d.", res.StatusCode)
		}
		hint := ""
		if e.Detail.Status == "missing_permissions" {
			hint = "Give the key this permission on elevenlabs.io › API keys, or make a new key."
		}
		code := "elevenlabs_error"
		if e.Detail.Status == "quota_exceeded" || res.StatusCode == http.StatusPaymentRequired {
			code, msg, hint = "elevenlabs_quota", "The ElevenLabs account has no credits left.", "Add credits on elevenlabs.io, or use the voice of your device."
		} else if res.StatusCode == http.StatusUnauthorized && hint == "" {
			code, hint = "elevenlabs_key", "Check the ElevenLabs key in Settings › Voice."
		}
		return nil, &Error{502, code, msg, hint}
	}
	return raw, nil
}

// Voices lists the voices of the ElevenLabs account (its own and premade).
func (s *Service) Voices(ctx context.Context) ([]Voice, error) {
	var out []Voice
	token := ""
	for page := 0; page < 5; page++ {
		path := "/v2/voices?page_size=100&include_total_count=false"
		if token != "" {
			path += "&next_page_token=" + token
		}
		raw, err := s.elevenLabs(ctx, "GET", path, nil, "")
		if err != nil {
			return nil, err
		}
		var res struct {
			Voices []struct {
				VoiceID     string            `json:"voice_id"`
				Name        string            `json:"name"`
				Category    string            `json:"category"`
				Description *string           `json:"description"`
				PreviewURL  *string           `json:"preview_url"`
				Labels      map[string]string `json:"labels"`
			} `json:"voices"`
			HasMore       bool   `json:"has_more"`
			NextPageToken string `json:"next_page_token"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, err
		}
		for _, v := range res.Voices {
			if v.Labels == nil {
				v.Labels = map[string]string{}
			}
			out = append(out, Voice{ID: v.VoiceID, Name: v.Name, Category: v.Category, Description: v.Description, PreviewURL: v.PreviewURL, Labels: v.Labels})
		}
		if !res.HasMore || res.NextPageToken == "" {
			break
		}
		token = res.NextPageToken
	}
	// The user's own voices first, then by name.
	rank := func(c string) int {
		if c == "premade" {
			return 1
		}
		return 0
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i].Category) != rank(out[j].Category) {
			return rank(out[i].Category) < rank(out[j].Category)
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	if out == nil {
		out = []Voice{}
	}
	return out, nil
}

// Transcribe turns a recording into text with ElevenLabs Scribe (voice
// memos sent in voice mode).
func (s *Service) Transcribe(ctx context.Context, name string, audio io.Reader) (string, error) {
	set, err := s.Settings(ctx)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model_id", "scribe_v1")
	_ = mw.WriteField("tag_audio_events", "false")
	if set.Language != "" {
		_ = mw.WriteField("language_code", set.Language)
	}
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(fw, io.LimitReader(audio, 100<<20)); err != nil {
		return "", err
	}
	_ = mw.Close()
	raw, err := s.elevenLabs(ctx, "POST", "/v1/speech-to-text", &body, mw.FormDataContentType())
	if err != nil {
		return "", err
	}
	var res struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	terms, err := s.Terms(ctx)
	if err != nil {
		return "", err
	}
	return Correct(strings.TrimSpace(res.Text), terms), nil
}

// SetElevenLabsURL points the service at a stand-in (tests, the voice lab)
// and returns how to undo it.
func SetElevenLabsURL(u string) func() {
	old := elevenLabsURL
	elevenLabsURL = u
	return func() { elevenLabsURL = old }
}
