package approvals

import "acorn/internal/domain"

// KindApple is the kind of a request for Apple data: calendar, reminders,
// contacts, notes, mail, messages, location and Health (internal/apple).
const KindApple = "apple"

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
func applePreset(preset domain.Preset, req Request) domain.RuleAction {
	switch {
	case req.destructive():
		return domain.ActionAsk
	case req.readOnly(), preset == domain.PresetAutonomous:
		return domain.ActionAllow
	}
	return domain.ActionAsk
}
