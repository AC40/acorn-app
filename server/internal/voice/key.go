package voice

import (
	"context"
	"errors"
	"fmt"

	"acorn/internal/httpx"
	"acorn/internal/native"
)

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
		return fmt.Errorf("%s %s", said.Message, said.Hint)
	}
	return err
}
