package agents

import (
	"slices"
	"testing"
)

func TestClaudeToolsAreAList(t *testing.T) {
	opts := profiles["claude-acp"].SessionMeta["claudeCode"].(map[string]any)["options"].(map[string]any)
	list, _ := opts["tools"].([]string)
	if !slices.Contains(list, "Bash") || !slices.Contains(list, "ToolSearch") {
		t.Fatalf("tools = %v", list)
	}
	for _, n := range []string{"RemoteTrigger", "SendMessage", "ListAgents", "PushNotification", "Artifact", "DesignSync", "SavePlugin", "SendToProject",
		"SendToProjectContext", "CronCreate", "Workflow", "Monitor", "ScheduleWakeup"} {
		if slices.Contains(list, n) {
			t.Errorf("a bot gets %s", n)
		}
	}
	if no, _ := opts["disallowedTools"].([]string); !slices.Contains(no, "mcp__claude-code-remote") || !slices.Contains(no, "mcp__claude-artifacts") {
		t.Errorf("disallowedTools = %v", no)
	}
}
