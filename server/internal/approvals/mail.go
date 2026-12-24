package approvals

import "acorn/internal/domain"

// KindMail is the kind of a request for one of the user's mail accounts
// (internal/mailaccounts).
const KindMail = "mail"

// mailPreset decides a request for a mail account when no rule matches. The
// user has given the bot this account, so reading is allowed. Balanced also
// allows what only sorts mail; the bin asks.
func mailPreset(preset string, req Request) string {
	switch {
	case NeedsPerson(req.Kind, req.Tool), req.Destructive != nil && *req.Destructive:
		return domain.ActionAsk
	case req.ReadOnly != nil && *req.ReadOnly, preset != domain.PresetCareful:
		return domain.ActionAllow
	}
	return domain.ActionAsk
}
