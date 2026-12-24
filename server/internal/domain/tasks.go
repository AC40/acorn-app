package domain

import "time"

// Task states. Waiting is never stored: a running task whose approval or
// question waits for the user is shown as waiting.
const (
	TaskQueued  = "queued"
	TaskRunning = "running"
	TaskWaiting = "waiting"
	TaskDone    = "done"
	TaskFailed  = "failed"
	TaskStopped = "stopped"
)

// Task kinds.
const (
	TaskAgent   = "agent"   // a brain works on Prompt
	TaskCommand = "command" // a shell command runs in the bot's sandbox
)

// How the results of a batch come back to the bot that started it.
const (
	ReportAll  = "all"  // one wake-up when every task of the batch has ended
	ReportEach = "each" // a wake-up for each task
	ReportUser = "user" // the user started it: they are told, the bot is not woken
)

// Task limits.
const (
	TaskMaxPerCall = 10
	TaskMaxOpen    = 30 // of one bot, queued and running
)

// KindTasks is the card of a batch in the chat that started it.
const KindTasks = "tasks"

// KindTaskResults marks the turn in which a bot reads the results of a batch.
const KindTaskResults = "task_results"

// Task is one background job. It has its own thread and agent session and
// runs as WorkerID (a bot); OwnerID is the bot whose chat it belongs to.
type Task struct {
	ID       string `json:"id"`
	BatchID  string `json:"batchId"`
	OwnerID  string `json:"botId"`
	WorkerID string `json:"workerId"`
	// GroupID is set when the task was started from a group chat.
	GroupID  *string `json:"groupId,omitempty"`
	ThreadID string  `json:"threadId"`
	// CardItemID is the batch's card in the chat.
	CardItemID string `json:"cardItemId"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	// Prompt is what the task was asked, or the command.
	Prompt string `json:"prompt"`
	// WithChat gives the task the recent messages of the chat.
	WithChat  bool   `json:"withChat,omitempty"`
	Brain     *Brain `json:"brain,omitempty"` // nil = the worker's own
	StartedBy string `json:"startedBy"`       // bot | user
	Report    string `json:"report"`
	State     string `json:"state"`
	// Result is the final answer (or the tail of the output of a command).
	Result *string `json:"result"`
	// Error says in plain words why the task failed or was stopped.
	Error *string `json:"error"`
	// ExitCode of a command that ended by itself.
	ExitCode *int `json:"exitCode,omitempty"`
	// StoppedBy is "user" or "bot" for a stopped task.
	StoppedBy string `json:"stoppedBy,omitempty"`
	// Resumes counts how often the task went on after a server restart.
	Resumes        int        `json:"resumes,omitempty"`
	TimeoutMinutes int        `json:"timeoutMinutes,omitempty"` // commands
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	StartedAt      *time.Time `json:"startedAt"`
	FinishedAt     *time.Time `json:"finishedAt"`

	// Live fields, filled in when a task is read.

	// Activity is what the task does now, or did last.
	Activity string `json:"activity,omitempty"`
	Steps    int    `json:"steps"`
	// ApprovalID is the request that waits for the user.
	ApprovalID *string `json:"approvalId,omitempty"`
	CanSteer   bool    `json:"canSteer,omitempty"`

	// Server only.

	Origin      TaskOrigin `json:"-"`
	DeliveredAt *time.Time `json:"-"` // the owner has read the result
}

// Ended reports whether the task is in a final state.
func (t Task) Ended() bool { return TaskEnded(t.State) }

// TaskEnded reports whether a state is final.
func TaskEnded(state string) bool {
	return state == TaskDone || state == TaskFailed || state == TaskStopped
}

// TaskOrigin is what the turn that started a batch still owes: the turn in
// which the bot reads the results pays it (a routine run reports, a bot
// that asked gets its answer, a Telegram chat gets the message).
type TaskOrigin struct {
	// ID is the same for all batches that go back to one input.
	ID            string         `json:"id,omitempty"`
	Trigger       string         `json:"trigger,omitempty"`
	RoutineID     string         `json:"routineId,omitempty"`
	RunID         string         `json:"runId,omitempty"`
	RunTrigger    string         `json:"runTrigger,omitempty"`
	Beside        bool           `json:"beside,omitempty"` // the run has its own session beside the chat
	FromBotID     string         `json:"fromBotId,omitempty"`
	ReplyToItemID string         `json:"replyToItemId,omitempty"`
	InputItemID   string         `json:"inputItemId,omitempty"`
	Hops          int            `json:"hops,omitempty"`
	Source        *MessageSource `json:"source,omitempty"`
}

// Owes reports whether somebody besides the user waits for the results.
func (o TaskOrigin) Owes() bool { return o.RunID != "" || o.FromBotID != "" || o.Source != nil }

// OwesOther reports whether a routine run or another bot waits: they must
// get an answer even when the user stopped the work. A Telegram chat need
// not, the user is the one who writes there.
func (o TaskOrigin) OwesOther() bool { return o.RunID != "" || o.FromBotID != "" }

// TaskSpec is one task to start.
type TaskSpec struct {
	Title          string `json:"title"`
	Prompt         string `json:"prompt"`
	Command        string `json:"command"`
	Bot            string `json:"bot"` // handle or id; "" = the owner itself
	Brain          *Brain `json:"brain"`
	Context        string `json:"context"` // "" | "chat"
	TimeoutMinutes int    `json:"timeoutMinutes"`
}

// TasksData is Item.Data for tasks: the batch's card.
type TasksData struct {
	BatchID   string   `json:"batchId"`
	TaskIDs   []string `json:"taskIds"`
	StartedBy string   `json:"startedBy"`
}

// TaskResultsData is Item.Data for task_results.
type TaskResultsData struct {
	BatchID string   `json:"batchId"`
	TaskIDs []string `json:"taskIds"`
	Done    int      `json:"done"`
	Failed  int      `json:"failed"`
	Stopped int      `json:"stopped"`
	// Source: the results answer a message of this channel.
	Source *MessageSource `json:"source,omitempty"`
	// Routine: the results belong to a run of this routine.
	Routine *TaskRoutine `json:"routine,omitempty"`
}

// TaskRoutine names the routine run that waits for results.
type TaskRoutine struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	RunID  string `json:"runId"`
	Beside bool   `json:"beside,omitempty"` // it has its own session beside the chat
}

// TaskPromptData is Item.Data of the first item of a task's thread.
type TaskPromptData struct {
	TaskID string `json:"taskId"`
}
