package native

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ElevenLabsBaseURL is the ElevenLabs API (a record's BaseURL overrides it).
const ElevenLabsBaseURL = "https://api.elevenlabs.io"

// CheckVoiceKey checks a voice provider's key with a small, free request.
// ElevenLabs keys may be limited to some endpoints; listing one voice needs
// only "voices read", which voice mode needs anyway.
func CheckVoiceKey(ctx context.Context, client *http.Client, rec ProviderRecord) error {
	if rec.Kind != KindElevenLabs {
		return fmt.Errorf("unknown voice provider %q", rec.Kind)
	}
	if client == nil {
		client = http.DefaultClient
	}
	base := rec.BaseURL
	if base == "" {
		base = ElevenLabsBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/v2/voices?page_size=1", nil)
	if err != nil {
		return err
	}
	req.Header.Set("xi-api-key", rec.APIKey)
	res, err := client.Do(req)
	if err != nil {
		return errors.New("ElevenLabs could not be reached: " + err.Error())
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
	switch {
	case res.StatusCode == 200:
		return nil
	case res.StatusCode == 401:
		if strings.Contains(string(body), "missing_permissions") {
			return errors.New("the key may not read voices; turn on \"Voices: read\" for it on elevenlabs.io")
		}
		return errors.New("ElevenLabs did not accept the key")
	default:
		return fmt.Errorf("ElevenLabs answered %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
}
