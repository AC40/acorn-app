package attendee

type Spec struct {
	MeetingURL    string            `json:"meeting_url"`
	BotName       string            `json:"bot_name"`
	Recording     RecordingSpec     `json:"recording_settings"`
	Transcription TranscriptionSpec `json:"transcription_settings"`
	Metadata      map[string]string `json:"metadata"`
	Key           string            `json:"deduplication_key"`
	Leave         LeaveSpec         `json:"automatic_leave_settings"`
	Meet          *MeetSpec         `json:"google_meet_settings,omitempty"`
	Zoom          *ZoomSpec         `json:"zoom_settings,omitempty"`
	ChatMessage   *ChatMessage      `json:"bot_chat_message,omitempty"`
}

type RecordingSpec struct {
	Format string `json:"format"`
}

type TranscriptionSpec struct {
	Captions *CaptionsSpec `json:"meeting_closed_captions,omitempty"`
	Callback *CallbackSpec `json:"custom_async_v2,omitempty"`
}

type CaptionsSpec struct {
	MeetLanguage  string `json:"google_meet_language,omitempty"`
	TeamsLanguage string `json:"teams_language,omitempty"`
}

type CallbackSpec struct {
	Headers  map[string]string `json:"headers"`
	FormData map[string]string `json:"form_data"`
}

type LeaveSpec struct {
	WaitingRoom int      `json:"waiting_room_timeout_seconds"`
	NoHost      int      `json:"wait_for_host_to_start_meeting_timeout_seconds"`
	Alone       int      `json:"only_participant_in_meeting_timeout_seconds"`
	Silence     int      `json:"silence_timeout_seconds"`
	MaxUptime   int      `json:"max_uptime_seconds"`
	BotKeywords []string `json:"bot_keywords"`
}

type MeetSpec struct {
	InteractionMode string `json:"ui_interaction_mode"`
}

type ZoomSpec struct {
	SDK string `json:"sdk"`
}

type ChatMessage struct {
	To      string `json:"to"`
	Message string `json:"message"`
}
