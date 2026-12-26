// Package attendee talks to Attendee (attendee.dev), the program that sends a
// bot into a call. It can be Acorn's own (internal/meetings/stack), one that
// the user runs, or the hosted one.
package attendee

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client is a connection to one Attendee.
type Client struct {
	URL string
	Key string
	// Storage and StorageAddr: links to recordings name the host Storage,
	// which this computer reaches at StorageAddr (own stack only).
	Storage, StorageAddr string
}

// Error is an answer that is not a success.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string { return fmt.Sprintf("attendee: %d: %s", e.Status, e.Body) }

// StatusOf returns the HTTP status of an error, or 0 when nothing answered.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

var httpClient = &http.Client{Timeout: 45 * time.Second}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Token "+c.Key)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		t := strings.TrimSpace(string(raw))
		if len(t) > 600 {
			t = t[:600]
		}
		return &Error{res.StatusCode, t}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("attendee: an answer that is not understood: %w", err)
	}
	return nil
}

// get reads an answer into a new value.
func get[T any](ctx context.Context, c *Client, path string) (T, error) {
	var v T
	err := c.do(ctx, "GET", path, nil, &v)
	return v, err
}

// Status is how the own stack stands.
type Status struct {
	Version string `json:"version"`
	Seats   int    `json:"seats"`
	Busy    int    `json:"busy"`
	Waiting int    `json:"waiting"`
	Zoom    bool   `json:"zoom"`
	// Acorn: the containers reach the Acorn server.
	Acorn *bool `json:"acorn"`
}

// Status asks the own stack.
func (c *Client) Status(ctx context.Context) (Status, error) {
	return get[Status](ctx, c, "/acorn/status")
}

// Queued reports whether a bot of the own stack still waits for a seat.
func (c *Client) Queued(ctx context.Context, id string) (bool, error) {
	a, err := get[struct {
		Queued bool `json:"queued"`
	}](ctx, c, "/acorn/queued/"+url.PathEscape(id))
	return a.Queued, err
}

// Cancel takes a bot of the own stack out of the queue for a seat; false: a
// seat has it already.
func (c *Client) Cancel(ctx context.Context, id string) (bool, error) {
	var a struct {
		Cancelled bool `json:"cancelled"`
	}
	err := c.do(ctx, "POST", "/acorn/cancel/"+url.PathEscape(id), nil, &a)
	return a.Cancelled, err
}

// SetZoom saves the keys of a Zoom app in the own stack; empty ones remove
// them.
func (c *Client) SetZoom(ctx context.Context, id, secret string) error {
	if id == "" {
		return c.do(ctx, "DELETE", "/acorn/zoom", nil, nil)
	}
	return c.do(ctx, "POST", "/acorn/zoom", map[string]string{"client_id": id, "client_secret": secret}, nil)
}

// Check asks for something harmless that needs the key.
func (c *Client) Check(ctx context.Context) error {
	return c.do(ctx, "GET", "/api/v1/bots?limit=1", nil, nil)
}

// State is where a bot is on its way through a call.
type State string

const (
	Ready            State = "ready"
	Scheduled        State = "scheduled"
	Staged           State = "staged"
	Joining          State = "joining"
	WaitingRoom      State = "waiting_room"
	NotRecording     State = "joined_not_recording"
	Recording        State = "joined_recording"
	RecordingPaused  State = "joined_recording_paused"
	PermissionDenied State = "joined_recording_permission_denied"
	JoiningBreakout  State = "joining_breakout_room"
	LeavingBreakout  State = "leaving_breakout_room"
	Leaving          State = "leaving"
	PostProcessing   State = "post_processing"
	FatalError       State = "fatal_error"
	Ended            State = "ended"
	DataDeleted      State = "data_deleted"
)

// Progress is how far a recording or a transcript is: one of these, or
// paused, complete, failed.
type Progress string

const (
	NotStarted Progress = "not_started"
	InProgress Progress = "in_progress"
)

// Event is a step of a bot.
type Event struct {
	Type      string    `json:"type"`
	SubType   string    `json:"sub_type"`
	CreatedAt time.Time `json:"created_at"`
}

