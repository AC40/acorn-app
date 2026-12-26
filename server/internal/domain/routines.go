package domain

import (
	"encoding/json"
	"time"
)

// Schedule types.
const (
	ScheduleCron     = "cron"
	ScheduleInterval = "interval"
	ScheduleOnce     = "once"
)

// Schedule says when a routine runs.
type Schedule struct {
	Type         string     `json:"type"`
	Cron         string     `json:"cron,omitempty"`
	Timezone     string     `json:"timezone,omitempty"`
	EverySeconds int64      `json:"everySeconds,omitempty"`
	At           *time.Time `json:"at,omitempty"`
}

// Notify policies.
const (
	NotifyAlways     = "always"
	NotifyOnFindings = "on_findings"
	NotifyNever      = "never"
)

// RoutineInput creates a routine. A routine starts on its triggers.
type RoutineInput struct {
	BotID    string    `json:"botId"`
	Name     string    `json:"name"`
	Prompt   string    `json:"prompt"`
	Triggers []Trigger `json:"triggers"`
	Enabled  bool      `json:"enabled"`
	Notify   string    `json:"notify"`
	RoutineOptions
}

// RoutinePatch partially updates a routine. Triggers replaces the whole list.
type RoutinePatch struct {
	Name     *string    `json:"name,omitempty"`
	Prompt   *string    `json:"prompt,omitempty"`
	Triggers *[]Trigger `json:"triggers,omitempty"`
	Enabled  *bool      `json:"enabled,omitempty"`
	Notify   *string    `json:"notify,omitempty"`
	RoutineOptionsPatch
}

// RoutineMaker says who made a routine.
type RoutineMaker string

const (
	CreatedByUser  RoutineMaker = "user"
	CreatedByBot   RoutineMaker = "bot"
	CreatedByChief RoutineMaker = "chief" // Acorn keeps it for a chief of staff
)

// Routine is a prompt a bot runs when one of its triggers fires.
type Routine struct {
	RoutineInput
	ID string `json:"id"`
	// Schedule is that of the first schedule trigger.
	Schedule      Schedule     `json:"schedule,omitzero"`
	CreatedBy     RoutineMaker `json:"createdBy"`
	LastRunAt     *time.Time   `json:"lastRunAt"`
	NextRunAt     *time.Time   `json:"nextRunAt"`
	LastStatus    *RunStatus   `json:"lastStatus"`
	HumanSchedule string       `json:"humanSchedule"`
	// Running is true while a run of the routine is queued or running.
	Running bool `json:"running"`
	RoutineProgress
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// TriggerType says what starts a routine. TriggerManual is used for runs only ("Run now").
type TriggerType string

const (
	TriggerSchedule TriggerType = "schedule"
	TriggerWebhook  TriggerType = "webhook"
	TriggerWatch    TriggerType = "watch"
	TriggerEvent    TriggerType = "event"
	TriggerManual   TriggerType = "manual"
)

// Trigger starts a routine. Exactly one of Schedule, Webhook, Watch and
// Event is set, by Type. State is kept by the server; clients send it back or leave
// it out, it is ignored on input; Paused is read.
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

// WebhookConfig is what a client sees of a webhook trigger. The key and the
// signing secret are never part of it (see the trigger key endpoints).
type WebhookConfig struct {
	// URL is the address to POST to: absolute when the server knows its
	// public address, else a path on the server ("/hooks/routines/<id>").
	URL     string `json:"url"`
	KeyHint string `json:"keyHint"`
	// Signed is true when a signing secret is set: a request with a valid
	// Standard Webhooks signature is accepted without the key.
	Signed bool `json:"signed"`
}

// Filter is one condition on an event. All filters of a trigger must hold; of the
// values of one filter, one is enough.
type Filter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op,omitempty"` // is ("" too) | contains | not
	Values []string `json:"values"`
}

