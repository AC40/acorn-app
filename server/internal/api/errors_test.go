package api

import (
	"errors"
	"fmt"
	"net/http"
	"syscall"
	"testing"

	"acorn/internal/httpx"
)

// A file of more than 512 MB is too slow for a test over HTTP, and a full disk
// cannot be made here. So this looks at the errors that come of them.
func TestOnlyABodyOverItsLimitIsTooLarge(t *testing.T) {
	large := fmt.Errorf("copy: %w", &http.MaxBytesError{Limit: MaxFileWrite})
	var e *httpx.Error
	if err := inWords(large); !errors.As(err, &e) || e.Status != 413 || e.Code != "too_large" || e.Message != "The request is larger than 512 MB." {
		t.Errorf("a file over the limit: %v", err)
	}
	words := httpx.Err(413, "too_large", "This PDF is too large.", "")
	if err := tooLarge(large, words); err != words {
		t.Errorf("a PDF over the limit: %v", err)
	}
	full := fmt.Errorf("write: %w", syscall.ENOSPC)
	if err := inWords(tooLarge(full, words)); err != full {
		t.Errorf("a full disk: %v", err)
	}
}
