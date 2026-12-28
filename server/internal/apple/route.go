package apple

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/computer"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

type Error struct {
	What string
	Todo string
	Next string
	Away bool
}

func (e Error) Error() string {
	msg := e.What
	if e.Todo != "" {
		msg += " Tell the user: " + e.Todo
	}
	if e.Next != "" {
		msg += " " + e.Next
	}
	return msg
}

func (e Error) forUser() string {
	if e.Todo == "" {
		return e.What
	}
	return e.What + " " + strings.ToUpper(e.Todo[:1]) + e.Todo[1:]
}

func errorf(format string, a ...any) error { return Error{What: fmt.Sprintf(format, a...)} }

func DeviceTag(deviceID string) string {
	h := sha256.Sum256([]byte(deviceID))
	return strings.ToLower(base32.StdEncoding.EncodeToString(h[:])[:4])
}

func tagID(d Device, raw string) string {
	if raw == "" {
		return ""
	}
	return DeviceTag(d.ID) + "." + raw
}

func deviceOfID(devs []Device, id string) (Device, string, error) {
	tag, raw, ok := strings.Cut(strings.TrimSpace(id), ".")
	if !ok || raw == "" {
		return Device{}, "", errorf("%q is not an id from these tools. Search or list first, then use the id from the result unchanged.", id)
	}
	for _, d := range devs {
		if DeviceTag(d.ID) == tag {
			return d, raw, nil
		}
	}
	return Device{}, "", errorf("The device that the id %q came from is no longer paired with Acorn. Search again for a new id.", id)
}

func isPhone(d Device) bool { return d.Platform == domain.PlatformIOS }

func candidates(devs []Device, kind string) []Device {
	var out []Device
	for _, d := range devs {
		if d.Online && d.Awake && d.Kinds[kind].usable() {
			out = append(out, d)
		}
	}
	slices.SortStableFunc(out, func(a, b Device) int {
		switch {
		case isPhone(a) == isPhone(b):
			return 0
		case isPhone(a):
			return 1
		}
		return -1
	})
	return out
}

func (s *Service) ready(d Device, kind string) error {
	switch st := d.Kinds[kind]; {
	case !st.On:
		return turnedOff(d, kind)
	case !st.usable():
		return notPermitted(d, kind)
	case !d.Online || !d.Awake:
		return outOfReach(d, s.Now())
	}
	return nil
}

func turnedOff(d Device, kind string) Error {
	name := info(kind).name
	return Error{What: fmt.Sprintf("%s is turned off in Acorn on %s.", name, d.Name),
		Todo: fmt.Sprintf("open Acorn on %s, go to Settings › Connections and turn on %s.", d.Name, name)}
}

func notPermitted(d Device, kind string) Error {
	k := info(kind)
	pane := "System Settings › Privacy & Security › " + k.macPane
	if isPhone(d) {
		pane = k.iosPane
	}
	return Error{What: fmt.Sprintf("%s is on in Acorn on %s, but the system does not let Acorn read it.", k.name, d.Name),
		Todo: fmt.Sprintf("on %s, open %s and turn on Acorn.", d.Name, pane), Next: "Do not try again before they did."}
}

func outOfReach(d Device, now time.Time) Error {
	if isPhone(d) {
		return Error{Away: true, What: fmt.Sprintf("%s cannot be reached: an iPhone answers only while Acorn is open on its screen%s.", d.Name, seen(d, now)),
			Todo: fmt.Sprintf("unlock %s, open Acorn and keep it open.", d.Name), Next: "Ask them to say when it is open, then try again."}
	}
	return Error{Away: true, What: fmt.Sprintf("%s cannot be reached%s: it is asleep, offline, or Acorn is not running there.", d.Name, seen(d, now)),
		Todo: fmt.Sprintf("wake %s and open Acorn.", d.Name), Next: "Then try again."}
}

