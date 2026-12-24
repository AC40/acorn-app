package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/meetings/attendee"
	"acorn/internal/meetings/stack"
	"acorn/internal/store"
)

// Settings of the store.
const (
	keySettings = "meetings"
	keyRemote   = "meetings_joiner" // sealed: address and key of an Attendee of the user
	keyFeeds    = "meetings_feeds"  // sealed: a calendar address is a secret
	keyCal      = "meetings_cal"    // sealed
	keyUpcoming = "meetings_upcoming"
	keyMe       = "meetings_me" // names the user goes by in calls
)

const defaultWait = 10 // minutes in the lobby

// Settings are the user's choices.
type Settings struct {
	BotID        string `json:"botId"`
	JoinName     string `json:"joinName"`
	AutoJoin     bool   `json:"autoJoin"`
	AutoJoinOnly string `json:"autoJoinOnly"` // all | with_others
	WriteNotes   bool   `json:"writeNotes"`
	NotesStyle   string `json:"notesStyle"`
	Language     string `json:"language"`
	Announce     string `json:"announce"`
	WaitMinutes  int    `json:"waitMinutes"`
	BackUpAudio  bool   `json:"backUpAudio"`
	OfferOnMac   bool   `json:"offerOnMac"`
	// AllBotsRead lets every bot read all meetings, not only its own.
	AllBotsRead bool `json:"allBotsRead"`
}

func defaults() Settings {
	return Settings{AutoJoinOnly: "with_others", WriteNotes: true, WaitMinutes: defaultWait, OfferOnMac: true}
}

// SettingsOf reads the settings from a store.
func SettingsOf(ctx context.Context, st *store.Store) Settings {
	set := defaults()
	if raw, err := st.Setting(ctx, keySettings); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &set)
	}
	return set
}

// Settings returns the user's choices.
func (s *Service) Settings(ctx context.Context) Settings { return SettingsOf(ctx, s.Store) }

// ChangeSettings puts the given fields over the settings.
func (s *Service) ChangeSettings(ctx context.Context, patch json.RawMessage) error {
	s.setup.changing.Lock()
	defer s.setup.changing.Unlock()
	set := s.Settings(ctx)
	if err := json.Unmarshal(patch, &set); err != nil {
		return fault(400, "invalid", "The request is not valid.", err.Error())
	}
	if set.WaitMinutes < 1 || set.WaitMinutes > 120 {
		return fault(400, "invalid", "The bot can wait between 1 and 120 minutes.", "")
	}
	if set.AutoJoinOnly != "all" && set.AutoJoinOnly != "with_others" {
		return fault(400, "invalid", "autoJoinOnly must be all or with_others.", "")
	}
	if set.BotID != "" {
		if _, err := s.Store.Bot(ctx, set.BotID); err != nil {
			return fault(400, "invalid", "This bot does not exist.", "")
		}
	}
	set.Language = language2(set.Language)
	set.JoinName, set.Announce = strings.TrimSpace(set.JoinName), strings.TrimSpace(set.Announce)
	if err := s.Store.SetSetting(ctx, keySettings, string(domain.MustJSON(set))); err != nil {
		return err
	}
	s.publishSetup(ctx)
	s.Bus.Publish(events.TypeMeetingsUpcoming, struct{}{}) // "auto" can be different now
	return nil
}

// --- the program that joins calls ---

type joiner struct {
	own         bool
	client      *attendee.Client
	callbackKey string
	files       string // which files of Acorn the own stack was made with
}

type setupState struct {
	changing sync.Mutex // one change of the setup at a time

	mu         sync.Mutex
	j          *joiner
	remote     bool
	ownStamp   time.Time // of connection.json
	seen       bool      // j was loaded
	status     attendee.Status
	reachable  bool
	missed     bool // the last question had no answer
	checkedAt  time.Time
	refused    bool // the key was not accepted
	installing bool
	step       string
	progress   float64
	failed     string // why the last setup did not work
	docker     *stack.Docker
	dockerAt   time.Time
	cancel     context.CancelFunc
	calProblem *domain.Problem
	since      map[string]time.Time // last look at a transcript
	last       string               // the setup as last published
}

func (st *setupState) zoomReady() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.status.Zoom
}

func (st *setupState) isInstalling() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.installing
}

// reachesAcorn is false when the containers said that they cannot reach this
// server (it listens only on 127.0.0.1, or a firewall is in between).
func (st *setupState) reachesAcorn() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.status.Acorn == nil || *st.status.Acorn
}

