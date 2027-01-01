package tools

func init() {
	mergedTools["routine_list"] = merged{[]string{"routine_list", "event_sources"}, func(a Args) string {
		if !a.True("sources") {
			return "routine_list"
		}
		a.Drop("bot")
		return "event_sources"
	}}
	mergedTools["page_read"] = merged{[]string{"page_read", "page_list"}, func(a Args) string {
		if a.Has("name") {
			return "page_read"
		}
		return "page_list"
	}}
}
