package voice

import (
	"context"
	"errors"
	"fmt"

	"acorn/internal/httpx"
	"acorn/internal/native"
)

// CheckKey asks a provider of speech whether it takes its key, with a small,
// free request that goes the way of all others. ElevenLabs keys may be limited
// to some endpoints; listing one voice needs only "voices read", which voice
// mode needs anyway.
func CheckKey(ctx context.Context, rec native.ProviderRecord) error {
	var err error
	switch id := SpeechProvider(rec.ID); id {
	case ByElevenLabs:
		_, err = newElevenLabs(nil, "").askWith(ctx, rec.APIKey, shortCall, "GET", "/v2/voices?page_size=1", nil, "")
	case ByServer:
		err = endpointOf(id, rec.BaseURL, rec.APIKey).check(ctx)
	default:
		return fmt.Errorf("unknown voice provider %q", rec.ID)
	}
	var said *httpx.Error
	if errors.As(err, &said) && said.Hint != "" {
		return fmt.Errorf("%s %s", said.Message, said.Hint) // the settings show one line
	}
	return err
}