func (s *Service) joinerDir() string { return filepath.Join(s.DataDir, stack.Folder) }

type remoteJoiner struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

// joiner returns the program that joins calls, or nil. "acorn meetings
// setup" can have made or changed it meanwhile, so the file is looked at.
func (s *Service) joiner() *joiner {
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.remote && st.seen {
		return st.j
	}
	if !st.seen {
		st.seen = true
		raw, err := s.Store.OpenSetting(context.Background(), keyRemote)
		if err != nil {
			s.Log.Error("meetings: read the joiner", "err", err)
		}
		if r, ok := decode[remoteJoiner](raw); ok && r.URL != "" {
			st.j, st.remote = &joiner{client: &attendee.Client{URL: r.URL, Key: r.Key}}, true
			return st.j
		}
	}
	info, err := os.Stat(filepath.Join(s.joinerDir(), "connection.json"))
	if err != nil {
		st.j, st.ownStamp = nil, time.Time{}
		return nil
	}
	if !info.ModTime().Equal(st.ownStamp) {
		st.ownStamp, st.j, st.checkedAt = info.ModTime(), nil, time.Time{}
		c, err := stack.Load(s.joinerDir())
		switch {
		case err != nil:
			s.Log.Error("meetings: read the joiner", "err", err)
		case c.Ready:
			st.j = &joiner{own: true, callbackKey: c.CallbackKey, files: c.Files, client: &attendee.Client{URL: c.URL, Key: c.Key, Storage: c.Storage, StorageAddr: c.StorageAddr}}
		}
	}
	return st.j
}

func (s *Service) forgetJoiner() {
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	st.j, st.remote, st.seen, st.ownStamp, st.checkedAt, st.status, st.reachable, st.missed, st.refused = nil, false, false, time.Time{}, time.Time{}, attendee.Status{}, false, false, false
}

