package voice

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

// elevenLabs is the user's ElevenLabs account.
type elevenLabs struct {
	store *store.Store
	url   string // without the /v1 at the end
}

// newElevenLabs returns the account whose key is in st. An empty url means
// ACORN_ELEVENLABS_URL (the address the voice worker uses, which ends in
// /v1), else the real one.
func newElevenLabs(st *store.Store, url string) *elevenLabs {
	if url = cmp.Or(url, os.Getenv("ACORN_ELEVENLABS_URL")); url == "" {
		url = "https://api.elevenlabs.io"
	}
	return &elevenLabs{store: st, url: strings.TrimSuffix(strings.TrimRight(url, "/"), "/v1")}
}

// key returns the key ("" when there is none or it is off).
func (e *elevenLabs) key(ctx context.Context) (string, error) {
	p, err := e.store.Provider(ctx, domain.ProviderElevenLabs)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil || !p.Enabled {
		return "", err
	}
	return e.store.ProviderKey(ctx, domain.ProviderElevenLabs)
}

// needKey is key with an error for the user when there is none.
func (e *elevenLabs) needKey(ctx context.Context) (string, error) {
	key, err := e.key(ctx)
	if err == nil && key == "" {
		err = httpx.Err(409, codeNeedsKey, "There is no ElevenLabs key.", "Add it in Settings › Voice.")
	}
	return key, err
}

// Voice is an ElevenLabs voice for the picker.
type Voice struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Category    string            `json:"category"` // premade, cloned, generated, professional
	Description *string           `json:"description"`
	PreviewURL  *string           `json:"previewUrl"`
	Labels      map[string]string `json:"labels"`
}

// ask sends one request with the user's key.
func (e *elevenLabs) ask(ctx context.Context, limit time.Duration, method, path string, body io.Reader, contentType string) ([]byte, error) {
	key, err := e.needKey(ctx)
	if err != nil {
		return nil, err
	}
	return e.askWith(ctx, key, limit, method, path, body, contentType)
}

// askWith sends one request and turns a refusal into words.
func (e *elevenLabs) askWith(ctx context.Context, key string, limit time.Duration, method, path string, body io.Reader, contentType string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, e.url+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("xi-api-key", key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	unreachable := func(err error) error {
		return httpx.Err(502, "elevenlabs_unreachable", "ElevenLabs could not be reached.", err.Error())
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, unreachable(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, unreachable(err)
	}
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
		return nil, httpx.Err(502, code, msg, hint)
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
		raw, err := s.eleven.ask(ctx, shortCall, "GET", path, nil, "")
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
