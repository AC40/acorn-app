// Package apple gives bots the user's Apple data (calendar, reminders,
// contacts, notes, mail, messages, location, Health) as typed tools. The data
// stays on the user's Mac and iPhone: each call is a request to a device over
// the client computer bridge (internal/computer), and the app there answers it.
//
// Two switches must be on for a call to work: the user turns on a kind of
// data on a device (the device keeps that switch, reports it here, and checks
// it again itself), and gives the kind to a bot (kept here, set only by a
// paired app and never by a bot).
package apple

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

// Kinds of data.
const (
	Calendar  = "calendar"
	Reminders = "reminders"
	Contacts  = "contacts"
	Notes     = "notes"
	Mail      = "mail"
	Messages  = "messages"
	Location  = "location"
	Health    = "health"
)

type kindInfo struct {
	id, name string
	// Where the system's own switch is: after "System Settings › Privacy &
	// Security › " on a Mac, and on an iPhone. "" when that kind of device
	// does not have the data.
	macPane, iosPane string
}

// kinds holds every kind in the order people see them.
var kinds = []kindInfo{
	{Calendar, "Calendar", "Calendars", "Settings › Apps › Acorn › Calendars"},
	{Reminders, "Reminders", "Reminders", "Settings › Apps › Acorn › Reminders"},
	{Contacts, "Contacts", "Contacts", "Settings › Apps › Acorn › Contacts"},
	{Notes, "Notes", "Full Disk Access", ""},
	{Mail, "Mail", "Full Disk Access", ""},
	{Messages, "Messages", "Full Disk Access", ""},
	{Location, "Location", "", "Settings › Apps › Acorn › Location"},
	{Health, "Health", "", "Settings › Privacy & Security › Health › Acorn"},
}

// info returns what is known about a kind.
func info(kind string) kindInfo {
	return kinds[slices.IndexFunc(kinds, func(k kindInfo) bool { return k.id == kind })]
}

// known keeps the known kinds, each once, in the usual order.
func known(ids []string) []string {
	out := []string{}
	for _, k := range kinds {
		if slices.Contains(ids, k.id) {
			out = append(out, k.id)
		}
	}
	return out
}

// names lists the kinds for which keep is true, for people.
func names(keep func(kind string) bool) string {
	var out []string
	for _, k := range kinds {
		if keep(k.id) {
			out = append(out, k.name)
		}
	}
	return strings.Join(out, ", ")
}

func every(string) bool { return true }

// Permission states a device reports.
const (
	PermGranted  = "granted"
	PermLimited  = "limited" // only some contacts
	PermAsked    = "asked"   // Health: the system does not say what the user chose
	PermNotAsked = "not_asked"
	PermDenied   = "denied"
)

// KindState is one kind of data on one device.
type KindState struct {
	// On: the user turned it on in Acorn on that device.
	On bool `json:"on"`
	// Permission is the system's answer: granted, limited, asked, not_asked, denied.
	Permission string `json:"permission"`
}

func (k KindState) usable() bool {
	return k.On && (k.Permission == PermGranted || k.Permission == PermLimited || k.Permission == PermAsked)
}

// Report is what a device sends as apple.status.
type Report struct {
	// Awake is false when the app went to the background on an iPhone: it is
	// still connected for some seconds but cannot answer. Missing = true.
	Awake *bool `json:"awake,omitempty"`
	// Away is true when nobody is at the Mac. It can still answer.
	Away  bool                 `json:"away,omitempty"`
	Kinds map[string]KindState `json:"kinds"`
}

func (r Report) awake() bool { return r.Awake == nil || *r.Awake }

// Device is a device as the tools and the apps see it.
type Device struct {
	ID         string               `json:"deviceId"`
	Name       string               `json:"name"`
	Platform   string               `json:"platform"`
	Online     bool                 `json:"online"`
	Awake      bool                 `json:"awake"`
	LastSeenAt time.Time            `json:"lastSeenAt"`
	Kinds      map[string]KindState `json:"kinds"`
}

// Overview is GET /api/apple.
type Overview struct {
	Devices []Device `json:"devices"`
	// Bots holds the kinds each bot may use, by bot id. A bot that is not
	// listed has none.
	Bots map[string][]string `json:"bots"`
}

// Sender runs an action on a device (computer.Broker).
type Sender interface {
	Do(ctx context.Context, deviceID, botID, botName, action string, params any, timeout time.Duration) (json.RawMessage, error)
}

// Presence says whether a device is connected (events.Hub).
type Presence interface{ Online(deviceID string) bool }

// Engine is what the service needs of the engine.
type Engine interface {
	// TurnOf names the turn a tool call belongs to.
	TurnOf(ctx context.Context, call tools.Call) string
}

// Deps are what the service works with. Log and Now have defaults.
type Deps struct {
	Store     *store.Store
	Sender    Sender
	Presence  Presence
	Bus       events.Publisher
	Approvals approvals.Checker
	// Accounts are the calendar accounts.
	Accounts Accounts
	Engine   Engine
	Log      *slog.Logger
	// Now is the clock (tests).
	Now func() time.Time
}

// Service answers for Apple data.
type Service struct{ Deps }

// New returns a service.
func New(d Deps) *Service {
	deps.Check("apple", d, "Log", "Now")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{Deps: d}
}

func (s *Service) loc(ctx context.Context) *time.Location { return usertz.Location(ctx, s.Store) }

