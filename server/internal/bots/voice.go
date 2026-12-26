package bots

import (
	"strings"

	"acorn/internal/domain"
)

// applyVoice sets or clears the bot's own voice.
func applyVoice(b *domain.Bot, in domain.Optional[domain.BotVoice]) error {
	b.Voice = nil
	if in.Null {
		return nil
	}
	v := in.Value
	for _, f := range []*string{&v.ID, &v.Name, &v.Provider, &v.System, &v.SystemName} {
		if *f = strings.TrimSpace(*f); len(*f) > 200 {
			return invalid("that voice is not valid")
		}
	}
	if len(v.ID) > 64 || strings.ContainsAny(v.ID, "/?# ") {
		return invalid("that voice id is not valid")
	}
	if v.ID == "" {
		v.Name, v.Provider = "", ""
	}
	if v.System == "" {
		v.SystemName = ""
	}
	if v != (domain.BotVoice{}) {
		b.Voice = &v
	}
	return nil
}
