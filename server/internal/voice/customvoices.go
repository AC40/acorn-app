package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

const (
	customVoicesKey  = "voice_custom_voices"
	maxCustomVoices  = 50
	CategoryLibrary  = "library"
	codeVoiceUnknown = "voice_unknown"
)

var elevenLabsVoiceID = regexp.MustCompile(`^[A-Za-z0-9]{20}$`)

func voiceIDIn(pasted string) (string, error) {
	pasted = strings.TrimSpace(pasted)
	if elevenLabsVoiceID.MatchString(pasted) {
		return pasted, nil
	}
	if link, err := url.Parse(pasted); err == nil && link.Host != "" {
		for _, name := range []string{"voiceId", "voice_id"} {
			if id := link.Query().Get(name); elevenLabsVoiceID.MatchString(id) {
				return id, nil
			}
		}
		parts := strings.Split(strings.Trim(link.Path, "/"), "/")
		slices.Reverse(parts)
		for _, part := range parts {
			if elevenLabsVoiceID.MatchString(part) {
				return part, nil
			}
		}
	}
	return "", httpx.Invalid("That is not a voice ID or a link to a voice.", "Copy the ID of the voice on elevenlabs.io and paste it here.")
}

func (s *Service) customVoices(ctx context.Context) ([]Voice, error) {
	raw, err := s.d.Store.Setting(ctx, customVoicesKey)
	if err != nil || raw == "" {
		return nil, err
	}
	var out []Voice
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("read the custom voices: %w", err)
	}
	return out, nil
}

func (s *Service) AddVoice(ctx context.Context, pasted string) (Voice, error) {
	id, err := voiceIDIn(pasted)
	if err != nil {
		return Voice{}, err
	}
	known, err := s.Voices(ctx)
	if err != nil {
		return Voice{}, err
	}
	if i := slices.IndexFunc(known, func(v Voice) bool { return v.ID == id }); i >= 0 {
		return known[i], nil
	}
	found, err := s.libraryVoice(ctx, id)
	if err != nil {
		return Voice{}, err
	}
	s.setMu.Lock()
	defer s.setMu.Unlock()
	custom, err := s.customVoices(ctx)
	if err != nil {
		return Voice{}, err
	}
	if len(custom) >= maxCustomVoices {
		return Voice{}, httpx.Invalid(fmt.Sprintf("There are %d custom voices already.", maxCustomVoices), "Remove one first.")
	}
	custom = append(custom, found)
	return found, s.d.Store.SetSetting(ctx, customVoicesKey, string(domain.MustJSON(custom)))
}

func (s *Service) RemoveVoice(ctx context.Context, id string) error {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	custom, err := s.customVoices(ctx)
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(slices.Clone(custom), func(v Voice) bool { return v.ID == id })
	if len(kept) == len(custom) {
		return httpx.Err(404, "not_found", "There is no custom voice with this ID.", "")
	}
	return s.d.Store.SetSetting(ctx, customVoicesKey, string(domain.MustJSON(kept)))
}

func (s *Service) libraryVoice(ctx context.Context, id string) (Voice, error) {
	raw, err := s.eleven.ask(ctx, shortCall, "GET", "/v1/shared-voices?page_size=10&search="+url.QueryEscape(id), nil, "")
	if err != nil {
		return Voice{}, err
	}
	var res struct {
		Voices []struct {
			VoiceID     string  `json:"voice_id"`
			Name        string  `json:"name"`
			Description *string `json:"description"`
			PreviewURL  *string `json:"preview_url"`
			Accent      string  `json:"accent"`
			Gender      string  `json:"gender"`
			Age         string  `json:"age"`
			Descriptive string  `json:"descriptive"`
			Language    string  `json:"language"`
			UseCase     string  `json:"use_case"`
		} `json:"voices"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return Voice{}, err
	}
	for _, v := range res.Voices {
		if v.VoiceID != id {
			continue
		}
		labels := map[string]string{}
		for name, value := range map[string]string{"accent": v.Accent, "gender": v.Gender, "age": v.Age, "descriptive": v.Descriptive, "language": v.Language, "use_case": v.UseCase} {
			if value != "" {
				labels[name] = value
			}
		}
		return Voice{ID: v.VoiceID, Name: v.Name, Category: CategoryLibrary, Description: v.Description, PreviewURL: v.PreviewURL, Labels: labels}, nil
	}
	return Voice{}, httpx.Err(404, codeVoiceUnknown, "ElevenLabs has no public voice with this ID.", "Check the ID. A private voice of another account does not work.")
}