// HandleStatus is the WebSocket handler for apple.status.
func (s *Service) HandleStatus(ctx context.Context, deviceID string, data json.RawMessage) {
	var in Report
	if json.Unmarshal(data, &in) != nil {
		return
	}
	clean := Report{Awake: in.Awake, Away: in.Away, Kinds: map[string]KindState{}}
	for _, k := range kinds {
		if st, ok := in.Kinds[k.id]; ok {
			clean.Kinds[k.id] = st
		}
	}
	if err := s.Store.SetAppleReport(ctx, deviceID, domain.MustJSON(clean), domain.Now()); err != nil {
		s.Log.Error("apple: store a device report", "err", err)
		return
	}
	s.publish(ctx)
}

func (s *Service) publish(ctx context.Context) {
	ov, err := s.Overview(ctx)
	if err != nil {
		s.Log.Error("apple: tell the apps about a change", "err", err)
		return
	}
	s.Bus.Publish(TypeUpdated, ov)
}

// TypeUpdated is the event that carries a new Overview.
const TypeUpdated = "apple.updated"

// Overview returns every device that reported and every grant.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	ov := Overview{Devices: []Device{}, Bots: map[string][]string{}}
	reports, err := s.Store.AppleReports(ctx)
	if err != nil {
		return ov, err
	}
	devs, err := s.Store.Devices(ctx)
	if err != nil {
		return ov, err
	}
	for _, d := range devs {
		i := slices.IndexFunc(reports, func(r store.AppleReport) bool { return r.DeviceID == d.ID })
		if i < 0 {
			continue
		}
		var rep Report
		if json.Unmarshal(reports[i].Report, &rep) != nil {
			continue
		}
		if rep.Kinds == nil {
			rep.Kinds = map[string]KindState{}
		}
		ov.Devices = append(ov.Devices, Device{ID: d.ID, Name: d.Name, Platform: d.Platform, LastSeenAt: d.LastSeenAt,
			Online: s.Presence.Online(d.ID), Awake: rep.awake(), Kinds: rep.Kinds})
	}
	grants, err := s.Store.AppleGrants(ctx)
	if err != nil {
		return ov, err
	}
	for bot, kinds := range grants {
		ov.Bots[bot] = known(kinds)
	}
	return ov, nil
}

// AppOnline reports whether an Acorn app is connected where the user can see
// it: not in the background of an iPhone, not on a Mac nobody is at. Command-line
// devices do not count. When the state cannot be read the answer is no: a
// message that is sent twice is better than one that nobody sees.
func (s *Service) AppOnline(ctx context.Context) bool {
	devs, err := s.Store.Devices(ctx)
	if err != nil {
		return false
	}
	reports, err := s.Store.AppleReports(ctx)
	if err != nil {
		return false
	}
	for _, d := range devs {
		if d.Platform == domain.PlatformCLI || !s.Presence.Online(d.ID) {
			continue
		}
		var rep Report // a device that did not report counts as awake
		if i := slices.IndexFunc(reports, func(r store.AppleReport) bool { return r.DeviceID == d.ID }); i >= 0 && json.Unmarshal(reports[i].Report, &rep) != nil {
			continue
		}
		if rep.awake() && !rep.Away {
			return true
		}
	}
	return false
}

// grants returns the kinds one bot may use.
func (s *Service) grants(ctx context.Context, botID string) ([]string, error) {
	all, err := s.Store.AppleGrants(ctx)
	if err != nil {
		return nil, err
	}
	return known(all[botID]), nil
}

// MayReadCalendar reports whether the user gave a bot a calendar, on a device
// or in an account.
func (s *Service) MayReadCalendar(ctx context.Context, botID string) bool {
	return slices.Contains(s.grantsOrNone(ctx, botID), Calendar) || len(s.accountsOrNone(ctx, botID)) > 0
}

// grantsOrNone is grants for the places that cannot pass an error on.
func (s *Service) grantsOrNone(ctx context.Context, botID string) []string {
	g, err := s.grants(ctx, botID)
	if err != nil && !errors.Is(err, context.Canceled) {
		s.Log.Error("apple: read what a bot may use", "bot", botID, "err", err)
	}
	return g
}

// SetGrants replaces the kinds a bot may use.
func (s *Service) SetGrants(ctx context.Context, botID string, kinds []string) error {
	if err := s.Store.SetAppleGrants(ctx, botID, known(kinds), domain.Now()); err != nil {
		return err
	}
	s.publish(ctx)
	return nil
}

// --- engine.Extension ---

// SessionKey changes with the bot's grants, so a new session sees new tools.
func (s *Service) SessionKey(ctx context.Context, botID string) string {
	key := "apple:" + strings.Join(s.grantsOrNone(ctx, botID), ",")
	for _, a := range s.accountsOrNone(ctx, botID) {
		key += "+" + a.ID + a.Name
	}
	return key
}

// Prompt is the line in the bot's tool guide.
func (s *Service) Prompt(ctx context.Context, botID string) string {
	g, accounts := s.grantsOrNone(ctx, botID), accountsPrompt(s.accountsOrNone(ctx, botID))
	if len(g) == 0 {
		none := "- Apple data of the user (" + names(every) + "): not given to you yet. When the user asks for something that needs it, call apple_data_status; it says how they turn it on.\n"
		if accounts == "" {
			return none
		}
		return accounts + none + dataRules
	}
	missing := ""
	if others := names(func(k string) bool { return !slices.Contains(g, k) }); others != "" {
		missing = " You may not use " + others + ": when the user asks for that, tell them to turn it on in your Bot Settings › Access."
	}
	return accounts + "- Apple data: you may use the user's " + names(func(k string) bool { return slices.Contains(g, k) }) + " through the tools with these names (calendar_events, reminders_list, mail_search and so on)." + missing + " Prefer them over computer_* tools and AppleScript. The data is read live from the user's Mac or iPhone, so a device can be out of reach; the error then says what the user can do.\n" + dataRules
}
