package computer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

// devices stands in for the connections of the devices.
type devices struct {
	offline  map[string]bool
	answer   func(device string, r Request)
	canceled []string // ids of requests
	asked    []string
}

func (d *devices) Online(id string) bool { return !d.offline[id] }

func (d *devices) SendTo(id, typ string, data any) error {
	if d.offline[id] {
		return events.ErrOffline
	}
	if typ == events.TypeComputerCancel {
		d.canceled = append(d.canceled, data.(map[string]string)["requestId"])
		return nil
	}
	r := data.(Request)
	d.asked = append(d.asked, r.RequestID)
	if d.answer != nil {
		d.answer(id, r)
	}
	return nil
}

func broker(t *testing.T) (*Broker, *devices, *strings.Builder) {
	t.Helper()
	st, err := store.Open(t.Context(), storetest.File(t, filepath.Join(t.TempDir(), "acorn.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	d, log := &devices{offline: map[string]bool{}}, &strings.Builder{}
	return New(d, st, slog.New(slog.NewTextHandler(log, nil))), d, log
}

func respond(b *Broker, device string, r Response) {
	b.HandleResponse(context.Background(), device, domain.MustJSON(r))
}

func TestAnAnswerCountsOnlyFromTheDeviceThatWasAsked(t *testing.T) {
	t.Parallel()
	b, d, _ := broker(t)
	d.answer = func(id string, r Request) {
		respond(b, "other", Response{RequestID: r.RequestID, OK: true, Result: json.RawMessage(`"forged"`)})
		respond(b, id, Response{RequestID: "another", OK: true, Result: json.RawMessage(`"other"`)})
		if r.Action != "screenshot" || r.BotID != "b1" || r.BotName != "Ada" || r.Params == nil {
			t.Errorf("asked for %+v", r)
		}
		respond(b, id, Response{RequestID: r.RequestID, OK: true, Result: json.RawMessage(`"real"`)})
		respond(b, id, Response{RequestID: r.RequestID, OK: true, Result: json.RawMessage(`"twice"`)}) // must not block
	}
	if out, err := b.Do(t.Context(), "mac", "b1", "Ada", "screenshot", nil, time.Minute); err != nil || string(out) != `"real"` {
		t.Errorf("%s %v", out, err)
	}
}

func TestADeviceStopsWorkThatNobodyWaitsFor(t *testing.T) {
	t.Parallel()
	b, d, _ := broker(t)
	if _, err := b.Do(t.Context(), "mac", "b1", "Ada", "shell", nil, time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d.answer = func(string, Request) { cancel() }
	if _, err := b.Do(ctx, "mac", "b1", "Ada", "shell", nil, time.Minute); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if len(d.asked) != 2 || strings.Join(d.canceled, " ") != strings.Join(d.asked, " ") {
		t.Errorf("asked %v, canceled %v", d.asked, d.canceled)
	}
	respond(b, "mac", Response{RequestID: d.asked[0], OK: true}) // too late, and harmless
	if len(b.pending) != 0 {
		t.Errorf("still waits for %v", b.pending)
	}
}

func TestErrorsOfADevice(t *testing.T) {
	t.Parallel()
	b, d, _ := broker(t)
	fail := func(r Response) error {
		d.answer = func(id string, req Request) {
			r.RequestID = req.RequestID
			respond(b, id, r)
		}
		_, err := b.Do(t.Context(), "mac", "b1", "Ada", "shell", nil, time.Minute)
		return err
	}
	var de *DeviceError
	if err := fail(Response{Code: "permission_denied", Error: domain.Ptr("Allow it on the Mac.")}); !errors.As(err, &de) || *de != (DeviceError{"permission_denied", "Allow it on the Mac."}) {
		t.Error(err)
	}
	if err := fail(Response{Error: domain.Ptr("No such file.")}); err == nil || err.Error() != "No such file." || errors.As(err, &de) {
		t.Error(err)
	}
	if err := fail(Response{}); err == nil || err.Error() == "" {
		t.Error(err)
	}
	d.offline["mac"] = true
	if err := fail(Response{}); !errors.Is(err, ErrNoDevice) {
		t.Error(err)
	}
}

func TestPickADevice(t *testing.T) {
	t.Parallel()
	b, d, log := broker(t)
	if _, err := b.Pick(t.Context(), ""); !errors.Is(err, ErrNoDevice) {
		t.Error(err)
	}
	for i, id := range []string{"d1", "d2", "d3", "d4"} {
		if err := b.store.CreateDevice(t.Context(), domain.Device{ID: id, Name: "Mac " + id, Platform: "macos", CreatedAt: domain.Now().Add(time.Duration(i) * time.Second)}, "hash "+id); err != nil {
			t.Fatal(err)
		}
	}
	for id, status := range map[string]string{
		"d1": `{"enabled":true,"displayName":"Studio"}`,
		"d2": `{"enabled":true,"displayName":"Laptop"}`,
		"d3": `{"enabled":false,"displayName":"Private"}`,
		"d4": `{"enabled":true,"displayName":"Asleep"}`,
	} {
		b.HandleStatus(t.Context(), id, json.RawMessage(status))
	}
	d.offline["d4"] = true
	for ref, want := range map[string]string{"d2": "d2", "laptop": "d2", "mac D1": "d1", "Private": "", "Asleep": "", "Attic": ""} {
		if got, err := b.Pick(t.Context(), ref); got.ID != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", ref, got.ID, err)
		}
	}
	if got, err := b.Pick(t.Context(), ""); err != nil || got.ID != "d1" && got.ID != "d2" {
		t.Errorf("%q %v", got.ID, err)
	}
	if log.Len() != 0 {
		t.Error(log)
	}
	// The user turns the switch off on one, and closes the app on the other.
	b.HandleStatus(t.Context(), "d1", json.RawMessage(`{"enabled":false}`))
	b.HandleStatus(t.Context(), "d2", json.RawMessage(`not json`)) // changes nothing
	if got, err := b.Pick(t.Context(), ""); err != nil || got.ID != "d2" {
		t.Errorf("after the switch: %q %v", got.ID, err)
	}
	d.offline["d2"] = true
	if _, err := b.Pick(t.Context(), ""); !errors.Is(err, ErrNoDevice) {
		t.Errorf("none left: %v", err)
	}
}

// Without a trace, Acorn would only say that the computer is off.
func TestALostMessageOfADeviceIsInTheLog(t *testing.T) {
	t.Parallel()
	for name, send := range map[string]func(b *Broker){
		"broken status":   func(b *Broker) { b.HandleStatus(t.Context(), "mac-7", json.RawMessage(`{"enabled":"yes"}`)) },
		"unknown device":  func(b *Broker) { b.HandleStatus(t.Context(), "mac-7", json.RawMessage(`{"enabled":true}`)) },
		"broken response": func(b *Broker) { b.HandleResponse(t.Context(), "mac-7", json.RawMessage(`{"ok":"yes"}`)) },
	} {
		b, _, log := broker(t)
		if send(b); !strings.Contains(log.String(), "device=mac-7") {
			t.Errorf("%s: %q", name, log)
		}
	}
}
