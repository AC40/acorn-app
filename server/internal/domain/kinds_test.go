package domain

import (
	"encoding/json"
	"testing"
)

// texts are the words of the named kinds. The apps get them and the database
// stores them, so a changed word would break both.
var texts = map[any]string{
	TurnByUser: "user", TurnByBot: "bot", TurnByRoutine: "routine", TurnBySystem: "system",
	TurnByGroup: "group", TurnByTask: "task", TurnByTaskResults: "task_results",
	TurnRunning: "running", TurnCompleted: "completed", TurnCancelled: "cancelled", TurnError: "error",

	KindUserMessage: "user_message", KindAssistantMessage: "assistant_message", KindThinking: "thinking",
	KindToolCall: "tool_call", KindApproval: "approval", KindPlan: "plan", KindBotMessage: "bot_message",
	KindRoutineRun: "routine_run", KindHandoff: "handoff", KindCompaction: "compaction", KindSystem: "system",
	KindError: "error", KindTurnSummary: "turn_summary", KindFiles: "files", KindPage: "page", KindSignIn: "sign_in",
	KindRoutineNotice: "routine_notice", KindRoutineSuggestion: "routine_suggestion", KindTasks: "tasks",
	KindTaskResults: "task_results", KindMeeting: "meeting",
	ItemQueued: "queued", ItemStreaming: "streaming", ItemDone: "done", ItemError: "error", ItemCancelled: "cancelled",

	TaskQueued: "queued", TaskRunning: "running", TaskWaiting: "waiting", TaskDone: "done", TaskFailed: "failed", TaskStopped: "stopped",
	TaskAgent: "agent", TaskCommand: "command", ReportAll: "all", ReportEach: "each", ReportUser: "user",

	TriggerSchedule: "schedule", TriggerWebhook: "webhook", TriggerWatch: "watch", TriggerEvent: "event", TriggerManual: "manual",
	RunRunning: "running", RunOK: "ok", RunError: "error", RunSkipped: "skipped",
	CreatedByUser: "user", CreatedByBot: "bot", CreatedByChief: "chief",

	ApprovalPending: "pending", ApprovalAllowed: "allowed", ApprovalDenied: "denied", ApprovalExpired: "expired", ApprovalCancelled: "cancelled",
	ActionAllow: "allow", ActionDeny: "deny", ActionAsk: "ask",
	PresetAutonomous: "autonomous", PresetBalanced: "balanced", PresetCareful: "careful",

	StateIdle: "idle", StateThinking: "thinking", StateWorking: "working", StateWaitingApproval: "waiting_approval",
	StateOffline: "offline", StateError: "error",

	MemoryCore: "core", MemoryFact: "fact", MemoryEpisode: "episode",
	SourceBot: "bot", SourceOutside: "outside", SourceUser: "user", SourceImported: "imported",

	RightsAll: "all", RightsApprove: "approve", RightsChat: "chat",
	InternetAll: "all", InternetSites: "sites", InternetOff: "off",

	MeetingScheduled: "scheduled", MeetingJoining: "joining", MeetingWaiting: "waiting", MeetingLive: "live", MeetingPaused: "paused",
	MeetingProcessing: "processing", MeetingDone: "done", MeetingFailed: "failed", MeetingCancelled: "cancelled",
}

func TestKindTexts(t *testing.T) {
	for kind, text := range texts {
		if got := string(MustJSON(kind)); got != `"`+text+`"` {
			t.Errorf("%T %q is written as %s", kind, text, got)
		}
	}
}

// What an app sent or the database holds reads into the types, and each value
// comes out under its name as it was.
func TestKindDocuments(t *testing.T) {
	for _, c := range []struct {
		text string
		into any
	}{
		{`{"trigger":"task_results","runTrigger":"webhook"}`, &TaskOrigin{}},
		{`{"id":"i","seq":1,"kind":"assistant_message","status":"streaming"}`, &Item{}},
		{`{"itemId":"i","seq":1,"kind":"tool_call"}`, &SearchHit{}},
		{`{"id":"t","kind":"command","report":"each","state":"waiting"}`, &Task{}},
		{`{"id":"t","type":"watch"}`, &Trigger{}},
		{`{"id":"r","createdBy":"chief","lastStatus":"skipped"}`, &Routine{}},
		{`{"id":"r","status":"ok","trigger":"manual"}`, &RoutineRun{}},
		{`{"routineId":"r","trigger":"event"}`, &RoutineRunData{}},
		{`{"id":"a","state":"expired"}`, &ApprovalRequest{}},
		{`{"kind":"preset","preset":"careful"}`, &ApprovalBecause{}},
		{`{"id":"r","action":"ask"}`, &ApprovalRule{}},
		{`{"id":"d","decision":"deny"}`, &AutoDecision{}},
		{`{"id":"b","approvalPreset":"autonomous"}`, &Bot{}},
		{`{"approvalPreset":"balanced"}`, &BotInput{}},
		{`{"state":"waiting_approval"}`, &BotStatus{}},
		{`{"turnId":"t","state":"thinking"}`, &AnswerNow{}},
		{`{"state":"offline"}`, &GroupStatus{}},
		{`{"id":"d","rights":"approve"}`, &Device{}},
		{`{"internet":"sites"}`, &BotPermissions{}},
		{`{"id":"p","state":"denied"}`, &PastRequest{}},
		{`{"id":"m","kind":"core","source":"outside"}`, &Memory{}},
		{`{"id":"m","state":"processing"}`, &Meeting{}},
		{`{"state":"paused"}`, &MeetingCardData{}},
	} {
		var want, got map[string]any
		if err := json.Unmarshal([]byte(c.text), c.into); err != nil {
			t.Fatalf("%s: %v", c.text, err)
		}
		_ = json.Unmarshal([]byte(c.text), &want)
		_ = json.Unmarshal(MustJSON(c.into), &got)
		for name, value := range want {
			if got[name] != value {
				t.Errorf("%T: %s is %v, want %v", c.into, name, got[name], value)
			}
		}
	}
}

// A routine without a schedule has no such field, so that no app shows an
// empty one.
func TestARoutineWithoutAScheduleDoesNotNameOne(t *testing.T) {
	var got map[string]any
	_ = json.Unmarshal(MustJSON(Routine{}), &got)
	if _, there := got["schedule"]; there {
		t.Errorf("schedule is %v", got["schedule"])
	}
}