// Bot is a bot in a call.
type Bot struct {
	ID                 string   `json:"id"`
	State              State    `json:"state"`
	Events             []Event  `json:"events"`
	TranscriptionState Progress `json:"transcription_state"`
	RecordingState     Progress `json:"recording_state"`
}

// Over reports whether nothing will change any more.
func (b Bot) Over() bool {
	return b.State == Ended || b.State == FatalError || b.State == DataDeleted
}

// Event returns the last event of a type.
func (b Bot) Event(kind string) *Event {
	for i := len(b.Events) - 1; i >= 0; i-- {
		if b.Events[i].Type == kind {
			return &b.Events[i]
		}
	}
	return nil
}

// Create sends a bot.
func (c *Client) Create(ctx context.Context, spec Spec) (Bot, error) {
	var b Bot
	err := c.do(ctx, "POST", "/api/v1/bots", spec, &b)
	return b, err
}

// ByKey finds the bot that was made with a deduplication key: the one that is
// not over, else the last one. Its ID is "" when there is none.
func (c *Client) ByKey(ctx context.Context, key string) (Bot, error) {
	list, err := page[Bot](ctx, c, "/api/v1/bots?deduplication_key="+url.QueryEscape(key))
	if err != nil || len(list) == 0 {
		return Bot{}, err
	}
	for _, b := range list {
		if !b.Over() {
			return b, nil
		}
	}
	return list[0], nil
}

// Bot reads a bot.
func (c *Client) Bot(ctx context.Context, id string) (Bot, error) {
	return get[Bot](ctx, c, botPath(id, ""))
}

func botPath(id, rest string) string { return "/api/v1/bots/" + url.PathEscape(id) + rest }

// Leave takes the bot out.
func (c *Client) Leave(ctx context.Context, id string) error {
	return c.do(ctx, "POST", botPath(id, "/leave"), map[string]any{}, nil)
}

// Pause and Resume stop and go on with recording.
func (c *Client) Pause(ctx context.Context, id string) error {
	return c.do(ctx, "POST", botPath(id, "/pause_recording"), map[string]any{}, nil)
}

// Resume goes on with recording.
func (c *Client) Resume(ctx context.Context, id string) error {
	return c.do(ctx, "POST", botPath(id, "/resume_recording"), map[string]any{}, nil)
}

// DeleteData removes recording and transcript from Attendee.
func (c *Client) DeleteData(ctx context.Context, id string) error {
	return c.do(ctx, "POST", botPath(id, "/delete_data"), map[string]any{}, nil)
}

// Word is a word with its time in seconds from the start of its utterance.
type Word struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Utterance is what one person said without a pause.
type Utterance struct {
	SpeakerName string `json:"speaker_name"`
	SpeakerUUID string `json:"speaker_uuid"`
	TimestampMs int64  `json:"timestamp_ms"` // Unix time
	DurationMs  int64  `json:"duration_ms"`
	// Transcription is null while it is not written down yet.
	Transcription *struct {
		Transcript string `json:"transcript"`
		Words      []Word `json:"words"`
	} `json:"transcription"`
}

// Transcript returns what was said; with after, only what is new since then.
func (c *Client) Transcript(ctx context.Context, id string, after time.Time) ([]Utterance, error) {
	p := botPath(id, "/transcript")
	if !after.IsZero() {
		p += "?updated_after=" + url.QueryEscape(after.UTC().Format("2006-01-02T15:04:05.000Z"))
	}
	return get[[]Utterance](ctx, c, p)
}

// Participant is a person who is or was in the call.
type Participant struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
	Host bool   `json:"is_host"`
}

// page reads all pages of a list.
func page[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	var out []T
	for range 40 {
		p, err := get[struct {
			Next    *string `json:"next"`
			Results []T     `json:"results"`
		}](ctx, c, path)
		if err != nil {
			return nil, err
		}
		out = append(out, p.Results...)
		if p.Next == nil || *p.Next == "" {
			return out, nil
		}
		u, err := url.Parse(*p.Next)
		if err != nil {
			return nil, fmt.Errorf("attendee: the link to the next page: %w", err)
		}
		path = u.RequestURI()
	}
	return nil, errors.New("attendee: the list does not end")
}

