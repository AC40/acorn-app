package features

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func open(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestSetTellsWhatReallyChanged(t *testing.T) {
	ctx, st, bus := context.Background(), open(t), events.NewBus(8)
	var told []string
	set := func(want map[string]bool) State {
		t.Helper()
		told = nil
		s, err := Set(ctx, st, bus, want, func(f string, on bool) {
			if on {
				f += " on"
			}
			told = append(told, f)
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, f := range All {
		if !On(ctx, st, f) {
			t.Errorf("%s is off on a new server", f)
		}
		if e := (&OffError{f}); strings.HasPrefix(e.Error(), " ") {
			t.Errorf("%s has no words: %q", f, e.Error())
		}
	}
	if s := set(map[string]bool{Voice: false, Tasks: true}); !slices.Equal(s.Off, []string{Voice}) || !slices.Equal(told, []string{Voice}) {
		t.Errorf("voice off: %v, told %v", s.Off, told)
	}
	// The others stay as they are.
	if s := set(map[string]bool{Routines: false}); !slices.Equal(s.Off, []string{Routines, Voice}) || !slices.Equal(told, []string{Routines}) {
		t.Errorf("routines off: %v, told %v", s.Off, told)
	}
	if set(map[string]bool{Voice: false}); len(told) != 0 {
		t.Errorf("nothing changed, told %v", told)
	}
	if set(map[string]bool{Voice: true}); !slices.Equal(told, []string{"voice on"}) {
		t.Errorf("voice on: told %v", told)
	}

	var off *OffError
	if err := Check(ctx, st, Routines); !errors.As(err, &off) || off.Feature != Routines || off.Hint() == "" {
		t.Errorf("a feature that is off: %v", err)
	}
	if err := Check(ctx, st, Voice); err != nil {
		t.Errorf("a feature that is on: %v", err)
	}
}

func TestUnknownFeatureChangesNothing(t *testing.T) {
	ctx, st, bus := context.Background(), open(t), events.NewBus(8)
	if _, err := Set(ctx, st, bus, map[string]bool{Pages: false, "rockets": false}, nil); !errors.Is(err, ErrUnknown) {
		t.Errorf("err %v", err)
	}
	if off := Off(ctx, st); len(off) != 0 || bus.Seq() != 0 {
		t.Errorf("off %v, events %d", off, bus.Seq())
	}
}

// What cannot be read must not turn off something the user relies on.
func TestBrokenSettingCountsAsOn(t *testing.T) {
	ctx, st := context.Background(), open(t)
	if err := st.SetSetting(ctx, settingKey, `{"voice"`); err != nil {
		t.Fatal(err)
	}
	if !On(ctx, st, Voice) {
		t.Error("voice is off")
	}
}

func TestSetKeepsTheListItCannotRead(t *testing.T) {
	ctx, st := context.Background(), open(t)
	const broken = `["meetings`
	if err := st.SetSetting(ctx, settingKey, broken); err != nil {
		t.Fatal(err)
	}
	if _, err := Set(ctx, st, events.NewBus(4), map[string]bool{Tasks: false}, nil); err == nil {
		t.Error("the user is not told")
	}
	if v, _ := st.Setting(ctx, settingKey); v != broken {
		t.Errorf("stored %s: what was off is on", v)
	}
}

func TestSetAtTheSameTime(t *testing.T) {
	ctx, st, bus := context.Background(), open(t), events.NewBus(64)
	var wg sync.WaitGroup
	for _, f := range All {
		wg.Go(func() {
			if _, err := Set(ctx, st, bus, map[string]bool{f: false}, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if off := Off(ctx, st); !slices.Equal(off, All) {
		t.Errorf("only %v are off", off)
	}
}
