package domain

import "time"

const (
	MeetingBot  = "bot"
	MeetingMac  = "mac"
	MeetingRoom = "room"
	MeetingFile = "file"
	MeetingCal  = "cal"
)

type MeetingState string

const (
	MeetingScheduled  MeetingState = "scheduled"
	MeetingJoining    MeetingState = "joining"
	MeetingWaiting    MeetingState = "waiting"
	MeetingLive       MeetingState = "live"
	MeetingPaused     MeetingState = "paused"
	MeetingProcessing MeetingState = "processing"
	MeetingDone       MeetingState = "done"
	MeetingFailed     MeetingState = "failed"
	MeetingCancelled  MeetingState = "cancelled"
)

const (
	PlatformMeet  = "meet"
	PlatformTeams = "teams"
	PlatformZoom  = "zoom"
	PlatformWebex = "webex"
	PlatformCal   = "cal"
	PlatformOther = "other"
)

const (
	PartNone    = "none"
	PartLive    = "live"
	PartWorking = "working"
	PartFinal   = "final"
	PartFailed  = "failed"
	PartWriting = "writing"
	PartReady   = "ready"
)

const (
	TranscriptScribe   = "scribe"
	TranscriptCaptions = "captions"
	TranscriptDevice   = "device"
	TranscriptCal      = "cal"
)

const (
	SpeakerPerson = "person"
	SpeakerVoice  = "voice"
	SpeakerMe     = "me"
	SpeakerOthers = "others"
)

func MeetingEnded(state MeetingState) bool {
	return state == MeetingDone || state == MeetingFailed || state == MeetingCancelled
}

type Problem struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Hint     string `json:"hint"`
	CanRetry bool   `json:"canRetry"`
}

type Meeting struct {
	ID       string       `json:"id"`
	BotID    string       `json:"botId"`
	Title    string       `json:"title"`
	Source   string       `json:"source"`
	Platform string       `json:"platform"`
	App      string       `json:"app,omitempty"`
	URL      string       `json:"url,omitempty"`
	State    MeetingState `json:"state"`
	Detail   string       `json:"detail"`
	Problem  *Problem     `json:"problem,omitempty"`

	JoinAt     *time.Time `json:"joinAt,omitempty"`
	EventID    string     `json:"eventId,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
	DurationMs int64      `json:"durationMs"`
	PausedMs   int64      `json:"pausedMs,omitempty"`

	Speakers   []MeetingSpeaker  `json:"speakers"`
	Audio      *MeetingAudio     `json:"audio,omitempty"`
	Transcript MeetingTranscript `json:"transcript"`
	Notes      MeetingNotes      `json:"notes"`

	CardItemID string    `json:"cardItemId,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

func (m Meeting) Begin() time.Time {
	switch {
	case m.StartedAt != nil:
		return *m.StartedAt
	case m.State == MeetingCancelled && m.EndedAt != nil && m.JoinAt != nil && m.EndedAt.Before(*m.JoinAt):
		return *m.EndedAt
	case m.JoinAt != nil:
		return *m.JoinAt
	}
	return m.CreatedAt
}

func (m *Meeting) Speaker(id string) *MeetingSpeaker {
	for i := range m.Speakers {
		if m.Speakers[i].ID == id {
			return &m.Speakers[i]
		}
	}
	return nil
}

func (m Meeting) Listed() Meeting {
	m.Notes.Markdown = ""
	return m
}

type MeetingSpeaker struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	IsMe  bool   `json:"isMe"`
	Here  bool   `json:"here"`
	Named bool   `json:"named,omitempty"`
	Label string `json:"label,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

type MeetingAudio struct {
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"contentType"`
}

type MeetingTranscript struct {
	State    string   `json:"state"`
	Source   string   `json:"source"`
	Language string   `json:"language"`
	Segments int      `json:"segments"`
	Problem  *Problem `json:"problem,omitempty"`
}

type MeetingNotes struct {
	State     string           `json:"state"`
	Summary   string           `json:"summary"`
	Markdown  string           `json:"markdown"`
	Actions   []MeetingAction  `json:"actions"`
	Chapters  []MeetingChapter `json:"chapters"`
	Edited    bool             `json:"edited"`
	Problem   *Problem         `json:"problem,omitempty"`
	UpdatedAt *time.Time       `json:"updatedAt,omitempty"`
}

type MeetingAction struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Owner string `json:"owner"`
	Due   string `json:"due"`
	Done  bool   `json:"done"`
	Given bool   `json:"given,omitempty"`
	Mine  bool   `json:"mine,omitempty"`
}

type MeetingChapter struct {
	AtMs  int64  `json:"atMs"`
	Title string `json:"title"`
}

type MeetingSegment struct {
	ID        string `json:"id"`
	SpeakerID string `json:"speakerId"`
	StartMs   int64  `json:"startMs"`
	EndMs     int64  `json:"endMs"`
	Text      string `json:"text"`
	Final     bool   `json:"final"`
	Edited    bool   `json:"edited,omitempty"`
	Key       string `json:"-"`
}

type MeetingHit struct {
	Meeting Meeting `json:"meeting"`
	Field   string  `json:"field"`
	Snippet string  `json:"snippet"`
	AtMs    *int64  `json:"atMs,omitempty"`
}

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
	Notes      string       `json:"notes"`
	Summary    string       `json:"summary,omitempty"`
	Actions    int          `json:"actions,omitempty"`
	Problem    *Problem     `json:"problem,omitempty"`
}
