package apple_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"acorn/internal/computer"
	"acorn/internal/domain"
)

type refusingApp struct {
	broker     *computer.Broker
	code, text string
}

func (a *refusingApp) Online(string) bool { return true }
func (a *refusingApp) SendTo(device, _ string, data any) error {
	go a.broker.HandleResponse(context.Background(), device, domain.MustJSON(computer.Response{RequestID: data.(computer.Request).RequestID, Error: &a.text, Code: a.code}))
	return nil
}

func TestARefusalWithoutATextStillSaysWhatToDo(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "notes", "reminders")
	app := &refusingApp{}
	app.broker = computer.New(app, w.st, slog.New(slog.DiscardHandler))
	w.s.Sender = app.broker
	w.b.answer = func(string, string, map[string]any) (any, error) { return m{"items": []m{{"id": "R"}}}, nil }
	for _, c := range []struct {
		code, text string
		want       []string
	}{
		{"permission_denied", "", []string{"the system does not let Acorn read it", "Full Disk Access", "Do not try again"}},
		{"permission_denied", "Allow Acorn to control Notes.", []string{"Allow Acorn to control Notes.", "Do not try again"}},
		{"not_found", "", []string{"MacBook does not have it", "Search again"}},
		{"read_only", "", []string{"cannot be changed", "Tell the user"}},
		{"kind_off", "", []string{"turned off in Acorn on MacBook"}},
		{"unknown_action", "", []string{"too old", "update"}},
		{"failed", "", []string{"MacBook could not do this"}},
		{"failed", "Notes is not set up.", []string{"Notes is not set up."}},
		{"", "", []string{"MacBook could not do this"}},
	} {
		app.code, app.text = c.code, c.text
		text := w.want("note_search", m{}, true, c.want...)
		if c.code != "" && strings.Contains(text, "the computer reported an error") {
			t.Errorf("%s: %s", c.code, text)
		}
	}
}

func TestErrorsForTheUserHoldNoWordsForTheBot(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	until := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	report := func(dev, rep string) { w.s.HandleStatus(w.ctx, dev, json.RawMessage(rep)) }
	const off = `{"kinds":{"calendar":{"on":false,"permission":"granted"}}}`
	const calendarOn = `{"kinds":{"calendar":{"on":true,"permission":"granted"}}}`
	fail := func(err error) func(string, string, map[string]any) (any, error) {
		return func(string, string, map[string]any) (any, error) { return nil, err }
	}
	for _, c := range []struct {
		name       string
		mac, phone string
		macOnline  bool
		err        error
		want       string
	}{
		{"switched off", off, `{"kinds":{}}`, true, nil,
			"Calendar is turned off in Acorn on MacBook. Open Acorn on MacBook, go to Settings › Connections and turn on Calendar."},
		{"no device offers it", `{"kinds":{}}`, `{"kinds":{}}`, true, nil,
			"No device offers Calendar yet. Turn it on in Acorn on the Mac, Settings › Connections, or in Acorn on the iPhone, Settings › Connections."},
		{"asleep", calendarOn, `{"kinds":{}}`, false, nil,
			"MacBook cannot be reached: it is asleep, offline, or Acorn is not running there. Wake MacBook and open Acorn."},
		{"asleep, and the phone has it off", calendarOn, off, false, nil,
			"MacBook cannot be reached: it is asleep, offline, or Acorn is not running there. Wake MacBook and open Acorn. Or use another device: Calendar is turned off in Acorn on iPhone. Open Acorn on iPhone, go to Settings › Connections and turn on Calendar."},
		{"no answer from the Mac", calendarOn, `{"kinds":{}}`, true, computer.ErrTimeout,
			"MacBook did not answer in time. Check that Acorn is running on MacBook."},
		{"no answer from the phone", `{"kinds":{}}`, calendarOn, true, computer.ErrTimeout,
			"iPhone cannot be reached: an iPhone answers only while Acorn is open on its screen. Unlock iPhone, open Acorn and keep it open."},
		{"lost on the way", calendarOn, `{"kinds":{}}`, true, computer.ErrNoDevice,
			"MacBook cannot be reached: it is asleep, offline, or Acorn is not running there. Wake MacBook and open Acorn."},
		{"no permission", calendarOn, `{"kinds":{}}`, true, &computer.DeviceError{Code: "permission_denied"},
			"Calendar is on in Acorn on MacBook, but the system does not let Acorn read it. On MacBook, open System Settings › Privacy & Security › Calendars and turn on Acorn."},
		{"old app", calendarOn, `{"kinds":{}}`, true, &computer.DeviceError{Code: "unknown_action"},
			"Acorn on MacBook is too old for this. Update it."},
	} {
		report("mac", c.mac)
		report("phone", c.phone)
		w.b.online["mac"] = c.macOnline
		w.b.answer = fail(c.err)
		if _, err := w.s.Appointments(w.ctx, w.bot.ID, until); err == nil || err.Error() != c.want {
			t.Errorf("%s:\n got %v\nwant %s", c.name, err, c.want)
		}
	}
}

func TestADatabaseFaultIsNotAMissingGrant(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	w.st.Close()
	if ts, err := w.s.ToolsFor(w.ctx, w.bot.ID); err == nil {
		t.Errorf("the bot lost its tools without an error: %d left", len(ts))
	}
	if _, err := w.s.Appointments(w.ctx, w.bot.ID, time.Now()); err == nil || strings.Contains(err.Error(), "may not use") {
		t.Errorf("the user is sent to the settings: %v", err)
	}
	if code, _ := w.http("PUT", "/api/apple/bots/bot1", `{"kinds":[]}`); code != 500 {
		t.Errorf("status %d", code)
	}
}

func TestAnAppCountsAsSeenOnlyWhenItsReportSaysSo(t *testing.T) {
	w := newWorld(t, "Europe/Berlin")
	w.b.online["phone"] = false
	for report, want := range map[string]bool{`{"kinds":{}}`: true, `{"awake":false,"kinds":{}}`: false, `{"away":true,"kinds":{}}`: false, `broken`: false} {
		if err := w.st.SetAppleReport(w.ctx, "mac", json.RawMessage(report), domain.Now()); err != nil {
			t.Fatal(err)
		}
		if got := w.s.AppOnline(w.ctx); got != want {
			t.Errorf("%s: %v", report, got)
		}
	}
}

func TestOneDeviceShowsReminders(t *testing.T) {
	const here, gone = `{"kinds":{}}`, `{"away":true,"awake":false,"kinds":{}}`
	for _, c := range []struct {
		mac, phone string
		want       string
		inUse      bool
	}{{here, here, "phone", true}, {here, gone, "mac", true}, {gone, gone, "phone", false}, {here, "", "mac", true}, {"", "", "", false}} {
		w := newWorld(t, "Europe/Berlin")
		for id, report := range map[string]string{"mac": c.mac, "phone": c.phone} {
			if w.b.online[id] = report != ""; report != "" {
				if err := w.st.SetAppleReport(w.ctx, id, json.RawMessage(report), domain.Now()); err != nil {
					t.Fatal(err)
				}
			}
		}
		if got, inUse := w.s.AppThatShowsReminders(w.ctx); got != c.want || inUse != c.inUse {
			t.Errorf("%+v: %q %v", c, got, inUse)
		}
	}
}
