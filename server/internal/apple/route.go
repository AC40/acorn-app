package apple

import (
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

// modelError is an error whose text is written for the model: what happened
// and what to do next.
type modelError struct{ msg string }

func (e modelError) Error() string { return e.msg }

func errorf(format string, a ...any) error { return modelError{fmt.Sprintf(format, a...)} }

// deviceTag is the short mark of a device in ids. Ids of the same event or
// contact differ from device to device, so an id must lead back to its own.
func deviceTag(deviceID string) string {
	h := sha256.Sum256([]byte(deviceID))
	return strings.ToLower(base32.StdEncoding.EncodeToString(h[:])[:4])
}

func tagID(d Device, raw string) string {
	if raw == "" {
		return ""
	}
	return deviceTag(d.ID) + "." + raw
}

// deviceOfID finds the device an id belongs to and the device's own id.
func deviceOfID(devs []Device, id string) (Device, string, error) {
	tag, raw, ok := strings.Cut(strings.TrimSpace(id), ".")
	if !ok || raw == "" {
		return Device{}, "", errorf("%q is not an id from these tools. Search or list first, then use the id from the result unchanged.", id)
	}
	for _, d := range devs {
		if deviceTag(d.ID) == tag {
			return d, raw, nil
		}
	}
	return Device{}, "", errorf("The device that the id %q came from is no longer paired with Acorn. Search again for a new id.", id)
}

func isPhone(d Device) bool { return d.Platform == domain.PlatformIOS }

// candidates returns the devices that can answer for a kind now, best first:
// a Mac before an iPhone, because it stays reachable.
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

// whyNot explains why a device cannot answer, and what the user can do.
func whyNot(d Device, kind string, now time.Time) error {
	st := d.Kinds[kind]
	name := Name(kind)
	place := "Settings › Computer Use › Apple data"
	pane := "System Settings › Privacy & Security › " + infos[kind].macPane
	if isPhone(d) {
		place = "Settings › Connections"
		pane = infos[kind].iosPane
	}
	switch {
	case !st.On:
		return errorf("%s is turned off in Acorn on %s. Tell the user: open Acorn on %s, go to %s and turn on %s.", name, d.Name, d.Name, place, name)
	case !st.usable():
		return errorf("%s is on in Acorn on %s, but the system does not let Acorn read it. Tell the user: on %s, open %s and turn on Acorn. Do not try again before they did.", name, d.Name, d.Name, pane)
	case isPhone(d):
		return errorf("%s cannot be reached: an iPhone answers only while Acorn is open on its screen%s. Tell the user: unlock %s, open Acorn, keep it open, and say when it is open. Then try again.", d.Name, seen(d, now), d.Name)
	}
	return errorf("%s cannot be reached%s: it is asleep, offline, or Acorn is not running there. Tell the user: wake %s and open Acorn. Then try again.", d.Name, seen(d, now), d.Name)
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

// unavailable is the error when no device can answer for a kind. It speaks
// about the device that is closest to working; of two, the one seen last.
func unavailable(devs []Device, kind string, now time.Time) error {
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
	if best != nil {
		err := whyNot(*best, kind, now)
		if !best.Kinds[kind].usable() || (best.Online && best.Awake) {
			return err
		}
		// The device with the switch on is away, but another one is here now
		// and only needs its switch.
		for _, d := range devs {
			if st, ok := d.Kinds[kind]; ok && !st.On && d.Online && d.Awake {
				return errorf("%v Or use another device: %v", err, whyNot(d, kind, now))
			}
		}
		return err
	}
	return errorf("%s. Tell the user this.", howToOffer(kind))
}

// howToOffer says where a kind is turned on when no device offers it yet.
func howToOffer(kind string) string {
	i := infos[kind]
	mac := "in Acorn on the Mac, Settings › Computer Use › Apple data"
	ios := "in Acorn on the iPhone, Settings › Connections"
	switch {
	case i.mac && i.ios:
		return fmt.Sprintf("No device offers %s yet. The user turns it on %s, or %s", i.name, mac, ios)
	case i.mac:
		return fmt.Sprintf("No device offers %s yet. Only a Mac can. The user turns it on %s", i.name, mac)
	}
	return fmt.Sprintf("No device offers %s yet. Only an iPhone can. The user turns it on %s", i.name, ios)
}

// request is one call to a device.
type request struct {
	call   tools.Call
	kind   string
	action string
	params map[string]any
	// device is what the model asked for (name or id), or "".
	device string
	write  bool
}

// ask sends a request to the best device. When a reading request gets no
// answer from one device, the next one is tried. A change is never tried
// twice: the first device may have done it.
func (s *Service) ask(ctx context.Context, r request, out any) (Device, error) {
	ov, err := s.Overview(ctx)
	if err != nil {
		return Device{}, err
	}
	if r.device != "" {
		for _, d := range ov.Devices {
			if d.ID == r.device || strings.EqualFold(d.Name, r.device) {
				return d, s.askDevice(ctx, d, r, out)
			}
		}
		var names []string
		for _, d := range ov.Devices {
			names = append(names, d.Name)
		}
		return Device{}, errorf("There is no device named %q. Devices with Apple data: %s. Leave device out to use the best one.", r.device, orNone(names))
	}
	list := candidates(ov.Devices, r.kind)
	if len(list) == 0 {
		return Device{}, unavailable(ov.Devices, r.kind, s.Now())
	}
	for i, d := range list {
		err = s.askDevice(ctx, d, r, out)
		if err == nil || r.write || i == len(list)-1 || !errors.Is(err, errUnreachable) {
			return d, err
		}
	}
	return Device{}, err
}

// askID sends a request to the device an id came from. params[key] gets the
// device's own id.
func (s *Service) askID(ctx context.Context, id, key string, r request, out any) (Device, error) {
	ov, err := s.Overview(ctx)
	if err != nil {
		return Device{}, err
	}
	d, raw, err := deviceOfID(ov.Devices, id)
	if err != nil {
		return d, err
	}
	p := map[string]any{}
	for k, v := range r.params {
		p[k] = v
	}
	p[key] = raw
	r.params = p
	return d, s.askDevice(ctx, d, r, out)
}

var errUnreachable = errors.New("unreachable")

type unreachable struct{ error }

func (u unreachable) Is(t error) bool { return t == errUnreachable }

func (s *Service) askDevice(ctx context.Context, d Device, r request, out any) error {
	if !d.Kinds[r.kind].usable() || !d.Online || !d.Awake {
		err := whyNot(d, r.kind, s.Now())
		if d.Kinds[r.kind].usable() {
			return unreachable{err}
		}
		return err
	}
	name := "A bot"
	if r.call.BotID == "" {
		name = "Acorn"
	} else if b, err := s.Store.Bot(ctx, r.call.BotID); err == nil {
		name = b.Name
	}
	timeout := s.ReadTimeout
	if r.write {
		timeout = s.WriteTimeout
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
		return errorf("%s sent an answer that this server does not understand. Tell the user to update Acorn on it.", d.Name)
	}
	return nil
}

// Error codes a device answers with.
const (
	codeOff        = "kind_off"
	codePermission = "permission_denied"
	codeNotFound   = "not_found"
	codeInvalid    = "invalid"
	codeReadOnly   = "read_only"
	codeUnknown    = "unknown_action"
)

func (s *Service) deviceError(d Device, r request, err error) error {
	var de *computer.DeviceError
	switch {
	case errors.As(err, &de):
		switch de.Code {
		case codeOff:
			d.Kinds = map[string]KindState{}
			return whyNot(d, r.kind, s.Now())
		case codePermission:
			// Automation (sending, new notes) has its own switch; the device
			// names it.
			if de.Message != "" {
				return errorf("%s Do not try again before the user did this.", de.Message)
			}
			return whyNot(Device{Name: d.Name, Platform: d.Platform, Kinds: map[string]KindState{r.kind: {On: true}}}, r.kind, s.Now())
		case codeNotFound:
			return errorf("%s It may have been deleted or changed. Search again for the current id.", de.Message)
		case codeUnknown:
			return errorf("Acorn on %s is too old for this. Tell the user to update it.", d.Name)
		}
		return errorf("%s", de.Message)
	case errors.Is(err, computer.ErrTimeout), errors.Is(err, computer.ErrNoDevice):
		if r.write && errors.Is(err, computer.ErrTimeout) {
			return errorf("%s did not answer in time, so it is not known whether this was done. Do not send it again. Look first (read or search) whether it is there, and tell the user.", d.Name)
		}
		if errors.Is(err, computer.ErrTimeout) && !isPhone(d) {
			return unreachable{errorf("%s did not answer in time. Try once more with a smaller range or limit. If it fails again, tell the user to check that Acorn is running on %s.", d.Name, d.Name)}
		}
		return unreachable{whyNot(d, r.kind, s.Now())}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	// An app without this feature answers in words, without a code.
	return errorf("%s could not do this: %s", d.Name, err.Error())
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
