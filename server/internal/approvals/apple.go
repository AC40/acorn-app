package approvals

import "acorn/internal/domain"

// KindApple is the kind of a request for Apple data: calendar, reminders,
// contacts, notes, mail, messages, location and Health (internal/apple).
const KindApple = "apple"

// personTools need a person every time: what they do cannot be taken back.
var personTools = map[string]bool{
	"mail_send": true, "message_send": true,
	"calendar_event_delete": true, "reminder_delete": true,
}

// NeedsPerson reports whether a person must allow each single request: no
// preset and no allow rule does, and the card offers no "Always allow".
// Deny rules still work.
func NeedsPerson(kind, tool string) bool {
	return kind == KindApple && personTools[tool] || SendsText(kind, tool)
}

// SendsText reports whether a request sends a text to people. Its card shows
// the recipients and the whole text.
func SendsText(kind, tool string) bool {
	return kind == KindApple && (tool == "mail_send" || tool == "message_send") ||
		kind == KindMail && (tool == "mailbox_send" || tool == "mailbox_reply")
}

func personOptions() []domain.ApprovalOption {
	var out []domain.ApprovalOption
	for _, o := range DefaultOptions() {
		if o.Kind != domain.DecisionAllowAlways {
			out = append(out, o)
		}
	}
	return out
}

// applePreset decides a request for Apple data when no rule matches. The
// user has already given the bot this kind of data, so reading is allowed;
// creating and changing asks, except for an autonomous bot.
func applePreset(preset string, req Request) string {
	switch {
	case NeedsPerson(req.Kind, req.Tool), req.Destructive != nil && *req.Destructive:
		return domain.ActionAsk
	case req.ReadOnly != nil && *req.ReadOnly, preset == domain.PresetAutonomous:
		return domain.ActionAllow
	}
	return domain.ActionAsk
}
