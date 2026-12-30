package tools

func init() {
	mergedTools["search_history"] = merged{[]string{"search_history", "read_history"}, func(a Args) string {
		if !a.Has("around") {
			return "search_history"
		}
		a.Rename("around", "seq")
		if n := a.Int("limit"); n > 0 {
			a.Set("before", n/2)
			a.Set("after", n/2)
		}
		a.Drop("query", "limit")
		return "read_history"
	}}
	mergedTools["task_read"] = merged{[]string{"task_read", "task_list"}, func(a Args) string {
		if a.Has("id", "taskId", "task") {
			return "task_read"
		}
		return "task_list"
	}}
	mergedTools["skill_read"] = merged{[]string{"skill_read", "skills_list"}, func(a Args) string {
		if a.Has("name") {
			return "skill_read"
		}
		return "skills_list"
	}}
}