// Filter operations.
const (
	OpIs       = "is"
	OpContains = "contains"
	OpNot      = "not"
)

// EventConfig starts a run for things that happen in an app: new mail, a
// GitHub or Linear event, a date in the calendar.
type EventConfig struct {
	Source string `json:"source"` // github | linear | email | calendar
	// AccountID is the sign-in to use ("" = none: public GitHub
	// repositories, and the calendar of the user's devices).
	AccountID string   `json:"accountId,omitempty"`
	Events    []string `json:"events"`
	Filters   []Filter `json:"filters,omitempty"`
	// Repos are GitHub repositories, "owner/name".
	Repos []string `json:"repos,omitempty"`
	// Folder of the mailbox; "" = the inbox.
	Folder string `json:"folder,omitempty"`
	// LeadMinutes is how long before its start a date counts as soon.
	LeadMinutes int `json:"leadMinutes,omitempty"`
	// URL and Signed are set by the server: the address for webhooks of the
	// app, and whether its signing secret is stored, so that events come at
	// once. Without it the server asks the app every few minutes.
	URL    string `json:"url,omitempty"`
	Signed bool   `json:"signed,omitempty"`
}

// EventAccount is a sign-in to an app whose events start routines. Its
// password or token is never sent to a client.
type EventAccount struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Name is who is signed in: a mail address, a GitHub login, "Anna · Acme".
	Name string `json:"name"`
	// Mailbox settings.
	Address string `json:"address,omitempty"`
	User    string `json:"user,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	// SecretID is a stored secret that holds the token, instead of an own one.
	SecretID  string    `json:"secretId,omitempty"`
	Hint      string    `json:"hint,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Watch source kinds.
const (
	WatchURL     = "url"
	WatchCommand = "command"
	WatchFile    = "file"
	WatchMCP     = "mcp"
)

// WatchConfig checks a source at an interval, without a model call; only
// a change starts a run.
type WatchConfig struct {
	Source       WatchSource `json:"source"`
	EverySeconds int64       `json:"everySeconds"`
	// PostNoChanges writes a short note in the bot's thread after a check
	// that found no change.
	PostNoChanges bool `json:"postNoChanges"`
}

// WatchSource is what a watch checks.
type WatchSource struct {
	Kind string `json:"kind"` // url | command | file | mcp
	// url
	URL      string `json:"url,omitempty"`
	Selector string `json:"selector,omitempty"` // CSS selector (HTML pages)
	// Contains keeps only the lines that contain this text (any kind).
	Contains string `json:"contains,omitempty"`
	// command (run in the bot's sandbox, in its home folder)
	Command string `json:"command,omitempty"`
	// file: a file or folder in the bot's home ("notes/todo.md")
	Path string `json:"path,omitempty"`
	// mcp: a tool of one of the bot's connections
	ConnectionID string          `json:"connectionId,omitempty"`
	Tool         string          `json:"tool,omitempty"`
	Arguments    json.RawMessage `json:"arguments,omitempty"`
}

// TriggerState is kept by the server.
type TriggerState struct {
	// NextRunAt: next scheduled run (schedule) or next check (watch).
	NextRunAt   *time.Time `json:"nextRunAt"`
	LastFiredAt *time.Time `json:"lastFiredAt"`
	// PausedReason says why the server paused the trigger by itself.
	PausedReason *string `json:"pausedReason"`
	// PausedItemID is the card in the thread that says so.
	PausedItemID *string `json:"pausedItemId,omitempty"`
	// Watch checks.
	LastCheckAt  *time.Time `json:"lastCheckAt,omitempty"`
	LastChangeAt *time.Time `json:"lastChangeAt,omitempty"`
	LastError    *string    `json:"lastError,omitempty"`
	Failures     int        `json:"failures,omitempty"`
	HasBaseline  bool       `json:"hasBaseline,omitempty"`
	// GroupUntil: events wait until then, so that many at once make one run.
	GroupUntil *time.Time `json:"groupUntil,omitempty"`
	// Waiting is how many events wait for a run.
	Waiting int `json:"waiting,omitempty"`
}