// look asks the joiner how it is.
func (s *Service) look(ctx context.Context) {
	j := s.joiner()
	st := &s.setup
	if j == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var now attendee.Status
	var err error
	if j.own {
		now, err = j.client.Status(ctx)
	} else {
		err = j.client.Check(ctx)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.j != j {
		return
	}
	st.checkedAt = s.Now()
	st.refused = attendee.StatusOf(err) == 401 || attendee.StatusOf(err) == 403
	if err == nil {
		st.reachable, st.missed, st.status = true, false, now
		return
	}
	// A busy server can miss one answer. Only the second miss in a row counts.
	st.reachable = st.reachable && !st.missed && !st.refused
	st.missed = true
}

func (s *Service) loadSetup(ctx context.Context) {
	s.spawn(func(ctx context.Context) {
		s.findDocker(ctx)
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		updated := false // once is enough: a failure shows in the setup
		for {
			st := &s.setup
			st.mu.Lock()
			age := s.Now().Sub(st.checkedAt)
			bad := !st.reachable || st.missed
			st.mu.Unlock()
			if age > 3*time.Minute || bad {
				s.look(ctx)
			}
			if !updated && s.stackIsOld(ctx) {
				updated = true
				if err := s.Install(ctx); err != nil {
					s.Log.Info("meetings: the joiner is not updated", "err", err)
				}
			}
			s.publishSetup(ctx)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}

// stackIsOld reports whether Acorn can bring its own stack up to date now. It
// takes some seconds, because the big part (the image) is the same.
func (s *Service) stackIsOld(ctx context.Context) bool {
	j, st := s.joiner(), &s.setup
	if j == nil || !j.own || j.files == stack.Files() {
		return false
	}
	st.mu.Lock()
	ok := st.reachable && !st.installing && st.docker != nil && st.status.Version == stack.Version && st.status.Busy == 0
	st.mu.Unlock()
	return ok && !s.busy(ctx)
}

func (s *Service) findDocker(ctx context.Context) *stack.Docker {
	st := &s.setup
	st.mu.Lock()
	d, at := st.docker, st.dockerAt
	st.mu.Unlock()
	if d != nil || time.Since(at) < time.Minute {
		return d
	}
	if !s.NoDocker && stack.Supported() == "" {
		d, _ = stack.FindDocker(ctx, false)
	}
	st.mu.Lock()
	st.docker, st.dockerAt = d, time.Now()
	st.mu.Unlock()
	return d
}

// --- the setup as the apps see it ---

// Seats are the places in the joiner.
type Seats struct {
	Total int `json:"total"`
	Busy  int `json:"busy"`
}

// JoinerInfo is the joiner as the apps see it.
type JoinerInfo struct {
	State      string          `json:"state"` // not_set_up | installing | ready | unreachable | error
	Own        bool            `json:"own"`
	URL        string          `json:"url,omitempty"`
	Version    string          `json:"version,omitempty"`
	Message    string          `json:"message"`
	Hint       string          `json:"hint"`
	Step       string          `json:"step,omitempty"`
	Progress   float64         `json:"progress,omitempty"`
	CanInstall bool            `json:"canInstall"`
	Command    string          `json:"command"`
	Seats      Seats           `json:"seats"`
	Platforms  map[string]bool `json:"platforms"`
}

// CalendarSource is where dates come from.
type CalendarSource struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"` // device | feed
	Name    string     `json:"name"`
	ReadAt  *time.Time `json:"readAt,omitempty"`
	Problem string     `json:"problem,omitempty"`
}

// Setup is GET /api/meetings/setup.
type Setup struct {
	Settings    Settings   `json:"settings"`
	Joiner      JoinerInfo `json:"joiner"`
	Transcriber struct {
		State   string `json:"state"`
		Message string `json:"message"`
	} `json:"transcriber"`
	Cal struct {
		Connected bool            `json:"connected"`
		Problem   *domain.Problem `json:"problem,omitempty"`
	} `json:"cal"`
	Feeds   []CalendarSource `json:"feeds"`
	Storage struct {
		Bytes    int64 `json:"bytes"`
		Meetings int   `json:"meetings"`
	} `json:"storage"`
}

// setupCommand is what the user runs on the server when the app cannot.
const setupCommand = "acorn meetings setup"

// Setup says how everything stands.
func (s *Service) Setup(ctx context.Context) Setup {
	var out Setup
	out.Settings = s.Settings(ctx)
	j := s.joiner()
	d := s.findDocker(ctx)
	st := &s.setup
	st.mu.Lock()
	i := JoinerInfo{State: "not_set_up", CanInstall: d != nil, Command: setupCommand, Platforms: map[string]bool{"meet": true, "teams": true, "webex": true, "zoom": false}}
	switch why := stack.Supported(); {
	case st.installing:
		i.State, i.Own, i.Step, i.Progress, i.Message = "installing", true, st.step, st.progress, "Setting up"
	case j == nil && st.failed != "":
		i.State, i.Own, i.Message, i.Hint = "error", true, "The setup did not finish.", st.failed
	case j == nil:
		i.Message = "Bots cannot join calls yet."
		switch {
		case why != "":
			i.Hint, i.Command = why, ""
		case d == nil:
			i.Hint = "Acorn may not use Docker on the server. Run this command there."
		default:
			i.Hint = "Acorn sets up a program on your server that joins calls. It needs about 5 GB of space and 10 to 20 minutes, once."
		}
	default:
		i.Own, i.URL = j.own, j.client.URL
		if j.own {
			i.URL = ""
		}
		i.Seats, i.Version = Seats{st.status.Seats, st.status.Busy}, st.status.Version
		i.Platforms["zoom"] = !j.own || st.status.Zoom
		switch {
		case st.refused:
			i.State, i.Message, i.Hint = "error", "The program that joins calls does not accept Acorn's key.", "Connect it again."
		case !st.reachable && st.checkedAt.IsZero():
			i.State, i.Message = "ready", "Checking"
		case !st.reachable && j.own:
			i.State, i.Message, i.Hint = "unreachable", "The program that joins calls does not answer.", "It starts by itself with Docker. If this stays, set it up again."
		case !st.reachable:
			i.State, i.Message, i.Hint = "unreachable", "The Attendee at this address does not answer.", "Check that it runs."
		case j.own && st.docker == nil && j.files != stack.Files():
			i.State, i.Message, i.Hint = "ready", "Ready", "This Acorn has a newer version of it. Set it up again to update."
		case j.own && st.status.Version != "" && st.status.Version != stack.Version:
			i.State, i.Message, i.Hint = "ready", "Ready", "This Acorn is made for version "+stack.Version+". Set it up again to update."
		default:
			i.State, i.Message = "ready", "Ready"
		}
	}
	out.Cal.Problem = st.calProblem
	noWay := j != nil && j.own && st.reachable && st.status.Acorn != nil && !*st.status.Acorn
	st.mu.Unlock()
	out.Joiner = i

	out.Transcriber.State, out.Transcriber.Message = "ready", "ElevenLabs writes down who said what."
	switch {
	case !s.Speech.Ready(ctx):
		out.Transcriber.State, out.Transcriber.Message = "needs_key", "Without an ElevenLabs key, Acorn uses the captions of the call. Recordings stay without a transcript."
	case noWay:
		out.Transcriber.Message = "During a call the captions are used, because the program that joins calls cannot reach Acorn. ElevenLabs writes the transcript when the call is over."
	}
	key, _ := s.Store.OpenSetting(ctx, keyCal)
	out.Cal.Connected = key != ""
	out.Feeds = s.feedSources(ctx)
	out.Storage.Bytes, out.Storage.Meetings = s.storage()
	return out
}

func (s *Service) publishSetup(ctx context.Context) {
	set := s.Setup(ctx)
	raw := string(domain.MustJSON(set))
	s.setup.mu.Lock()
	same := raw == s.setup.last
	s.setup.last = raw
	s.setup.mu.Unlock()
	if !same {
		s.Bus.Publish(events.TypeMeetingsSetup, set)
	}
}

func (s *Service) storage() (bytes int64, meetings int) {
	root := filepath.Join(s.DataDir, "meetings")
	dirs, _ := os.ReadDir(root)
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		any := false
		_ = filepath.WalkDir(filepath.Join(root, d.Name()), func(_ string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if i, err := e.Info(); err == nil {
					bytes, any = bytes+i.Size(), true
				}
			}
			return nil
		})
		if any {
			meetings++
		}
	}
	return bytes, meetings
}

// busy says whether a bot is on its way, in a call, or still saves one.
func (s *Service) busy(ctx context.Context) bool {
	calls, _, err := InUse(ctx, s.Store)
	return err != nil || calls > 0
}

// mayEnd says why the joiner cannot be given up now.
func (s *Service) mayEnd(ctx context.Context) error {
	calls, unsaved, err := InUse(ctx, s.Store)
	switch {
	case err != nil:
		return err
	case calls > 0:
		return fault(409, "in_a_call", "A bot is in a call now, or still saves one.", "Take it out first, or wait some minutes.")
	case unsaved > 0:
		return fault(409, "not_saved", "A recording is still only in the program that joins calls.", "Open the meeting that says so and try again, or delete it.")
	}
	return nil
}

// Install sets the own joiner up, or updates it, beside the caller.
func (s *Service) Install(ctx context.Context) error {
	if why := stack.Supported(); why != "" {
		return fault(409, "not_supported", "This server cannot run the program that joins calls.", why)
	}
	s.setup.mu.Lock()
	s.setup.dockerAt = time.Time{}
	s.setup.mu.Unlock()
	d := s.findDocker(ctx)
	if d == nil {
		return fault(409, "docker_not_usable", "Acorn may not use Docker on the server.", "Run this on the server: "+setupCommand)
	}
	if s.busy(ctx) {
		return fault(409, "in_a_call", "A bot is in a call now.", "Wait until the call is over: an update would take it out.")
	}
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.installing {
		return nil
	}
	st.installing, st.failed, st.step, st.progress = true, "", "Starting", 0
	ok := s.spawn(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Minute)
		defer cancel()
		st.mu.Lock()
		st.cancel = cancel
		st.mu.Unlock()
		// A bot that was being made just now is made; from here on they wait.
		s.sending.Lock()
		busy := s.busy(ctx)
		s.sending.Unlock() //nolint:staticcheck // only waits
		if busy {
			st.mu.Lock()
			st.installing, st.cancel = false, nil
			st.mu.Unlock()
			s.publishSetup(ctx)
			return
		}
		_, err := stack.Install(ctx, d, stack.Options{Dir: s.joinerDir(), Project: s.stackName(), AcornPort: s.Port}, func(step string, f float64) {
			st.mu.Lock()
			st.step, st.progress = step, f
			st.mu.Unlock()
			s.publishSetup(ctx)
		})
		if err == nil {
			err = s.Store.SealSetting(ctx, keyRemote, "")
		}
		s.forgetJoiner()
		s.look(context.WithoutCancel(ctx)) // the seats and keys are known before the next bot goes
		st.mu.Lock()
		st.installing, st.cancel = false, nil
		if err != nil {
			s.Log.Error("meetings: set up the joiner", "err", err)
			st.failed = domain.Truncate(err.Error(), 600)
			if ctx.Err() != nil {
				st.failed = "It was stopped. Set it up again: it goes on where it was."
			}
		}
		st.mu.Unlock()
		s.publishSetup(context.WithoutCancel(ctx))
	})
	if !ok {
		st.installing = false
		return errors.New("the server stops")
	}
	return nil
}

