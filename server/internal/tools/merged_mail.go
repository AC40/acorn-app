package tools

func init() {
	mergedTools["mailbox_search"] = merged{[]string{"mailbox_search", "mailbox_accounts"}, func(a Args) string {
		if a.True("accounts") {
			return "mailbox_accounts"
		}
		return "mailbox_search"
	}}
	mergedTools["mailbox_read"] = merged{[]string{"mailbox_read", "mailbox_attachment"}, func(a Args) string {
		if !a.Has("attachment") {
			return "mailbox_read"
		}
		a.Rename("attachment", "number")
		return "mailbox_attachment"
	}}
	mergedTools["mailbox_send"] = merged{[]string{"mailbox_send", "mailbox_reply"}, func(a Args) string {
		if !a.Has("answers") {
			return "mailbox_send"
		}
		a.Rename("answers", "id")
		return "mailbox_reply"
	}}
}