// Participants lists the people of a call.
func (c *Client) Participants(ctx context.Context, id string) ([]Participant, error) {
	return page[Participant](ctx, c, botPath(id, "/participants"))
}

// ParticipantEvent says that somebody came or went.
type ParticipantEvent struct {
	UUID        string `json:"participant_uuid"`
	Name        string `json:"participant_name"`
	Type        string `json:"event_type"` // join, leave, ...
	TimestampMs int64  `json:"timestamp_ms"`
}

// ParticipantEvents lists who came and went.
func (c *Client) ParticipantEvents(ctx context.Context, id string) ([]ParticipantEvent, error) {
	return page[ParticipantEvent](ctx, c, botPath(id, "/participant_events"))
}

// File is a recording at Attendee.
type File struct {
	URL string `json:"url"`
	// StartMs is the Unix time at which the recording starts.
	StartMs int64 `json:"start_timestamp_ms"`
}

// ErrNoRecording: there is none (nobody let the bot in, or nothing was heard).
var ErrNoRecording = errors.New("there is no recording")

var storageCode = regexp.MustCompile(`<Code>([A-Za-z]{1,60})</Code>`)

// File returns the recording of a bot.
func (c *Client) File(ctx context.Context, id string) (File, error) {
	var f File
	err := c.do(ctx, "GET", botPath(id, "/recording"), nil, &f)
	if StatusOf(err) == 404 {
		return f, ErrNoRecording
	}
	if err == nil && f.URL == "" {
		return f, ErrNoRecording
	}
	return f, err
}

// stalled is how long a download may bring nothing.
var stalled = 90 * time.Second

// moving is a reader that tells of each piece.
type moving struct {
	io.Reader
	piece func()
}

func (m moving) Read(p []byte) (int, error) {
	n, err := m.Reader.Read(p)
	if n > 0 {
		m.piece()
	}
	return n, err
}

// Download writes a recording to w and returns its type. It fails when fewer
// bytes come than were promised, or none for a while. A w with
// Expect(size int64) error is asked before the first byte. Errors never hold
// the link: whoever has it can load the recording.
func (c *Client) Download(ctx context.Context, f File, w io.Writer) (contentType string, n int64, err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	errStalled := fmt.Errorf("the recording stopped coming for %s", stalled)
	watch := time.AfterFunc(stalled, func() { cancel(errStalled) })
	defer watch.Stop()
	defer func() {
		var u *url.Error
		if errors.As(err, &u) {
			err = fmt.Errorf("load the recording: %w", u.Err)
		}
		if err != nil && context.Cause(ctx) == errStalled {
			err = errStalled
		}
	}()
	req, err := http.NewRequestWithContext(ctx, "GET", f.URL, nil)
	if err != nil {
		return "", 0, err
	}
	// The link is signed for the name of the storage, so only the way to it
	// changes, not the request.
	tr := http.DefaultTransport.(*http.Transport).Clone()
	d := &net.Dialer{Timeout: 15 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if c.Storage != "" && addr == c.Storage {
			addr = c.StorageAddr
		}
		return d.DialContext(ctx, network, addr)
	}
	if c.Storage != "" {
		tr.Proxy = nil
	}
	defer tr.CloseIdleConnections()
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return "", 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		code := "" // the rest of the answer can hold parts of the link
		if m := storageCode.FindSubmatch(raw); m != nil {
			code = " (" + string(m[1]) + ")"
		}
		return "", 0, &Error{res.StatusCode, "the storage does not give the recording" + code}
	}
	if x, ok := w.(interface{ Expect(int64) error }); ok && res.ContentLength > 0 {
		if err := x.Expect(res.ContentLength); err != nil {
			return "", 0, err
		}
	}
	n, err = io.Copy(w, moving{res.Body, func() { watch.Reset(stalled) }})
	if err != nil {
		return "", n, err
	}
	if want := res.Header.Get("Content-Length"); want != "" {
		if size, err := strconv.ParseInt(want, 10, 64); err == nil && size != n {
			return "", n, fmt.Errorf("the recording is cut: %d of %d bytes came", n, size)
		}
	}
	if n == 0 {
		return "", 0, ErrNoRecording
	}
	return res.Header.Get("Content-Type"), n, nil
}
