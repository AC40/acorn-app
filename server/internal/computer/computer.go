package computer

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

type Sender interface {
	SendTo(deviceID, typ string, data any) error
	Online(deviceID string) bool
}

type Response struct {
	RequestID string          `json:"requestId"`
	OK        bool            `json:"ok"`
	Result    json.RawMessage `json:"result"`
	Error     *string         `json:"error"`
	Code      string          `json:"code,omitempty"`
}

type Request struct {
	RequestID string `json:"requestId"`
	BotID     string `json:"botId"`
	BotName   string `json:"botName"`
	ThreadID  string `json:"threadId,omitempty"`
	Action    string `json:"action"`
	Params    any    `json:"params"`
}

type pending struct {
	deviceID string
	ch       chan Response
}

const defaultTimeout = 60 * time.Second

type Broker struct {
	sender Sender
	store  *store.Store
	log    *slog.Logger

	mu      sync.Mutex
	pending map[string]pending
}

func New(sender Sender, s *store.Store, log *slog.Logger) *Broker {
	return &Broker{sender: sender, store: s, log: log, pending: map[string]pending{}}
}

var (
	ErrNoDevice = errors.New("no computer is available: ask the user to open the Acorn app on their Mac and turn on \"Let bots use this Mac\"")
	ErrTimeout  = errors.New("the computer did not answer in time")
)

type DeviceError struct{ Code, Message string }

func (e *DeviceError) Error() string {
	if e.Message == "" {
		return "the computer reported an error (" + e.Code + ")"
	}
	return e.Message
}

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
		if d.ID == ref || strings.EqualFold(d.Name, ref) || strings.EqualFold(d.Computer.DisplayName, ref) {
			return d, nil
		}
	}
	return domain.Device{}, fmt.Errorf("the computer %q is not available", ref)
}

func (b *Broker) Do(ctx context.Context, deviceID, botID, botName, action string, params any, timeout time.Duration) (json.RawMessage, error) {
	return b.DoIn(ctx, "", deviceID, botID, botName, action, params, timeout)
}

func (b *Broker) DoIn(ctx context.Context, threadID, deviceID, botID, botName, action string, params any, timeout time.Duration) (json.RawMessage, error) {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	req := Request{RequestID: domain.NewID(), BotID: botID, BotName: botName, ThreadID: threadID, Action: action, Params: params}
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
			msg := ""
			if resp.Error != nil {
				msg = *resp.Error
			}
			if resp.Code != "" {
				return nil, &DeviceError{Code: resp.Code, Message: msg}
			}
			return nil, errors.New(cmp.Or(msg, "the computer reported an error"))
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

func (b *Broker) HandleResponse(_ context.Context, deviceID string, data json.RawMessage) {
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		b.log.Warn("computer: unreadable response", "device", deviceID, "err", err)
		return
	}
	b.mu.Lock()
	p, ok := b.pending[r.RequestID]
	b.mu.Unlock()
	if !ok || p.deviceID != deviceID {
		return
	}
	select {
	case p.ch <- r:
	default:
	}
}

func (b *Broker) HandleStatus(ctx context.Context, deviceID string, data json.RawMessage) {
	var c domain.ComputerCapabilities
	if err := json.Unmarshal(data, &c); err != nil {
		b.log.Warn("computer: unreadable status", "device", deviceID, "err", err)
		return
	}
	if _, err := b.store.UpdateDevice(ctx, deviceID, store.DevicePatch{Computer: &c}); err != nil {
		b.log.Error("computer: store the status", "device", deviceID, "err", err)
	}
}
