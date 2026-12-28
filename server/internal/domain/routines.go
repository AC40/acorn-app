package domain

import (
	"encoding/json"
	"time"
)

const (
	ScheduleCron     = "cron"
	ScheduleInterval = "interval"
	ScheduleOnce     = "once"
)

type Schedule struct {
	Type         string     `json:"type"`
	Cron         string     `json:"cron,omitempty"`
	Timezone     string     `json:"timezone,omitempty"`
	EverySeconds int64      `json:"everySeconds,omitempty"`
	At           *time.Time `json:"at,omitempty"`
}

const (
	NotifyAlways     = "always"
	NotifyOnFindings = "on_findings"
	NotifyNever      = "never"
)

type RoutineInput struct {
	BotID    string    `json:"botId"`
	Name     string    `json:"name"`
	Prompt   string    `json:"prompt"`
	Triggers []Trigger `json:"triggers"`
	Enabled  bool      `json:"enabled"`
	Notify   string    `json:"notify"`
	RoutineOptions
}

type RoutinePatch struct {
	Name     *string    `json:"name,omitempty"`
	Prompt   *string    `json:"prompt,omitempty"`
	Triggers *[]Trigger `json:"triggers,omitempty"`
	Enabled  *bool      `json:"enabled,omitempty"`
	Notify   *string    `json:"notify,omitempty"`
	RoutineOptionsPatch
}

type RoutineMaker string

const (
	CreatedByUser  RoutineMaker = "user"
	CreatedByBot   RoutineMaker = "bot"
	CreatedByChief RoutineMaker = "chief"
)

type Routine struct {
	RoutineInput
	ID            string       `json:"id"`
	Schedule      Schedule     `json:"schedule,omitzero"`
	CreatedBy     RoutineMaker `json:"createdBy"`
	LastRunAt     *time.Time   `json:"lastRunAt"`
	NextRunAt     *time.Time   `json:"nextRunAt"`
	LastStatus    *RunStatus   `json:"lastStatus"`
	HumanSchedule string       `json:"humanSchedule"`
	Running       bool         `json:"running"`
	RoutineProgress
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type TriggerType string

const (
	TriggerSchedule TriggerType = "schedule"
	TriggerWebhook  TriggerType = "webhook"
	TriggerWatch    TriggerType = "watch"
	TriggerEvent    TriggerType = "event"
	TriggerManual   TriggerType = "manual"
)

type Trigger struct {
	ID        string         `json:"id"`
	Type      TriggerType    `json:"type"`
	Schedule  *Schedule      `json:"schedule,omitempty"`
	Webhook   *WebhookConfig `json:"webhook,omitempty"`
	Watch     *WatchConfig   `json:"watch,omitempty"`
	Event     *EventConfig   `json:"event,omitempty"`
	Paused    bool           `json:"paused"`
	HumanText string         `json:"humanText"`
	State     TriggerState   `json:"state"`
	CreatedAt time.Time      `json:"createdAt"`

	RoutineID string `json:"-"`
}

type WebhookConfig struct {
	URL     string `json:"url"`
	KeyHint string `json:"keyHint"`
	Signed  bool   `json:"signed"`
}

type Filter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op,omitempty"`
	Values []string `json:"values"`
}

const (
	OpIs       = "is"
	OpContains = "contains"
	OpNot      = "not"
)

type EventConfig struct {
	Source      string   `json:"source"`
	AccountID   string   `json:"accountId,omitempty"`
	Events      []string `json:"events"`
	Filters     []Filter `json:"filters,omitempty"`
	Repos       []string `json:"repos,omitempty"`
	Folder      string   `json:"folder,omitempty"`
	LeadMinutes int      `json:"leadMinutes,omitempty"`
	URL         string   `json:"url,omitempty"`
	Signed      bool     `json:"signed,omitempty"`
}