func seen(d Device, now time.Time) string {
	ago := now.Sub(d.LastSeenAt)
	switch {
	case d.LastSeenAt.IsZero() || ago < 2*time.Minute:
		return ""
	case ago < 2*time.Hour:
		return fmt.Sprintf(" (last seen %d minutes ago)", int(ago.Minutes()))
	case ago < 48*time.Hour:
		return fmt.Sprintf(" (last seen %d hours ago)", int(ago.Hours()))
	}
	return fmt.Sprintf(" (last seen %d days ago)", int(ago.Hours()/24))
}

func (s *Service) unavailable(devs []Device, kind string) error {
	var best *Device
	rank := func(d Device) int {
		st := d.Kinds[kind]
		switch {
		case st.usable():
			return 3
		case st.On:
			return 2
		}
		return 1
	}
	for i, d := range devs {
		if _, ok := d.Kinds[kind]; !ok {
			continue
		}
		if best == nil || rank(d) > rank(*best) || (rank(d) == rank(*best) && d.LastSeenAt.After(best.LastSeenAt)) {
			best = &devs[i]
		}
	}
	if best == nil {
		return howToOffer(kind)
	}
	if !best.Kinds[kind].usable() {
		return s.ready(*best, kind)
	}
	err := outOfReach(*best, s.Now())
	for _, d := range devs {
		if st, ok := d.Kinds[kind]; ok && !st.On && d.Online && d.Awake {
			err.Todo += " Or use another device: " + turnedOff(d, kind).forUser()
			break
		}
	}
	return err
}

func howToOffer(kind string) Error {
	k := info(kind)
	mac := "in Acorn on the Mac, Settings › Connections"
	ios := "in Acorn on the iPhone, Settings › Connections"
	e := Error{What: fmt.Sprintf("No device offers %s yet.", k.name)}
	switch {
	case k.macPane != "" && k.iosPane != "":
		e.Todo = "turn it on " + mac + ", or " + ios + "."
	case k.macPane != "":
		e.What += " Only a Mac can."
		e.Todo = "turn it on " + mac + "."
	default:
		e.What += " Only an iPhone can."
		e.Todo = "turn it on " + ios + "."
	}
	return e
}

type request struct {
	call      tools.Call
	kind      string
	action    string
	params    any
	device    string
	write     bool
	appleOnly bool
	account   func(ctx context.Context, id string) error
}

func (r request) calendar(action string, account func(ctx context.Context, id string) error) request {
	r.kind, r.action, r.account = Calendar, action, account
	return r
}

func (s *Service) devices(ctx context.Context, r request) ([]Device, error) {
	all, err := s.places(ctx, r)
	if err != nil {
		return nil, err
	}
	if r.device == "" {
		if list := candidates(all, r.kind); len(list) > 0 {
			return list, nil
		}
		return nil, s.unavailable(all, r.kind)
	}
	var names []string
	for _, d := range all {
		if d.ID == r.device || strings.EqualFold(d.Name, r.device) {
			return []Device{d}, s.ready(d, r.kind)
		}
		names = append(names, d.Name)
	}
	return nil, errorf("There is no device named %q. Devices with Apple data: %s. Leave device out to use the best one.", r.device, orNone(names))
}

func (s *Service) ask(ctx context.Context, r request, out any) (Device, error) {
	list, err := s.devices(ctx, r)
	if err != nil {
		return Device{}, err
	}
	var d Device
	for _, d = range list {
		err = s.askDevice(ctx, d, r, out)
		if m, ok := errors.AsType[Error](err); r.write || !ok || !m.Away {
			break
		}
	}
	return d, err
}

func (s *Service) owner(ctx context.Context, id string, r request) (Device, string, error) {
	all, err := s.places(ctx, r)
	if err != nil {
		return Device{}, "", err
	}
	d, raw, err := deviceOfID(all, id)
	if err != nil {
		return Device{}, "", err
	}
	return d, raw, s.ready(d, r.kind)
}

func (s *Service) askID(ctx context.Context, id, key string, p tools.Props, r request, out any) (Device, error) {
	d, raw, err := s.owner(ctx, id, r)
	if err != nil {
		return Device{}, err
	}
	p[key] = raw
	r.params = p
	return d, s.askDevice(ctx, d, r, out)
}