// stackName is the name of the containers. Two Acorns on one computer must
// not share them; the usual one has the plain name.
func (s *Service) stackName() string {
	if n := os.Getenv("ACORN_JOINER_PROJECT"); n != "" {
		return n
	}
	return "" // the one used before, or the default
}

// Connect uses an Attendee that is there already.
func (s *Service) Connect(ctx context.Context, address, key string) error {
	address, key = strings.TrimRight(strings.TrimSpace(address), "/"), strings.TrimSpace(key)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return fault(400, "invalid", "This is not an address.", "It looks like https://app.attendee.dev.")
	}
	if key == "" {
		return fault(400, "invalid", "The key is missing.", "Make one in Attendee under Settings › API Keys.")
	}
	address = strings.TrimSuffix(address, "/api/v1")
	if err := s.mayEnd(ctx); err != nil {
		return err
	}
	c := &attendee.Client{URL: address, Key: key}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.Check(cctx); err != nil {
		switch st := attendee.StatusOf(err); {
		case st == 401 || st == 403:
			return fault(400, "joiner_refused", "Attendee does not accept this key.", "Make a new one in Attendee under Settings › API Keys.")
		case st == 0:
			return fault(502, "joiner_unreachable", "Nothing answers at this address.", "Check the address, and that the server can reach it.")
		default:
			return fault(502, "joiner_unreachable", "There is no Attendee at this address.", domain.Truncate(err.Error(), 200))
		}
	}
	if err := s.Store.SealSetting(ctx, keyRemote, string(domain.MustJSON(remoteJoiner{address, key}))); err != nil {
		return err
	}
	s.changeLeftovers(ctx, func([]leftover) []leftover { return nil }) // the new one does not know them
	s.forgetJoiner()
	s.look(ctx)
	s.publishSetup(ctx)
	return nil
}

