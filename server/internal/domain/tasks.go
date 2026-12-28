package domain

import "time"

type TaskState string

const (
	TaskQueued  TaskState = "queued"
	TaskRunning TaskState = "running"
	TaskWaiting TaskState = "waiting"
	TaskDone    TaskState = "done"
	TaskFailed  TaskState = "failed"
	TaskStopped TaskState = "stopped"
)

type TaskKind string

const (
	TaskAgent   TaskKind = "agent"
	TaskCommand TaskKind = "command"
)

type TaskReport string

const (
	ReportAll  TaskReport = "all"
	ReportEach TaskReport = "each"
	ReportUser TaskReport = "user"
)

const (
	TaskMaxPerCall = 10
	TaskMaxOpen    = 30
)

type Task struct {
	ID             string     `json:"id"`
	BatchID        string     `json:"batchId"`
	OwnerID        string     `json:"botId"`
	WorkerID       string     `json:"workerId"`
	GroupID        *string    `json:"groupId,omitempty"`
	ThreadID       string     `json:"threadId"`
	CardItemID     string     `json:"cardItemId"`
	Kind           TaskKind   `json:"kind"`
	Title          string     `json:"title"`
	Prompt         string     `json:"prompt"`
	WithChat       bool       `json:"withChat,omitempty"`
	Brain          *Brain     `json:"brain,omitempty"`
	StartedBy      string     `json:"startedBy"`
	Report         TaskReport `json:"report"`
	State          TaskState  `json:"state"`
	Result         *string    `json:"result"`
	Error          *string    `json:"error"`
	ExitCode       *int       `json:"exitCode,omitempty"`
	StoppedBy      string     `json:"stoppedBy,omitempty"`
	Resumes        int        `json:"resumes,omitempty"`
	TimeoutMinutes int        `json:"timeoutMinutes,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	StartedAt      *time.Time `json:"startedAt"`
	FinishedAt     *time.Time `json:"finishedAt"`

	Activity   string  `json:"activity,omitempty"`
	Steps      int     `json:"steps"`
	ApprovalID *string `json:"approvalId,omitempty"`
	CanSteer   bool    `json:"canSteer,omitempty"`

	Origin      TaskOrigin `json:"-"`
	DeliveredAt *time.Time `json:"-"`
}

func (t Task) Ended() bool { return TaskEnded(t.State) }

func TaskEnded(state TaskState) bool {
	return state == TaskDone || state == TaskFailed || state == TaskStopped
}

type TaskOrigin struct {
	ID            string         `json:"id,omitempty"`
	Trigger       TurnTrigger    `json:"trigger,omitempty"`
	RoutineID     string         `json:"routineId,omitempty"`
	RunID         string         `json:"runId,omitempty"`
	RunTrigger    TriggerType    `json:"runTrigger,omitempty"`
	Beside        bool           `json:"beside,omitempty"`
	FromBotID     string         `json:"fromBotId,omitempty"`
	ReplyToItemID string         `json:"replyToItemId,omitempty"`
	InputItemID   string         `json:"inputItemId,omitempty"`
	Hops          int            `json:"hops,omitempty"`
	Source        *MessageSource `json:"source,omitempty"`
}

func (o TaskOrigin) Owes() bool { return o.RunID != "" || o.FromBotID != "" || o.Source != nil }

func (o TaskOrigin) OwesOther() bool { return o.RunID != "" || o.FromBotID != "" }

type TaskSpec struct {
	Title          string `json:"title"`
	Prompt         string `json:"prompt"`
	Command        string `json:"command"`
	Bot            string `json:"bot"`
	Brain          *Brain `json:"brain"`
	Context        string `json:"context"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
}

type TasksData struct {
	BatchID   string   `json:"batchId"`
	TaskIDs   []string `json:"taskIds"`
	StartedBy string   `json:"startedBy"`
}

type TaskResultsData struct {
	BatchID string         `json:"batchId"`
	TaskIDs []string       `json:"taskIds"`
	Done    int            `json:"done"`
	Failed  int            `json:"failed"`
	Stopped int            `json:"stopped"`
	Source  *MessageSource `json:"source,omitempty"`
	Routine *TaskRoutine   `json:"routine,omitempty"`
}

type TaskRoutine struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	RunID  string `json:"runId"`
	Beside bool   `json:"beside,omitempty"`
}
