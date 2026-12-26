package api

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base32"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

func (s *Server) deviceRoutes() {
	s.mux.HandleFunc("GET /connect", s.connectPage)
	s.public("POST /api/pair", s.pair)
	s.device("GET /api/devices", s.listDevices)
	s.device("DELETE /api/devices/{id}", s.deleteDevice)
	s.device("POST /api/devices/pairing-code", s.newPairingCode)
	s.device("PATCH /api/devices/me", s.patchMe)
	s.device("PATCH /api/devices/{id}", s.patchDevice)
	s.device("GET /api/device-settings", s.getDeviceSettings)
	s.device("PUT /api/device-settings", s.putDeviceSettings)
}

// tryPair counts a try before the code is looked up, so that tries sent
// together count, too: at most 10 a minute. A right code is taken off again.
func (s *Server) tryPair() (ok bool, right func()) {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	now := time.Now()
	s.pairFail = slices.DeleteFunc(s.pairFail, func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if len(s.pairFail) >= 10 {
		return false, nil
	}
	s.pairFail = append(s.pairFail, now)
	return true, func() {
		s.pairMu.Lock()
		defer s.pairMu.Unlock()
		if i := slices.Index(s.pairFail, now); i >= 0 {
			s.pairFail = slices.Delete(s.pairFail, i, i+1)
		}
	}
}

func (s *Server) pair(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code       string `json:"code"`
		DeviceName string `json:"deviceName"`
		Platform   string `json:"platform"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	code := strings.ReplaceAll(strings.TrimSpace(in.Code), " ", "")
	switch in.Platform {
	case domain.PlatformMacOS, domain.PlatformIOS, domain.PlatformCLI:
	default:
		return invalidErr("platform must be macos, ios or cli")
	}
	name := strings.TrimSpace(in.DeviceName)
	if name == "" {
		name = "My " + in.Platform
	}
	ctx := r.Context()
	right := func() {}
	// The code of a link is too long to guess, so wrong tries of somebody
	// else do not block it.
	if len(code) < 20 {
		ok, done := s.tryPair()
		if !ok {
			return httpx.Err(429, "too_many_attempts", "Too many wrong pairing codes.", "Wait a minute, then try again with a new code from \"acorn pair\".")
		}
		right = done
	}
	rights, err := s.Store.UsePairingCode(ctx, code, domain.Now())
	if errors.Is(err, store.ErrNotFound) {
		return httpx.Err(400, "invalid_code", "This pairing code is wrong or has expired.",
			"Run \"acorn pair\" on the server to get a new code. Codes work for 10 minutes.")
	}
	if err != nil {
		return err
	}
	right()
	token, hash := auth.NewDeviceToken()
	now := domain.Now()
	d := domain.Device{ID: domain.NewID(), Name: name, Platform: in.Platform, CreatedAt: now, LastSeenAt: now, Rights: rights}
	if err := s.Store.CreateDevice(ctx, d, hash); err != nil {
		return err
	}
	_ = s.Store.SetSetting(ctx, SettingSetupComplete, "1")
	info := s.serverInfo(ctx)
	if rights != domain.RightsAll {
		info.DataDir = ""
	}
	httpx.Write(w, 200, map[string]any{"token": token, "device": d, "server": info})
	return nil
}

// listDevices: a limited device sees only itself.
func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) error {
	if err := s.signOutIdle(r.Context()); err != nil {
		return err
	}
	ds, err := s.Store.Devices(r.Context())
	if err != nil {
		return err
	}
	if !mayAll(r) {
		ds = slices.DeleteFunc(ds, func(d domain.Device) bool { return d.ID != deviceID(r) })
	}
	for i := range ds {
		ds[i].Online = s.Hub.Online(ds[i].ID)
	}
	httpx.Write(w, 200, ds)
	return nil
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if id != deviceID(r) && !mayAll(r) {
		return limitedErr(domain.RightsAll)
	}
	if err := s.Store.DeleteDevice(r.Context(), id); err != nil {
		return toNotFound(err, "device")
	}
	s.Hub.Disconnect(id)
	w.WriteHeader(204)
	return nil
}

// PairingCodeTTL is how long a pairing code works.
const PairingCodeTTL = 10 * time.Minute

// NewPairingCode stores and returns a fresh pairing code for a device with
// these rights.
func NewPairingCode(ctx context.Context, st *store.Store, rights domain.Rights) (string, time.Time, error) {
	_ = st.PrunePairingCodes(ctx, domain.Now())
	exp := domain.Now().Add(PairingCodeTTL)
	for range 10 {
		code := auth.NewPairingCode()
		if err := st.CreatePairingCode(ctx, code, rights, exp); !errors.Is(err, store.ErrConflict) {
			return code, exp, err
		}
	}
	return "", exp, errors.New("api: ten new pairing codes in a row were taken")
}

func (s *Server) newPairingCode(w http.ResponseWriter, r *http.Request) error {
	in := struct {
		Rights domain.Rights `json:"rights"`
	}{domain.RightsAll}
	if err := decodeOptional(r, &in); err != nil { // apps from before device rights send nothing
		return err
	}
	if !in.Rights.Valid() {
		return invalidErr("rights must be all, approve or chat")
	}
	code, exp, err := NewPairingCode(r.Context(), s.Store, in.Rights)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"code": code, "expiresAt": exp, "rights": in.Rights})
	return nil
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name     *string                      `json:"name"`
		Computer *domain.ComputerCapabilities `json:"computer"`
		// Timezone is the IANA zone of the device ("Europe/Berlin"). It
		// becomes the user's time zone: bots read clock times in it.
		Timezone *string `json:"timezone"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !mayAll(r) {
		// The clock of the user and their computer are not for a guest.
		in.Timezone, in.Computer = nil, nil
	}
	if in.Timezone != nil {
		if err := usertz.Set(r.Context(), s.Store, *in.Timezone); err != nil {
			return err
		}
	}
	id := auth.DeviceFrom(r.Context())
	d, err := s.Store.UpdateDevice(r.Context(), id, store.DevicePatch{Name: in.Name, Computer: in.Computer})
	if err != nil {
		return err
	}
	d.Online = s.Hub.Online(d.ID)
	httpx.Write(w, 200, d)
	return nil
}

// NewPairingLink stores a long code for one device, for a link that is sent
// to somebody. Nobody guesses it, so it may work longer than six digits.
func NewPairingLink(ctx context.Context, st *store.Store, rights domain.Rights, ttl time.Duration) (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := strings.ToLower(base32.StdEncoding.EncodeToString(b))
	return code, st.CreatePairingCode(ctx, code, rights, domain.Now().Add(ttl))
}

// ConnectLink is the page that opens the app with the code. The code is
// behind "#", so browsers do not send it to any server.
func ConnectLink(server, code string) string {
	return strings.TrimRight(server, "/") + "/connect#" + code
}

//go:embed connect.html
var connectHTML []byte

func (s *Server) connectPage(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'")
	_, _ = w.Write(connectHTML)
}

func deviceID(r *http.Request) string { return auth.DeviceFrom(r.Context()) }

// decidedBy names the device that answers.
func decidedBy(r *http.Request) string {
	name, _ := r.Context().Value(deviceNameKey).(string)
	return name
}
