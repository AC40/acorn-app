package routines

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/appevents"
)

// A run is told the time of an event as the user's clock shows it.
func TestEventTimeIsLocal(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 23, 9, 5, 0, 0, time.UTC)
	text, _ := eventContext(context.Background(), loc, "b", []appevents.Event{{Title: "Offer", At: at}}, 0)
	if !strings.Contains(text, "Time: 2026-12-23 10:05 Europe/Berlin") {
		t.Fatal(text)
	}
}
