package domain

import "time"

// Item kinds around routines.
const (
	// KindSignIn asks the user to sign in to a connection again.
	KindSignIn = "sign_in"
	// KindRoutineNotice says that a routine missed runs, was paused by the
	// server or came to its end.
	KindRoutineNotice = "routine_notice"
	// KindRoutineSuggestion is a routine a bot proposes (Add, Edit, No thanks).
	KindRoutineSuggestion = "routine_suggestion"
)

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
	Brain    Optional[Brain]     `json:"brain,omitzero"`
	Beside   *bool               `json:"beside,omitempty"`
	Missed   *string             `json:"missed,omitempty"`
	EndsAt   Optional[time.Time] `json:"endsAt,omitzero"`
	MaxRuns  Optional[int]       `json:"maxRuns,omitzero"`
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