// RunStatus says how a run of a routine stands.
type RunStatus string

const (
	RunRunning RunStatus = "running"
	RunOK      RunStatus = "ok"
	RunError   RunStatus = "error"
	RunSkipped RunStatus = "skipped"
)

// RoutineRun is one firing of a routine.
type RoutineRun struct {
	ID           string     `json:"id"`
	RoutineID    string     `json:"routineId"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	Status       RunStatus  `json:"status"`
	ItemID       *string    `json:"itemId"`
	ItemSeq      *int64     `json:"itemSeq"`
	ScheduledFor time.Time  `json:"scheduledFor"`
	// Trigger is what started it.
	Trigger   TriggerType `json:"trigger"`
	TriggerID *string     `json:"triggerId"`
	// Detail says more about the start ("POST, JSON, 2 KB", "3 lines changed").
	Detail *string `json:"detail"`
	// Reason says why it failed or was skipped.
	Reason *string `json:"reason"`
	// Missed is how many runs did not happen while the server was off, for
	// a run that stands for them.
	Missed int `json:"missed,omitempty"`
	// Context is what the run gets after the routine's prompt (a webhook
	// request, what changed). Not stored on the run; in the item's data.
	Context string `json:"-"`
	// Senders are the addresses of those whose mails started it.
	Senders []string `json:"-"`
}

// What happens with runs that were due while the server was off.
const (
	// MissedRunOnce runs once, late (the default).
	MissedRunOnce = "run_once"
	// MissedSkip waits for the next time.
	MissedSkip = "skip"
	// MissedTell does not run; the user gets a card and a notification.
	MissedTell = "tell"
)

// RoutineOptions are the optional settings of a routine. They are stored
// as one JSON value; a missing field means the default.
type RoutineOptions struct {
	// Brain is the model and effort of the runs (nil = the bot's).
	Brain *Brain `json:"brain,omitempty"`
	// Beside runs the routine in a session of its own, so that it does not
	// block the chat. The result still goes into the bot's thread.
	Beside bool `json:"beside,omitempty"`
	// Missed is run_once, skip or tell ("" = run_once).
	Missed string `json:"missed,omitempty"`
	// EndsAt and MaxRuns end the routine at a time or after so many runs.
	EndsAt  *time.Time `json:"endsAt,omitempty"`
	MaxRuns int        `json:"maxRuns,omitempty"`
	// Remember gives each run what earlier runs reported (nil = true).
	Remember *bool `json:"remember,omitempty"`
}

// Remembers says whether runs are told what was reported before.
func (o RoutineOptions) Remembers() bool { return o.Remember == nil || *o.Remember }

// RoutineOptionsPatch changes options; null puts the default back.
type RoutineOptionsPatch struct {
	Brain    Optional[Brain]     `json:"brain"`
	Beside   *bool               `json:"beside,omitempty"`
	Missed   *string             `json:"missed,omitempty"`
	EndsAt   Optional[time.Time] `json:"endsAt"`
	MaxRuns  Optional[int]       `json:"maxRuns"`
	Remember *bool               `json:"remember,omitempty"`
}

// Apply changes o as the patch says.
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

// Why a routine ended.
const (
	EndedDate = "date"
	EndedRuns = "runs"
)

// RoutineProgress is what the server counts for a routine.
type RoutineProgress struct {
	// RunCount is how many runs its triggers started ("Run now" does not count).
	RunCount int `json:"runCount,omitempty"`
	// MissedRuns are the runs that did not happen, until the next run.
	MissedRuns *MissedRuns `json:"missedRuns,omitempty"`
	// EndedAt and EndedReason (date | runs) are set when it came to its end.
	EndedAt     *time.Time `json:"endedAt,omitempty"`
	EndedReason string     `json:"endedReason,omitempty"`
	// ReportCount is how many reports the routine remembers.
	ReportCount int `json:"reportCount,omitempty"`
}

// MissedRuns sums up runs that did not happen because the server was off.
type MissedRuns struct {
	Count int       `json:"count"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
	// ItemID is the newest card that told of them: older cards are history.
	ItemID *string `json:"itemId,omitempty"`
}

