package tools

func init() {
	mergedTools["reminder_save"] = merged{[]string{"reminder_create", "reminder_update"}, func(a Args) string {
		if a.Has("id") {
			return "reminder_update"
		}
		return "reminder_create"
	}}
	mergedTools["contact_find"] = merged{[]string{"contact_find", "contact_read"}, func(a Args) string {
		if a.Has("id") {
			a.Drop("query")
			return "contact_read"
		}
		return "contact_find"
	}}
	mergedTools["contact_save"] = merged{[]string{"contact_create", "contact_update"}, func(a Args) string {
		if a.Has("id") {
			return "contact_update"
		}
		return "contact_create"
	}}
}
