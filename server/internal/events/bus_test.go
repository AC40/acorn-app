package events

import (
	"errors"
	"math"
	"testing"
)

func seqs(evs []Event) (out []int64) {
	for _, e := range evs {
		out = append(out, e.Seq)
	}
	return out
}

// A client that was away gets exactly what it missed, or is told to load
// everything again; never a gap that nobody notices.
func TestSubscribeResumes(t *testing.T) {
	b := NewBus(4)
	for i := range 10 {
		b.Publish("x", i)
	}
	for _, c := range []struct {
		since int64
		first int64 // of the replay (0 = none)
		n     int
		ok    bool
	}{
		{0, 0, 0, true},   // a new client loads everything anyway
		{10, 0, 0, true},  // nothing missed
		{8, 9, 2, true},   // two missed
		{6, 7, 4, true},   // all that is kept
		{5, 0, 0, false},  // one more than is kept
		{11, 0, 0, false}, // a number from before the restart
	} {
		sub, replay, cur, ok := b.Subscribe(c.since, 1)
		sub.Close()
		if ok != c.ok || cur != 10 || len(replay) != c.n || (c.n > 0 && replay[0].Seq != c.first) {
			t.Errorf("since %d: %v, seq %d, ok %v", c.since, seqs(replay), cur, ok)
		}
		for i := 1; i < len(replay); i++ {
			if replay[i].Seq != replay[i-1].Seq+1 {
				t.Errorf("since %d: out of order %v", c.since, seqs(replay))
			}
		}
	}
	if NewBus(1).BootID() == b.BootID() {
		t.Error("two starts of the server look the same")
	}
}

func TestPublishKeepsTheValueOfTheMoment(t *testing.T) {
	b := NewBus(4)
	sub, _, _, _ := b.Subscribe(0, 4)
	v := map[string]string{"text": "first"}
	b.Publish("x", v)
	v["text"] = "changed later"
	if ev := <-sub.C; string(ev.Data) != `{"text":"first"}` {
		t.Errorf("got %s", ev.Data)
	}
}

// One client that does not read must not hold up the server or the others.
func TestSlowSubscriberIsDropped(t *testing.T) {
	b := NewBus(16)
	slow, _, _, _ := b.Subscribe(0, 2)
	quick, _, _, _ := b.Subscribe(0, 16)
	for i := range 5 {
		b.Publish("x", i)
	}
	var got []Event
	for ev := range slow.C { // it ends: the channel was closed
		got = append(got, ev)
	}
	if len(got) != 2 || len(quick.C) != 5 {
		t.Errorf("slow got %d, quick %d", len(got), len(quick.C))
	}
	// It comes back and goes on where it was.
	_, replay, _, ok := b.Subscribe(got[1].Seq, 16)
	if !ok || len(replay) != 3 {
		t.Errorf("after the drop: %v %v", seqs(replay), ok)
	}
	slow.Close() // its owner does not know yet
	quick.Close()
	quick.Close()
	b.Publish("x", 1)
}

func TestWhatCannotBeEncodedIsNotSent(t *testing.T) {
	b := NewBus(4)
	sub, _, _, _ := b.Subscribe(0, 4)
	b.Publish(TypePageData, math.NaN())
	b.Publish(TypeBotUpdated, 1)
	if ev := <-sub.C; ev.Type != TypeBotUpdated || ev.Seq != 1 {
		t.Fatalf("%+v %s", ev, ev.Data)
	}
	if err := NewHub(b, nil).SendTo("d", TypeComputerRequest, math.NaN()); err == nil || errors.Is(err, ErrOffline) {
		t.Fatalf("the sender is not told: %v", err)
	}
}
