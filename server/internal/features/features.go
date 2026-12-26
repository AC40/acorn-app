// Package features holds the parts of Acorn the user can turn off as a whole:
// on every device and for every bot. What a feature has stays where it is; it
// is there again when the feature comes back.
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

// The features with a switch.
const (
	Routines = "routines"
	Meetings = "meetings"
	Tasks    = "tasks"
	Pages    = "pages"
	Skills   = "skills"
	Voice    = "voice"
	Channels = "channels"
)

// All lists them in the order the app shows them.
var All = []string{Routines, Meetings, Tasks, Pages, Skills, Voice, Channels}

const settingKey = "features_off"

var names = map[string]string{Routines: "Routines are", Meetings: "Meetings are", Tasks: "Background tasks are",
	Pages: "Pages are", Skills: "Skills are", Voice: "Voice is", Channels: "Channels are"}

// OffError says that a feature is turned off.
type OffError struct{ Feature string }

func (e *OffError) Error() string { return names[e.Feature] + " turned off." }

// Hint says where to turn it on.
func (e *OffError) Hint() string { return "Turn it on in Settings › Overview." }

// ErrUnknown: there is no switch for this.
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

// Off lists what is turned off. When that cannot be read, everything counts
// as on.
func Off(ctx context.Context, st *store.Store) []string {
	off, err := read(ctx, st)
	if err != nil && ctx.Err() == nil {
		slog.Error("features", "error", err)
	}
	return off
}

// On reports whether a feature is there.
func On(ctx context.Context, st *store.Store, feature string) bool {
	return !slices.Contains(Off(ctx, st), feature)
}

// Check returns an *OffError when a feature is turned off.
func Check(ctx context.Context, st *store.Store, feature string) error {
	if On(ctx, st, feature) {
		return nil
	}
	return &OffError{feature}
}

// State is what clients see.
type State struct {
	Off []string `json:"off"`
}

// setting is held from the read to the write of the list: a change of one
// feature must not take back a change of another.
var setting sync.Mutex

// Set turns features on or off (feature → on), and tells what really changed
// to the clients and to changed.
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
		return State{}, err // else all other features would be turned on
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
