package domain

import "time"

// How a call got into Acorn (Meeting.Source).
const (
	MeetingBot  = "bot"  // a bot joined it
	MeetingMac  = "mac"  // a Mac recorded the sound of the call
	MeetingRoom = "room" // a device recorded a talk with its microphone
	MeetingFile = "file" // the user gave a recording
	MeetingCal  = "cal"  // Cal.com recorded it
)

// MeetingState says where a meeting stands.
type MeetingState string

const (
	MeetingScheduled  MeetingState = "scheduled"
	MeetingJoining    MeetingState = "joining"
	MeetingWaiting    MeetingState = "waiting" // in the lobby
	MeetingLive       MeetingState = "live"
	MeetingPaused     MeetingState = "paused"
	MeetingProcessing MeetingState = "processing" // the audio is fetched, the transcript made
	MeetingDone       MeetingState = "done"
	MeetingFailed     MeetingState = "failed"
	MeetingCancelled  MeetingState = "cancelled"
)

// Call platforms (Meeting.Platform).
const (
	PlatformMeet  = "meet"
	PlatformTeams = "teams"
	PlatformZoom  = "zoom"
	PlatformWebex = "webex"
	PlatformCal   = "cal"
	PlatformOther = "other"
)

// States of a transcript and of notes.
const (
	PartNone    = "none"
	PartLive    = "live"
	PartWorking = "working"
	PartFinal   = "final"
	PartFailed  = "failed"
	PartWriting = "writing"
	PartReady   = "ready"
)

// Where a transcript comes from.
const (
	TranscriptScribe   = "scribe"   // ElevenLabs
	TranscriptCaptions = "captions" // the call's own captions
	TranscriptDevice   = "device"   // speech recognition of the recording device
	TranscriptCal      = "cal"
)

// Where the server knows a speaker from (MeetingSpeaker.Kind).
const (
	SpeakerPerson = "person" // the call shows the name
	SpeakerVoice  = "voice"  // speech recognition told a voice apart
	SpeakerMe     = "me"     // the microphone of the recording device
	SpeakerOthers = "others" // the rest of the sound of that device
)

// MeetingEnded reports whether a state is final.
func MeetingEnded(state MeetingState) bool {
	return state == MeetingDone || state == MeetingFailed || state == MeetingCancelled
}

// Problem says what went wrong and what helps.
type Problem struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Hint     string `json:"hint"`
	CanRetry bool   `json:"canRetry"`
}

// Meeting is a call: planned, running or over.
type Meeting struct {
	ID       string       `json:"id"`
	BotID    string       `json:"botId"`
	Title    string       `json:"title"`
	Source   string       `json:"source"`
	Platform string       `json:"platform"`
	App      string       `json:"app,omitempty"` // the app that was recorded
	URL      string       `json:"url,omitempty"`
	State    MeetingState `json:"state"`
	Detail   string       `json:"detail"` // the state in words
	Problem  *Problem     `json:"problem,omitempty"`

	JoinAt     *time.Time `json:"joinAt,omitempty"`
	EventID    string     `json:"eventId,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
	DurationMs int64      `json:"durationMs"`
	// PausedMs is how long the recording rested so far. A running clock is the
	// time since StartedAt without it.
	PausedMs int64 `json:"pausedMs,omitempty"`

	Speakers   []MeetingSpeaker  `json:"speakers"`
	Audio      *MeetingAudio     `json:"audio,omitempty"`
	Transcript MeetingTranscript `json:"transcript"`
	Notes      MeetingNotes      `json:"notes"`

	CardItemID string    `json:"cardItemId,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Begin is the time a meeting is listed under.
func (m Meeting) Begin() time.Time {
	switch {
	case m.StartedAt != nil:
		return *m.StartedAt
	case m.State == MeetingCancelled && m.EndedAt != nil && m.JoinAt != nil && m.EndedAt.Before(*m.JoinAt):
		return *m.EndedAt // a planned call that will not be is in the past
	case m.JoinAt != nil:
		return *m.JoinAt
	}
	return m.CreatedAt
}

// Speaker returns the speaker with an id.
func (m *Meeting) Speaker(id string) *MeetingSpeaker {
	for i := range m.Speakers {
		if m.Speakers[i].ID == id {
			return &m.Speakers[i]
		}
	}
	return nil
}

// Listed is the meeting as lists and events show it.
func (m Meeting) Listed() Meeting {
	m.Notes.Markdown = ""
	return m
}

// MeetingSpeaker is a person in a call.
type MeetingSpeaker struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	IsMe bool   `json:"isMe"`
	Here bool   `json:"here"` // in the call now
	// Named: the user or the bot gave the name; a new transcript keeps it.
	Named bool `json:"named,omitempty"`
	// Label is the name at the source (the call, or "speaker_0"), Kind the
	// source.
	Label string `json:"label,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

// MeetingAudio is the sound to play.
type MeetingAudio struct {
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"contentType"`
}

