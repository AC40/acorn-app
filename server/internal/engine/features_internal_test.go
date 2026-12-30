package engine

import (
	"strings"
	"testing"
)

func TestTheGuideFollowsTheToolsOfTheSession(t *testing.T) {
	t.Parallel()
	text := func(has listed) string { return workGuide("/bin", has) + toolGuide(has) }
	all := text(strings.Fields(`memory ask_user notify_user react attach_file search_history read_usage event_sources
		routine_create routine_list routine_update routine_delete routine_run routine_suggest task_start task_read task_message task_stop
		page_write page_read page_list page_update page_delete bots_list bot_create bot_update bot_delete groups_list group_create group_update
		email_reply email_send computer_look`))
	for name, c := range map[string]struct {
		has  listed
		says []string
		not  []string
	}{
		"no tools":    {nil, []string{"has finished: \"I will"}, []string{"\n- Memory: ", "ask_user", "task_start", "bot_create", "computer_"}},
		"no features": {listed{"memory", "ask_user", "react"}, []string{"\n- Memory: ", "Ask (ask_user) only", "has finished: \"I will"}, []string{"routine", "event_sources", "task_", "background task", "page_", "computer_", "bot_", "read_usage"}},
		"a task":      {listed{"memory", "ask_user", "task_read", "task_message"}, []string{"\n- Background tasks: task_read and task_message are for"}, []string{"task_start", "task_stop"}},
		"a routine":   {listed{"memory", "routine_list", "routine_update", "task_start"}, []string{"\n- Routines: routine_list and routine_update are for", "Only task_start works after your turn has ended"}, []string{"ask_user", "routine_create", "routine_suggest", "Routine suggestions"}},
	} {
		got := text(c.has)
		for _, w := range append(c.says, "\n- Approvals: ", "\n- The chat draws ") {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q is missing in\n%s", name, w, got)
			}
		}
		for _, w := range c.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: the guide says %q", name, w)
			}
			if !strings.Contains(all, w) {
				t.Errorf("the whole guide does not say %q any more", w)
			}
		}
		if strings.Contains(got, "\n\n\n") || strings.Contains(got, " \n") || strings.Contains(got, "- \n") || strings.Contains(got, "%!") {
			t.Errorf("%s: a line is damaged:\n%s", name, got)
		}
	}
	if strings.Contains(callHeader("", "", false), "task_start") || !strings.Contains(callHeader("", "", true), "task_start") {
		t.Error("call header")
	}
}
