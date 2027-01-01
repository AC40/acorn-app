package tools

func init() {
	mergedTools["note_search"] = merged{[]string{"note_search", "note_read"}, func(a Args) string {
		if a.Has("id") {
			a.Drop("query", "folder")
			return "note_read"
		}
		return "note_search"
	}}
	mergedTools["message_read"] = merged{[]string{"message_read", "message_chats", "message_search"}, func(a Args) string {
		switch {
		case a.Has("chat"):
			return "message_read"
		case a.Has("query"):
			return "message_search"
		}
		a.Rename("who", "query")
		return "message_chats"
	}}
}