// RoutineReport is a result a routine told the user.
type RoutineReport struct {
	ID        string    `json:"id"`
	RoutineID string    `json:"routineId"`
	RunID     string    `json:"runId"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

// BesideRun is a routine run next to the chat.
type BesideRun struct {
	RoutineID   string `json:"routineId"`
	RoutineName string `json:"routineName"`
	RunID       string `json:"runId"`
	TurnID      string `json:"turnId"`
	// Waiting is true while the run waits for an approval.
	Waiting bool `json:"waiting,omitempty"`
}

// AnswerData is Item.Data for an assistant_message.
type AnswerData struct {
	// Quiet: a routine run that has found nothing (so far) wrote it.
	Quiet   bool           `json:"quiet,omitempty"`
	Routine *AnswerRoutine `json:"routine,omitempty"`
}

// Quiet reports whether the item says that it needs nobody (data.quiet): the
// answer of a routine run that found nothing, or a routine notice that is no
// news.
func (it Item) Quiet() bool {
	var d struct {
		Quiet bool `json:"quiet"`
	}
	return json.Unmarshal(it.Data, &d) == nil && d.Quiet
}

// AnswerRoutine marks an answer that a routine run next to the chat wrote
// (Item.Data.routine of an assistant_message).
type AnswerRoutine struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// What a routine notice is about.
const (
	NoticeMissed = "missed"
	NoticePaused = "paused"
	NoticeEnded  = "ended"
)

// RoutineNoticeData is Item.Data for routine_notice. Item.Text says it in
// words.
type RoutineNoticeData struct {
	RoutineID   string  `json:"routineId"`
	RoutineName string  `json:"routineName"`
	Event       string  `json:"event"` // missed | paused | ended
	TriggerID   *string `json:"triggerId,omitempty"`
	Count       int     `json:"count,omitempty"`
	// Reason is the last error of a paused routine.
	Reason *string `json:"reason,omitempty"`
	// Quiet: the notice needs nobody (a routine that ended), so it is not news.
	Quiet bool `json:"quiet,omitempty"`
}

// Sign-in card states.
const (
	SignInWaiting = "waiting"
	SignInDone    = "done"
	// SignInDismissed: the user said "Not now".
	SignInDismissed = "dismissed"
)

// SignInData is Item.Data for sign_in: a connection whose sign-in expired.
type SignInData struct {
	ConnectionID   string `json:"connectionId"`
	ConnectionName string `json:"connectionName"`
	State          string `json:"state"`
	// Paused is true once the bot stopped waiting; after the sign-in it
	// starts again.
	Paused bool `json:"paused,omitempty"`
	// RoutineID and RoutineName are set for a routine run.
	RoutineID   string `json:"routineId,omitempty"`
	RoutineName string `json:"routineName,omitempty"`
	// Resumed says that the work went on after the sign-in.
	Resumed bool `json:"resumed,omitempty"`
}

// Suggestion card states.
const (
	SuggestionOpen      = "open"
	SuggestionAdded     = "added"
	SuggestionDismissed = "dismissed"
)

// RoutineSuggestionData is Item.Data for routine_suggestion.
type RoutineSuggestionData struct {
	Routine RoutineInput `json:"routine"`
	// WhenText says in words when it would run.
	WhenText string `json:"whenText"`
	// Reason is why the bot suggests it.
	Reason string `json:"reason,omitempty"`
	State  string `json:"state"`
	// RoutineID is the routine that was made from it.
	RoutineID string `json:"routineId,omitempty"`
}
