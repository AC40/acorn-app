package tools

func init() {
	mergedTools["meeting_search"] = merged{[]string{"meeting_search", "meeting_list"}, func(a Args) string {
		if a.Has("query") {
			return "meeting_search"
		}
		return "meeting_list"
	}}
	mergedTools["meeting_update"] = merged{[]string{"meeting_notes_save", "meeting_action"}, func(a Args) string {
		if !a.Has("actionId") {
			return "meeting_notes_save"
		}
		if a["done"] == nil {
			a.Set("done", true)
		}
		return "meeting_action"
	}}
}
