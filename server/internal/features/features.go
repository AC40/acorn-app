package features

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"acorn/internal/events"
	"acorn/internal/store"
)

const (
	Routines = "routines"
	Meetings = "meetings"
	Tasks    = "tasks"
	Pages    = "pages"
	Skills   = "skills"
	Voice    = "voice"
	Channels = "channels"
)

var All = []string{Routines, Meetings, Tasks, Pages, Skills, Voice, Channels}

const settingKey = "features_off"

var names = map[string]string{Routines: "Routines are", Meetings: "Meetings are", Tasks: "Background tasks are",
	Pages: "Pages are", Skills: "Skills are", Voice: "Voice is", Channels: "Channels are"}

type OffError struct{ Feature string }

func (e *OffError) Error() string { return names[e.Feature] + " turned off." }

func (e *OffError) Hint() string { return "Turn it on in Settings › Features." }

var ErrUnknown = errors.New("there is no such feature")

func read(ctx context.Context, st *store.Store) ([]string, error) {
	off := []string{}
	v, err := st.Setting(ctx, settingKey)
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), &off)
	}
	if err != nil {
		return []string{}, fmt.Errorf("read which features are turned off: %w", err)
	}
	return off, nil
}

func Off(ctx context.Context, st *store.Store) []string {
	off, err := read(ctx, st)
	if err != nil && ctx.Err() == nil {
		slog.Error("features", "error", err)
	}
	return off
}

func On(ctx context.Context, st *store.Store, feature string) bool {
	return !slices.Contains(Off(ctx, st), feature)
}

func Check(ctx context.Context, st *store.Store, feature string) error {
	if On(ctx, st, feature) {
		return nil
	}
	return &OffError{feature}
}

type State struct {
	Off []string `json:"off"`
}

var setting sync.Mutex

func Set(ctx context.Context, st *store.Store, bus events.Publisher, want map[string]bool, changed func(feature string, on bool)) (State, error) {
	for f := range want {
		if !slices.Contains(All, f) {
			return State{}, ErrUnknown
		}
	}
	setting.Lock()
	defer setting.Unlock()
	before, err := read(ctx, st)
	if err != nil {
		return State{}, err
	}
	off := []string{}
	for _, f := range All {
		on, asked := want[f]
		if !asked {
			on = !slices.Contains(before, f)
		}
		if !on {
			off = append(off, f)
		}
	}
	v, err := json.Marshal(off)
	if err != nil {
		return State{}, err
	}
	if err := st.SetSetting(ctx, settingKey, string(v)); err != nil {
		return State{}, err
	}
	for _, f := range All {
		if on := !slices.Contains(off, f); changed != nil && on == slices.Contains(before, f) {
			changed(f, on)
		}
	}
	s := State{Off: off}
	bus.Publish(events.TypeFeatures, s)
	return s, nil
}