// Disconnect forgets the joiner. An own one is stopped; its image stays, so
// that a new setup is quick.
func (s *Service) Disconnect(ctx context.Context) error {
	if err := s.mayEnd(ctx); err != nil {
		return err
	}
	st := &s.setup
	st.mu.Lock()
	if st.cancel != nil {
		st.cancel()
	}
	st.failed = ""
	st.mu.Unlock()
	raw, _ := s.Store.OpenSetting(ctx, keyRemote)
	if raw != "" {
		if err := s.Store.SealSetting(ctx, keyRemote, ""); err != nil {
			return err
		}
	} else if _, err := os.Stat(s.joinerDir()); err == nil {
		d := s.findDocker(ctx)
		_, err := os.Stat(filepath.Join(s.joinerDir(), "compose.yaml"))
		if d == nil && err == nil { // else a setup broke off early: only files
			return fault(409, "docker_not_usable", "Acorn may not use Docker on the server.", "Run this on the server: acorn meetings remove")
		}
		if err := stack.Stop(ctx, d, s.joinerDir(), true); err != nil {
			return fault(502, "docker_failed", "The containers could not be stopped.", domain.Truncate(err.Error(), 300))
		}
	}
	s.changeLeftovers(ctx, func([]leftover) []leftover { return nil })
	s.forgetJoiner()
	s.publishSetup(ctx)
	return nil
}

// SetZoom gives the joiner the keys of the user's Zoom app. Acorn keeps no
// copy.
func (s *Service) SetZoom(ctx context.Context, id, secret string) error {
	j := s.joiner()
	if j == nil {
		return fault(409, "joiner_not_set_up", "Joining calls is not set up yet.", "Set it up first.")
	}
	if !j.own {
		return fault(409, "zoom_elsewhere", "This Attendee is not Acorn's own.", "Put the Zoom keys in there, under Settings › Credentials.")
	}
	id, secret = strings.TrimSpace(id), strings.TrimSpace(secret)
	if (id == "") != (secret == "") {
		return fault(400, "invalid", "Both the client ID and the client secret are needed.", "They are in the Zoom App Marketplace, in your app under App Credentials.")
	}
	if err := j.client.SetZoom(ctx, id, secret); err != nil {
		return fault(502, "joiner_unreachable", "The program that joins calls did not take the keys.", "Try again.")
	}
	s.look(ctx)
	s.publishSetup(ctx)
	return nil
}

