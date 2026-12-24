// Package computer brokers client-computer actions: it sends a
// computer.request to an online device over the WebSocket and waits for the
// matching computer.response.
package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// Sender delivers targeted WebSocket messages (implemented by events.Hub).
type Sender interface {
	SendTo(deviceID, typ string, data any) error
	Online(deviceID string) bool
}

// Response is the client's answer.
type Response struct {
	RequestID string          `json:"requestId"`
	OK        bool            `json:"ok"`
	Result    json.RawMessage `json:"result"`
	Error     *string         `json:"error"`
	// Code names the kind of error for the server ("permission_denied").
	// Only requests for Apple data set it.
	Code string `json:"code,omitempty"`
}

// Request is what is sent to the device.
type Request struct {
	RequestID string `json:"requestId"`
	BotID     string `json:"botId"`
	BotName   string `json:"botName"`
	Action    string `json:"action"`
	Params    any    `json:"params"`
}

type pending struct {
	deviceID string
	ch       chan Response
}

// Broker sends requests and matches responses.
type Broker struct {
	sender Sender
	store  *store.Store

	// DefaultTimeout bounds a request without its own timeout.
	DefaultTimeout time.Duration

	mu      sync.Mutex
	pending map[string]pending
}

// New returns a broker.
func New(sender Sender, s *store.Store) *Broker {
	return &Broker{sender: sender, store: s, DefaultTimeout: 60 * time.Second, pending: map[string]pending{}}
}

// Errors returned to tools (their text is shown to the model).
var (
	ErrNoDevice = errors.New("no computer is available: ask the user to open the Acorn app on their Mac and turn on \"Let bots use this Mac\"")
	ErrTimeout  = errors.New("the computer did not answer in time")
)

// DeviceError is an error of the device that names its kind.
type DeviceError struct{ Code, Message string }

func (e *DeviceError) Error() string { return e.Message }

// Devices returns devices that are online with the computer enabled.
func (b *Broker) Devices(ctx context.Context) ([]domain.Device, error) {
	all, err := b.store.Devices(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.Device
	for _, d := range all {
		d.Online = b.sender.Online(d.ID)
		if d.Online && d.Computer != nil && d.Computer.Enabled {
			out = append(out, d)
		}
	}
	return out, nil
}

// Pick chooses a device by id or name ("" = the first available).
func (b *Broker) Pick(ctx context.Context, ref string) (domain.Device, error) {
	ds, err := b.Devices(ctx)
	if err != nil {
		return domain.Device{}, err
	}
	if len(ds) == 0 {
		return domain.Device{}, ErrNoDevice
	}
	if ref == "" {
		return ds[0], nil
	}
	for _, d := range ds {
		if d.ID == ref || strings.EqualFold(d.Name, ref) || (d.Computer != nil && strings.EqualFold(d.Computer.DisplayName, ref)) {
			return d, nil
		}
	}
	return domain.Device{}, fmt.Errorf("the computer %q is not available", ref)
}

// Do sends an action to a device and waits for the result.
func (b *Broker) Do(ctx context.Context, deviceID, botID, botName, action string, params any, timeout time.Duration) (json.RawMessage, error) {
	if timeout <= 0 {
		timeout = b.DefaultTimeout
	}
	req := Request{RequestID: domain.NewID(), BotID: botID, BotName: botName, Action: action, Params: params}
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	ch := make(chan Response, 1)
	b.mu.Lock()
	b.pending[req.RequestID] = pending{deviceID: deviceID, ch: ch}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, req.RequestID)
		b.mu.Unlock()
	}()
	if err := b.sender.SendTo(deviceID, events.TypeComputerRequest, req); err != nil {
		if errors.Is(err, events.ErrOffline) {
			return nil, ErrNoDevice
		}
		return nil, err
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case resp := <-ch:
		if !resp.OK {
			msg := "the computer reported an error"
			if resp.Error != nil && *resp.Error != "" {
				msg = *resp.Error
			}
			if resp.Code != "" {
				return nil, &DeviceError{Code: resp.Code, Message: msg}
			}
			return nil, errors.New(msg)
		}
		return resp.Result, nil
	case <-t.C:
		_ = b.sender.SendTo(deviceID, events.TypeComputerCancel, map[string]string{"requestId": req.RequestID})
		return nil, ErrTimeout
	case <-ctx.Done():
		_ = b.sender.SendTo(deviceID, events.TypeComputerCancel, map[string]string{"requestId": req.RequestID})
		return nil, ctx.Err()
	}
}

// HandleResponse is the WebSocket handler for computer.response.
func (b *Broker) HandleResponse(_ context.Context, deviceID string, data json.RawMessage) {
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		return
	}
	b.mu.Lock()
	p, ok := b.pending[r.RequestID]
	b.mu.Unlock()
	if !ok || p.deviceID != deviceID {
		return // unknown, late, or from another device
	}
	select {
	case p.ch <- r:
	default:
	}
}

// HandleStatus is the WebSocket handler for computer.status.
func (b *Broker) HandleStatus(ctx context.Context, deviceID string, data json.RawMessage) {
	var c domain.ComputerCapabilities
	if err := json.Unmarshal(data, &c); err != nil {
		return
	}
	_, _ = b.store.UpdateDevice(ctx, deviceID, store.DevicePatch{Computer: &c})
}