type EventAccount struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Name      string    `json:"name"`
	Address   string    `json:"address,omitempty"`
	User      string    `json:"user,omitempty"`
	Host      string    `json:"host,omitempty"`
	Port      int       `json:"port,omitempty"`
	SecretID  string    `json:"secretId,omitempty"`
	Hint      string    `json:"hint,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

const (
	WatchURL     = "url"
	WatchCommand = "command"
	WatchFile    = "file"
	WatchMCP     = "mcp"
)

type WatchConfig struct {
	Source        WatchSource `json:"source"`
	EverySeconds  int64       `json:"everySeconds"`
	PostNoChanges bool        `json:"postNoChanges"`
}

type WatchSource struct {
	Kind         string          `json:"kind"`
	URL          string          `json:"url,omitempty"`
	Selector     string          `json:"selector,omitempty"`
	Contains     string          `json:"contains,omitempty"`
	Command      string          `json:"command,omitempty"`
	Path         string          `json:"path,omitempty"`
	ConnectionID string          `json:"connectionId,omitempty"`
	Tool         string          `json:"tool,omitempty"`
	Arguments    json.RawMessage `json:"arguments,omitempty"`
}

type TriggerState struct {
	NextRunAt    *time.Time `json:"nextRunAt"`
	LastFiredAt  *time.Time `json:"lastFiredAt"`
	PausedReason *string    `json:"pausedReason"`
	PausedItemID *string    `json:"pausedItemId,omitempty"`
	LastCheckAt  *time.Time `json:"lastCheckAt,omitempty"`
	LastChangeAt *time.Time `json:"lastChangeAt,omitempty"`
	LastError    *string    `json:"lastError,omitempty"`
	Failures     int        `json:"failures,omitempty"`
	HasBaseline  bool       `json:"hasBaseline,omitempty"`
	GroupUntil   *time.Time `json:"groupUntil,omitempty"`
	Waiting      int        `json:"waiting,omitempty"`
}

type RunStatus string

const (
	RunRunning RunStatus = "running"
	RunOK      RunStatus = "ok"
	RunError   RunStatus = "error"
	RunSkipped RunStatus = "skipped"
)

type RoutineRun struct {
	ID           string      `json:"id"`
	RoutineID    string      `json:"routineId"`
	StartedAt    time.Time   `json:"startedAt"`
	FinishedAt   *time.Time  `json:"finishedAt"`
	Status       RunStatus   `json:"status"`
	ItemID       *string     `json:"itemId"`
	ItemSeq      *int64      `json:"itemSeq"`
	ScheduledFor time.Time   `json:"scheduledFor"`
	Trigger      TriggerType `json:"trigger"`
	TriggerID    *string     `json:"triggerId"`
	Detail       *string     `json:"detail"`
	Reason       *string     `json:"reason"`
	Missed       int         `json:"missed,omitempty"`
	Context      string      `json:"-"`
	Senders      []string    `json:"-"`
}

const (
	MissedRunOnce = "run_once"
	MissedSkip    = "skip"
	MissedTell    = "tell"
)

type RoutineOptions struct {
	Brain    *Brain     `json:"brain,omitempty"`
	Beside   bool       `json:"beside,omitempty"`
	Missed   string     `json:"missed,omitempty"`
	EndsAt   *time.Time `json:"endsAt,omitempty"`
	MaxRuns  int        `json:"maxRuns,omitempty"`
	Remember *bool      `json:"remember,omitempty"`
}

func (o RoutineOptions) Remembers() bool { return o.Remember == nil || *o.Remember }

type RoutineOptionsPatch struct {
	Brain    Optional[Brain]     `json:"brain"`
	Beside   *bool               `json:"beside,omitempty"`
	Missed   *string             `json:"missed,omitempty"`
	EndsAt   Optional[time.Time] `json:"endsAt"`
	MaxRuns  Optional[int]       `json:"maxRuns"`
	Remember *bool               `json:"remember,omitempty"`
}

func (p RoutineOptionsPatch) Apply(r *RoutineOptions) {
	if p.Brain.Set {
		r.Brain = nil
		if !p.Brain.Null {
			b := p.Brain.Value
			r.Brain = &b
		}
	}
	if p.Beside != nil {
		r.Beside = *p.Beside
	}
	if p.Missed != nil {
		r.Missed = *p.Missed
	}
	if p.EndsAt.Set {
		r.EndsAt = nil
		if !p.EndsAt.Null {
			at := p.EndsAt.Value.UTC()
			r.EndsAt = &at
		}
	}
	if p.MaxRuns.Set {
		r.MaxRuns = p.MaxRuns.Value
	}
	if p.Remember != nil {
		r.Remember = p.Remember
	}
}

const (
	EndedDate = "date"
	EndedRuns = "runs"
)

type RoutineProgress struct {
	RunCount    int         `json:"runCount,omitempty"`
	MissedRuns  *MissedRuns `json:"missedRuns,omitempty"`
	EndedAt     *time.Time  `json:"endedAt,omitempty"`
	EndedReason string      `json:"endedReason,omitempty"`
	ReportCount int         `json:"reportCount,omitempty"`
}

type MissedRuns struct {
	Count  int       `json:"count"`
	First  time.Time `json:"first"`
	Last   time.Time `json:"last"`
	ItemID *string   `json:"itemId,omitempty"`
}

type RoutineReport struct {
	ID        string    `json:"id"`
	RoutineID string    `json:"routineId"`
	RunID     string    `json:"runId"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

type BesideRun struct {
	RoutineID   string `json:"routineId"`
	RoutineName string `json:"routineName"`
	RunID       string `json:"runId"`
	TurnID      string `json:"turnId"`
	Waiting     bool   `json:"waiting,omitempty"`
}

type AnswerData struct {
	Quiet   bool           `json:"quiet,omitempty"`
	Routine *AnswerRoutine `json:"routine,omitempty"`
}

func (it Item) Quiet() bool {
	var d struct {
		Quiet bool `json:"quiet"`
	}
	return json.Unmarshal(it.Data, &d) == nil && d.Quiet
}

type AnswerRoutine struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

const (
	NoticeMissed = "missed"
	NoticePaused = "paused"
	NoticeEnded  = "ended"
)

type RoutineNoticeData struct {
	RoutineID   string  `json:"routineId"`
	RoutineName string  `json:"routineName"`
	Event       string  `json:"event"`
	TriggerID   *string `json:"triggerId,omitempty"`
	Count       int     `json:"count,omitempty"`
	Reason      *string `json:"reason,omitempty"`
	Quiet       bool    `json:"quiet,omitempty"`
}

const (
	SignInWaiting   = "waiting"
	SignInDone      = "done"
	SignInDismissed = "dismissed"
)

type SignInData struct {
	ConnectionID   string `json:"connectionId"`
	ConnectionName string `json:"connectionName"`
	State          string `json:"state"`
	Paused         bool   `json:"paused,omitempty"`
	RoutineID      string `json:"routineId,omitempty"`
	RoutineName    string `json:"routineName,omitempty"`
	Resumed        bool   `json:"resumed,omitempty"`
}

const (
	SuggestionOpen      = "open"
	SuggestionAdded     = "added"
	SuggestionDismissed = "dismissed"
)

type RoutineSuggestionData struct {
	Routine   RoutineInput `json:"routine"`
	WhenText  string       `json:"whenText"`
	Reason    string       `json:"reason,omitempty"`
	State     string       `json:"state"`
	RoutineID string       `json:"routineId,omitempty"`
}