// MeetingTranscript says how the transcript stands; the lines are separate.
type MeetingTranscript struct {
	State    string   `json:"state"`
	Source   string   `json:"source"`
	Language string   `json:"language"`
	Segments int      `json:"segments"`
	Problem  *Problem `json:"problem,omitempty"`
}

// MeetingNotes is what the bot wrote about a call.
type MeetingNotes struct {
	State     string           `json:"state"`
	Summary   string           `json:"summary"`
	Markdown  string           `json:"markdown"`
	Actions   []MeetingAction  `json:"actions"`
	Chapters  []MeetingChapter `json:"chapters"`
	Edited    bool             `json:"edited"` // the user changed them
	Problem   *Problem         `json:"problem,omitempty"`
	UpdatedAt *time.Time       `json:"updatedAt,omitempty"`
}

// MeetingAction is something that somebody said they would do.
type MeetingAction struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Owner string `json:"owner"`
	Due   string `json:"due"`
	Done  bool   `json:"done"`
	// Given: the action went to a bot.
	Given bool `json:"given,omitempty"`
	// Mine: the user does it. The server sets it from Owner.
	Mine bool `json:"mine,omitempty"`
}

// MeetingChapter is a part of a call.
type MeetingChapter struct {
	AtMs  int64  `json:"atMs"`
	Title string `json:"title"`
}

// MeetingSegment is a line of a transcript.
type MeetingSegment struct {
	ID        string `json:"id"`
	SpeakerID string `json:"speakerId"`
	StartMs   int64  `json:"startMs"`
	EndMs     int64  `json:"endMs"`
	Text      string `json:"text"`
	Final     bool   `json:"final"`
	Edited    bool   `json:"edited,omitempty"`
	// Key is the name of the line at its source.
	Key string `json:"-"`
}

// MeetingHit is a place that a search found.
type MeetingHit struct {
	Meeting Meeting `json:"meeting"`
	Field   string  `json:"field"` // title | notes | transcript
	Snippet string  `json:"snippet"`
	AtMs    *int64  `json:"atMs,omitempty"`
}

// MeetingCardData is Item.Data for KindMeeting.
type MeetingCardData struct {
	MeetingID  string       `json:"meetingId"`
	Title      string       `json:"title"`
	Platform   string       `json:"platform"`
	Source     string       `json:"source"`
	State      MeetingState `json:"state"`
	Detail     string       `json:"detail"`
	StartedAt  *time.Time   `json:"startedAt,omitempty"`
	JoinAt     *time.Time   `json:"joinAt,omitempty"`
	DurationMs int64        `json:"durationMs"`
	PausedMs   int64        `json:"pausedMs,omitempty"`
	Notes      string       `json:"notes"` // state of the notes
	Summary    string       `json:"summary,omitempty"`
	Actions    int          `json:"actions,omitempty"`
	Problem    *Problem     `json:"problem,omitempty"`
}
