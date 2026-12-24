package meetings

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestAnAddressThatDoesNotAnswerIsSaidPlainly(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"http://127.0.0.1:1/x.ics":               "does not answer",
		"http://nothing-here.invalid/s3cr3t.ics": "no server at this address",
	} {
		_, _, err := readFeed(context.Background(), address, time.Now(), time.Now(), time.UTC)
		if err == nil || !strings.Contains(err.Error(), want) && !strings.Contains(err.Error(), "does not answer") || strings.Contains(err.Error(), "dial") || strings.Contains(err.Error(), "s3cr3t") {
			t.Fatal(address, err)
		}
	}
}

func TestABotHearsWhetherThereIsATranscript(t *testing.T) {
	t.Parallel()
	m := domain.Meeting{State: domain.MeetingDone, Transcript: domain.MeetingTranscript{State: domain.PartFailed, Problem: &domain.Problem{Message: "No key."}}}
	if got := transcriptWords(m); got != "There is no transcript: No key." {
		t.Fatal(got)
	}
	m.Transcript.Segments = 3
	if got := transcriptWords(m); !strings.Contains(got, "is there") {
		t.Fatal(got)
	}
}
