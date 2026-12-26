package acorntools

import (
	"fmt"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// optionArgs are the optional settings of a routine as a bot writes them.
type optionArgs struct {
	Beside   *bool   `json:"beside"`
	Missed   *string `json:"missed"`
	EndsAt   *string `json:"endsAt"`
	MaxRuns  *int    `json:"maxRuns"`
	Remember *bool   `json:"remember"`
	Model    *string `json:"model"`
}

func withOptions(props map[string]any) map[string]any {
	props["beside"] = tools.Flag("Run in a session of its own next to the chat, so the chat stays free while it works. The run does not see the chat; its result still goes into the chat. Default false.")
	props["missed"] = tools.Enum("What happens with runs that were due while the server was off: run_once (default) runs once, late; skip waits for the next time; tell does not run and tells the user", domain.MissedRunOnce, domain.MissedSkip, domain.MissedTell)
	props["endsAt"] = tools.Str("When the routine ends: local time like 2026-12-24T09:00, or a date like 2026-12-24 (to the end of that day). Leave it out for no end.")
	props["maxRuns"] = tools.Num("End after this many runs. Leave it out for no limit.")
	props["remember"] = tools.Flag("Give each run what earlier runs reported, so that nothing is reported twice. Default true.")
	props["model"] = tools.Str("Model of the runs, when the user names one that is not yours (an id of your own agent, for example \"haiku\"). Leave it out for your own model.")
	return props
}

// endTime reads an end date in the user's zone; a bare date means the end
// of that day.
func endTime(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if d, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return d.AddDate(0, 0, 1).Add(-time.Minute).UTC(), nil
	}
	sc, err := scheduleArg{Type: domain.ScheduleOnce, At: s}.resolve(loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("cannot read endsAt %q: write it like 2026-12-24 or 2026-12-24T09:00", s)
	}
	return *sc.At, nil
}

func modelBrain(bot domain.Bot, model string) domain.Brain {
	b := bot.Brain
	b.Model = strings.TrimSpace(model)
	return b
}

func (a optionArgs) resolve(bot domain.Bot, loc *time.Location) (domain.RoutineOptions, error) {
	o := domain.RoutineOptions{Beside: domain.Deref(a.Beside), Missed: domain.Deref(a.Missed), MaxRuns: domain.Deref(a.MaxRuns), Remember: a.Remember}
	if s := domain.Deref(a.EndsAt); strings.TrimSpace(s) != "" {
		at, err := endTime(s, loc)
		if err != nil {
			return o, err
		}
		o.EndsAt = &at
	}
	if m := domain.Deref(a.Model); strings.TrimSpace(m) != "" {
		o.Brain = domain.Ptr(modelBrain(bot, m))
	}
	return o, nil
}

func (a optionArgs) patch(bot domain.Bot, loc *time.Location) (domain.RoutineOptionsPatch, error) {
	p := domain.RoutineOptionsPatch{Beside: a.Beside, Missed: a.Missed, Remember: a.Remember}
	if a.MaxRuns != nil {
		p.MaxRuns = domain.Some(*a.MaxRuns)
	}
	if a.EndsAt != nil {
		p.EndsAt = domain.Optional[time.Time]{Set: true, Null: true}
		if strings.TrimSpace(*a.EndsAt) != "" {
			at, err := endTime(*a.EndsAt, loc)
			if err != nil {
				return p, err
			}
			p.EndsAt = domain.Some(at)
		}
	}
	if a.Model != nil {
		p.Brain = domain.Optional[domain.Brain]{Set: true, Null: true}
		if strings.TrimSpace(*a.Model) != "" {
			p.Brain = domain.Some(modelBrain(bot, *a.Model))
		}
	}
	return p, nil
}