func (s *Service) askPage(ctx context.Context, p tools.Props, cursor string, r request, out any) (Device, error) {
	if cursor == "" {
		r.params = p
		return s.ask(ctx, r, out)
	}
	return s.askID(ctx, cursor, "cursor", p, r, out)
}

func (s *Service) create(ctx context.Context, r request, c card, out any) (Device, error) {
	list, err := s.devices(ctx, r)
	if err != nil {
		return Device{}, err
	}
	if err := s.allow(ctx, r.call, c); err != nil {
		return Device{}, err
	}
	r.device, r.write = list[0].ID, true
	return s.ask(ctx, r, out)
}

type target struct {
	ID string `json:"id,omitempty"`
}

func (t *target) setID(id string) { t.ID = id }

func (s *Service) change(ctx context.Context, id string, p interface{ setID(string) }, r request, c card, out any) (Device, error) {
	if err := s.allow(ctx, r.call, c); err != nil {
		return Device{}, err
	}
	d, raw, err := s.owner(ctx, id, r)
	if err != nil {
		return Device{}, err
	}
	p.setID(raw)
	r.params, r.write = p, true
	return d, s.askDevice(ctx, d, r, out)
}

func (s *Service) askDevice(ctx context.Context, d Device, r request, out any) error {
	if isAccount(d) {
		return askAccount(ctx, d, r)
	}
	name := "A bot"
	if r.call.BotID == "" {
		name = "Acorn"
	} else if b, err := s.Store.Bot(ctx, r.call.BotID); err == nil {
		name = b.Name
	}
	timeout := 25 * time.Second
	if r.write {
		timeout = 45 * time.Second
	}
	raw, err := s.Sender.Do(ctx, d.ID, r.call.BotID, name, "apple_"+r.action, r.params, timeout)
	if err != nil {
		return s.deviceError(d, r, err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		s.Log.Error("apple: bad answer", "action", r.action, "err", err)
		return Error{What: d.Name + " sent an answer that this server does not understand.", Todo: "update Acorn on it."}
	}
	return nil
}

const (
	codeOff        = "kind_off"
	codePermission = "permission_denied"
	codeNotFound   = "not_found"
	codeReadOnly   = "read_only"
	codeUnknown    = "unknown_action"
)

func (s *Service) deviceError(d Device, r request, err error) error {
	if de, ok := errors.AsType[*computer.DeviceError](err); ok {
		switch de.Code {
		case codeOff:
			return turnedOff(d, r.kind)
		case codePermission:
			if de.Message == "" {
				return notPermitted(d, r.kind)
			}
			return Error{What: de.Message, Next: "Do not try again before the user did this."}
		case codeNotFound:
			return Error{What: cmp.Or(de.Message, d.Name+" does not have it."), Next: "It may have been deleted or changed. Search again for the current id."}
		case codeReadOnly:
			return Error{What: cmp.Or(de.Message, "This cannot be changed: it is read-only."), Next: "Tell the user."}
		case codeUnknown:
			return Error{What: fmt.Sprintf("Acorn on %s is too old for this.", d.Name), Todo: "update it."}
		}
		return Error{What: cmp.Or(de.Message, d.Name+" could not do this.")}
	}
	switch timeout := errors.Is(err, computer.ErrTimeout); {
	case timeout && r.write:
		return errorf("%s did not answer in time, so it is not known whether this was done. Do not send it again. Look first (read or search) whether it is there, and tell the user.", d.Name)
	case timeout && !isPhone(d):
		return Error{Away: true, What: d.Name + " did not answer in time.", Todo: fmt.Sprintf("check that Acorn is running on %s.", d.Name),
			Next: "But first try once more yourself, with a smaller range or limit."}
	case timeout, errors.Is(err, computer.ErrNoDevice):
		return outOfReach(d, s.Now())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return errorf("%s could not do this: %s", d.Name, err)
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