// --- small things ---

// sinceFor is the time from which on lines are asked for. It goes back a
// little: a line is written down some seconds after it was said, and the
// other clock can be different.
func (s *Service) sinceFor(id string) time.Time {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	return s.setup.since[id]
}

func (s *Service) sawUntil(id string, at time.Time) {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if s.setup.since == nil {
		s.setup.since = map[string]time.Time{}
	}
	s.setup.since[id] = at.Add(-2 * time.Minute)
}

func (s *Service) forgetSince(id string) {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	delete(s.setup.since, id)
}

// meNames are the names the user goes by in calls, in lower case.
func (s *Service) meNames(ctx context.Context) []string {
	raw, _ := s.Store.Setting(ctx, keyMe)
	names, _ := decode[[]string](raw)
	return names
}

func (s *Service) addMeName(ctx context.Context, name string) {
	name = strings.ToLower(strings.TrimSpace(name))
	names := s.meNames(ctx)
	if name == "" || name == "me" || strings.HasPrefix(name, "speaker ") || slices.Contains(names, name) || len(names) >= 20 {
		return
	}
	_ = s.Store.SetSetting(ctx, keyMe, string(domain.MustJSON(append(names, name))))
}

// language2 is the short code of a language: "deu", "de-DE" → "de".
func language2(l string) string {
	l, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(strings.ReplaceAll(l, "_", "-"))), "-")
	if s := longLanguages[l]; s != "" {
		return s
	}
	return l
}

var longLanguages = map[string]string{
	"eng": "en", "deu": "de", "ger": "de", "fra": "fr", "fre": "fr", "spa": "es", "ita": "it", "por": "pt", "nld": "nl", "dut": "nl", "pol": "pl",
	"rus": "ru", "ukr": "uk", "tur": "tr", "swe": "sv", "dan": "da", "nor": "no", "nob": "no", "fin": "fi", "ces": "cs", "cze": "cs", "slk": "sk",
	"hun": "hu", "ron": "ro", "rum": "ro", "bul": "bg", "ell": "el", "gre": "el", "hrv": "hr", "srp": "sr", "slv": "sl", "lit": "lt", "lav": "lv", "est": "et",
	"jpn": "ja", "kor": "ko", "zho": "zh", "chi": "zh", "cmn": "zh", "hin": "hi", "ara": "ar", "heb": "he", "ind": "id", "vie": "vi", "tha": "th", "cat": "ca",
}

// captionLanguage is the code of a language for the captions of a platform
// ("" = the platform's own choice).
func captionLanguage(platform, lang string) string {
	region := map[string]string{
		"en": "US", "de": "DE", "fr": "FR", "es": "ES", "it": "IT", "pt": "BR", "nl": "NL", "pl": "PL", "ru": "RU", "uk": "UA", "tr": "TR", "sv": "SE",
		"da": "DK", "no": "NO", "fi": "FI", "cs": "CZ", "sk": "SK", "hu": "HU", "ro": "RO", "bg": "BG", "el": "GR", "hr": "HR", "sr": "RS", "sl": "SI",
		"lt": "LT", "lv": "LV", "et": "EE", "ja": "JP", "ko": "KR", "hi": "IN", "ar": "EG", "id": "ID", "vi": "VN", "th": "TH", "ca": "ES",
	}[lang]
	if region == "" || platform == domain.PlatformMeet && (lang == "hr" || lang == "da") {
		return "" // Meet has no captions in it
	}
	if lang == "no" {
		lang = "nb"
	}
	c := lang + "-" + region
	if platform == domain.PlatformTeams {
		if lang == "ar" {
			c = "ar-ae"
		}
		return strings.ToLower(c)
	}
	return c
}

// likelyLanguage is the language of the user's last calls, for captions that
// cannot find it out.
func (s *Service) likelyLanguage(ctx context.Context) string {
	list, err := s.Store.Meetings(ctx, store.MeetingFilter{Ended: true, Limit: 10})
	if err != nil {
		return ""
	}
	count, best := map[string]int{}, ""
	for _, r := range list {
		if l := r.Transcript.Language; l != "" {
			if count[l]++; count[l] > count[best] {
				best = l
			}
		}
	}
	return best
}
