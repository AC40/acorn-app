package approvals

import "acorn/internal/domain"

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

func applePreset(preset domain.Preset, req Request) domain.RuleAction {
	switch {
	case req.destructive():
		return domain.ActionAsk
	case req.readOnly(), preset == domain.PresetAutonomous:
		return domain.ActionAllow
	}
	return domain.ActionAsk
}
