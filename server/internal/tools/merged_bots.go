package tools

func init() {
	mergedTools["bot_message"] = merged{[]string{"bot_message", "bot_reply"}, func(a Args) string {
		if !a.Has("answers") {
			return "bot_message"
		}
		a.Rename("answers", "toItemId")
		return "bot_reply"
	}}
	mergedTools["bot_chat_read"] = merged{[]string{"bot_chat_read", "bot_chat_search"}, func(a Args) string {
		if !a.Has("query") || a.Has("around") {
			a.Drop("query")
			return "bot_chat_read"
		}
		a.Drop("show")
		return "bot_chat_search"
	}}
	mergedTools["group_update"] = merged{[]string{"group_update", "group_create"}, func(a Args) string {
		if a.Has("group") {
			return "group_update"
		}
		return "group_create"
	}}
}
