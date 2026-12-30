package tools

func init() {
	mergedTools["calendar_events"] = merged{[]string{"calendar_events", "calendar_list", "calendar_event_read"}, func(a Args) string {
		switch {
		case a.Has("id"):
			a.Drop("from", "to", "query", "calendar")
			return "calendar_event_read"
		case a.True("calendars"):
			return "calendar_list"
		}
		return "calendar_events"
	}}
	mergedTools["calendar_event_save"] = merged{[]string{"calendar_event_create", "calendar_event_update"}, func(a Args) string {
		if a.Has("id") {
			return "calendar_event_update"
		}
		return "calendar_event_create"
	}}
}
