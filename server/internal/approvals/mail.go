package approvals

import "acorn/internal/domain"

const KindMail = "mail"

func mailPreset(preset domain.Preset, req Request) domain.RuleAction {
	switch {
	case req.Class.Effect == domain.Hides, req.destructive():
		return domain.ActionAsk
	case req.readOnly(), preset != domain.PresetCareful:
		return domain.ActionAllow
	}
	return domain.ActionAsk
}
