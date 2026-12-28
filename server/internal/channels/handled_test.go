package channels

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func TestADeliveredMailIsSeenAlsoWhenTheChannelStops(t *testing.T) {
	t.Parallel()
	st, err := store.Open(t.Context(), filepath.Join(storetest.Dir(t), "acorn.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Service{Deps: Deps{Store: st, Bus: events.NewBus(10)}, recs: map[string]*record{"c": {ID: "c", Kind: domain.SourceEmail, Email: &emailConfig{Move: true}}}, status: map[string]Status{}}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := s.markHandledBeforeMove(stopped, "c", "m1", "kim@example.org", "", func(e *emailConfig) { e.Unmoved = append(e.Unmoved, "m1") }); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.get("c"); !slices.Contains(r.Email.Seen, "m1") || !slices.Contains(r.Email.Unmoved, "m1") {
		t.Errorf("%+v", r.Email)
	}
}
