package outside

import (
	"context"
	"slices"
	"testing"
)

func TestSendersOfAnEvent(t *testing.T) {
	inner := Wrap(context.Background(), Source{Label: FromSenders([]string{"anna@x.example"})}, "x")
	text := "This event started the run:\n" + Wrap(context.Background(), Source{Label: FromSenders([]string{"eve@x.example", "Bob@x.example"})}, inner)
	if got := Senders([]string{"Mail of me@x.example", FirstLabel(text)}); !slices.Equal(got, []string{"eve@x.example", "bob@x.example"}) {
		t.Fatal(got)
	}
	if got := FirstLabel("A line\nanother\n" + inner); got != "" {
		t.Fatal(got)
	}
}
