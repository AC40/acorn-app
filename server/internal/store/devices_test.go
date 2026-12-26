package store

import (
	"context"
	"errors"
	"testing"
)

func TestTokenHashOfAnUnknownDevice(t *testing.T) {
	if _, err := openTest(t).DeviceTokenHash(context.Background(), "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("%v", err)
	}
}
