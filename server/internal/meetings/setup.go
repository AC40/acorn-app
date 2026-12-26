package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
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

// SettingsOf reads the settings from a store. After an error they are the
// defaults.
func SettingsOf(ctx context.Context, st *store.Store) (Settings, error) {
	raw, err := st.Setting(ctx, keySettings)
	if err != nil || raw == "" {
		return defaults(), err
	}
	set := defaults()
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return defaults(), fmt.Errorf("the settings of meetings: %w", err)
	}
	return set, nil
}

// Settings returns the user's choices.
func (s *Service) Settings(ctx context.Context) Settings {
	set, err := SettingsOf(ctx, s.Store)
	if err != nil && ctx.Err() == nil {
		s.Log.Error("meetings: read the settings", "err", err)
	}
	return set
}

// ChangeSettings puts the given fields over the settings.
func (s *Service) ChangeSettings(ctx context.Context, patch json.RawMessage) error {
	s.setup.changing.Lock()
	defer s.setup.changing.Unlock()
	set, err := SettingsOf(ctx, s.Store)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(patch, &set); err != nil {
		return httpx.Invalid("The request is not valid.", err.Error())
	}
	if set.WaitMinutes < 1 || set.WaitMinutes > 120 {
		return httpx.Invalid("The bot can wait between 1 and 120 minutes.", "")
	}
	if set.AutoJoinOnly != "all" && set.AutoJoinOnly != "with_others" {
		return httpx.Invalid("autoJoinOnly must be all or with_others.", "")
	}
	if set.BotID != "" {
		if err := s.knownBot(ctx, set.BotID); err != nil {
			return err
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
	Kind    string     `json:"kind"` // device | account | feed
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
	Storage Storage          `json:"storage"`
}

// Storage is what the audio of all meetings takes on the disk.
type Storage struct {
	Bytes    int64 `json:"bytes"`
	Meetings int   `json:"meetings"`
}

// setupCommand is what the user runs on the server when the app cannot.
const setupCommand = "acorn meetings setup"

// Setup says how everything stands.
func (s *Service) Setup(ctx context.Context) Setup {
	var out Setup
	out.Settings = s.Settings(ctx)
	out.Joiner = s.joinerInfo(ctx)
	out.Transcriber.State, out.Transcriber.Message = "ready", "ElevenLabs writes down who said what."
	switch {
	case !s.Speech.Ready(ctx):
		out.Transcriber.State, out.Transcriber.Message = "needs_key", "Without an ElevenLabs key, Acorn uses the captions of the call. Recordings stay without a transcript."
	case out.Joiner.Own && out.Joiner.State == "ready" && !s.setup.reachesAcorn():
		out.Transcriber.Message = "During a call the captions are used, because the program that joins calls cannot reach Acorn. ElevenLabs writes the transcript when the call is over."
	}
	cal, err := s.calAccount(ctx)
	out.Cal.Connected = err != nil || cal.Key != "" // with an error the problem says more
	s.setup.mu.Lock()
	out.Cal.Problem = s.setup.calProblem
	s.setup.mu.Unlock()
	dates, err := s.calendar(ctx)
	if err != nil {
		s.Log.Error("meetings: read the calendar", "err", err)
	}
	out.Feeds = s.feedSources(ctx, dates)
	out.Storage = s.storage()
	return out
}

// joinerInfo puts the state of the joiner into words.
func (s *Service) joinerInfo(ctx context.Context) JoinerInfo {
	j, d := s.joiner(), s.findDocker(ctx)
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	i := JoinerInfo{State: "not_set_up", CanInstall: d != nil, Command: setupCommand, Platforms: map[string]bool{"meet": true, "teams": true, "webex": true, "zoom": false}}
	switch why := stack.Supported(); {
	case st.install != nil:
		i.State, i.Own, i.Step, i.Progress, i.Message = "installing", true, st.install.step, st.install.progress, "Setting up"
		return i
	case j == nil && st.failed != "":
		i.State, i.Own, i.Message, i.Hint = "error", true, "The setup did not finish.", st.failed
		return i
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
		return i
	}
	h := st.health
	i.State, i.Message = "ready", "Ready"
	i.Own, i.Seats, i.Version = j.own, Seats{h.status.Seats, h.status.Busy}, h.status.Version
	i.Platforms["zoom"] = !j.own || h.status.Zoom
	if !j.own {
		i.URL = j.client.URL
	}
	switch {
	case h.refused:
		i.State, i.Message, i.Hint = "error", "The program that joins calls does not accept Acorn's key.", "Connect it again."
	case !h.reachable && h.checkedAt.IsZero():
		i.Message = "Checking"
	case !h.reachable && j.own:
		i.State, i.Message, i.Hint = "unreachable", "The program that joins calls does not answer.", "It starts by itself with Docker. If this stays, set it up again."
	case !h.reachable:
		i.State, i.Message, i.Hint = "unreachable", "The Attendee at this address does not answer.", "Check that it runs."
	case j.own && d == nil && j.files != stack.Files():
		i.Hint = "This Acorn has a newer version of it. Set it up again to update."
	case j.own && h.status.Version != "" && h.status.Version != stack.Version:
		i.Hint = "This Acorn is made for version " + stack.Version + ". Set it up again to update."
	}
	return i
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

// storage measures the audio. The result is kept until a file comes or goes,
// because the setup is made anew every few seconds.
func (s *Service) storage() Storage {
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.stored != nil {
		return *st.stored
	}
	files := map[string]bool{} // the meetings that have some
	var out Storage
	root := filepath.Join(s.DataDir, "meetings")
	_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return nil
		}
		if i, err := e.Info(); err == nil {
			out.Bytes += i.Size()
			files[filepath.Dir(p)] = true
		}
		return nil
	})
	out.Meetings = len(files)
	st.stored = &out
	return out
}

func (st *setupState) forgetStorage() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.stored = nil
}

// meNames are the names the user goes by in calls, in lower case.
func (s *Service) meNames(ctx context.Context) []string {
	names, err := load[[]string](ctx, s.Store.Setting, keyMe)
	if err != nil {
		s.Log.Error("meetings: read the names of the user", "err", err)
	}
	return names
}

func (s *Service) addMeName(ctx context.Context, name string) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == "me" || strings.HasPrefix(name, "speaker ") {
		return
	}
	s.setup.changing.Lock()
	defer s.setup.changing.Unlock()
	names, err := load[[]string](ctx, s.Store.Setting, keyMe)
	if err == nil && !slices.Contains(names, name) && len(names) < 20 {
		err = s.Store.SetSetting(ctx, keyMe, string(domain.MustJSON(append(names, name))))
	}
	if err != nil {
		s.Log.Error("meetings: keep a name of the user", "err", err)
	}
}
