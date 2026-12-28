package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

const (
	spendingKey  = "spending_limits"
	warnedPrefix = "spending_warned:"
	warnAt       = 0.8
)

type spendingSettings struct {
	All      *float64           `json:"all,omitempty"`
	Bots     map[string]float64 `json:"bots,omitempty"`
	Fallback map[string]string  `json:"fallback,omitempty"`
}

type BotSpending struct {
	BotID        string   `json:"botId"`
	LimitUSD     *float64 `json:"limitUsd"`
	SpentUSD     float64  `json:"spentUsd"`
	UsesFallback bool     `json:"usesFallback"`
}

type Spending struct {
	LimitUSD *float64      `json:"limitUsd"`
	SpentUSD float64       `json:"spentUsd"`
	ResetsAt time.Time     `json:"resetsAt"`
	Bots     []BotSpending `json:"bots"`
}

type SpendingPatch struct {
	BotID       string                    `json:"botId"`
	LimitUSD    domain.Optional[*float64] `json:"limitUsd"`
	UseFallback *bool                     `json:"useFallback"`
}

type OverLimit struct {
	LimitUSD, SpentUSD float64
	ForAll             bool
	ResetsAt           time.Time

	day string
}

var (
	_ runtime.CauseError = (*OverLimit)(nil)
	_ runtime.UserError  = (*OverLimit)(nil)
)

func (e *OverLimit) Error() string { return e.UserMessage() }

func (e *OverLimit) Cause() (string, time.Time) { return domain.CauseSpending, e.ResetsAt }

func (e *OverLimit) UserCode() string { return "spending_limit" }
func (e *OverLimit) UserMessage() string {
	if e.ForAll {
		return "Your bots reached the spending limit of " + dollars(e.LimitUSD) + " for this month."
	}
	return "This bot reached its spending limit of " + dollars(e.LimitUSD) + " for this month."
}
func (e *OverLimit) UserHint() string {
	where := "in the bot's settings"
	if e.ForAll {
		where = "on the Usage page"
	}
	return "Raise it " + where + ", or wait until " + e.day + "."
}

func dollars(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	if s[len(s)-3:] == ".00" {
		s = s[:len(s)-3]
	}
	return "$" + s
}

var (
	errNoLimits = &runtime.Problem{Code: "internal", Status: 500,
		Message: "Acorn cannot read your spending limits, so nothing that costs money goes on.", Hint: "Set the limits again on the Usage page."}
	errNoSum = &runtime.Problem{Code: "internal", Status: 500,
		Message: "Acorn cannot read what your bots spent this month, so nothing that costs money goes on.", Hint: "Try again. If it keeps failing, check the server log (acorn doctor)."}
)

func (s *Service) spendingSettings(ctx context.Context) (spendingSettings, error) {
	v, err := s.st.Setting(ctx, spendingKey)
	if err != nil || v == "" {
		return spendingSettings{}, err
	}
	var x spendingSettings
	if err := json.Unmarshal([]byte(v), &x); err != nil {
		return spendingSettings{}, fmt.Errorf("%w (%w)", errNoLimits, err)
	}
	return x, nil
}

func (s *Service) month(ctx context.Context) (from, to time.Time, name string) {
	from, _, _ = bounds(RangeMonth, s.now(), s.tz(ctx))
	return from, from.AddDate(0, 1, 0), from.Format("2006-01")
}

func (s *Service) Spending(ctx context.Context) (Spending, error) {
	set, err := s.spendingSettings(ctx)
	if errors.Is(err, errNoLimits) {
		s.log.Warn("usage: the page shows no spending limits", "err", err)
		err = nil
	}
	if err != nil {
		return Spending{}, err
	}
	from, to, month := s.month(ctx)
	spent, err := s.st.SpentByBot(ctx, from)
	if err != nil {
		return Spending{}, err
	}
	out := Spending{LimitUSD: set.All, ResetsAt: to.UTC(), Bots: []BotSpending{}}
	for id, usd := range spent {
		out.SpentUSD += usd
		if _, ok := set.Bots[id]; !ok && id != "" {
			out.Bots = append(out.Bots, BotSpending{BotID: id, SpentUSD: usd, UsesFallback: set.Fallback[id] == month})
		}
	}
	for id, limit := range set.Bots {
		if _, err := s.st.Bot(ctx, id); errors.Is(err, store.ErrNotFound) {
			if usd, ok := spent[id]; ok {
				out.Bots = append(out.Bots, BotSpending{BotID: id, SpentUSD: usd})
			}
			continue
		} else if err != nil {
			return Spending{}, err
		}
		out.Bots = append(out.Bots, BotSpending{BotID: id, LimitUSD: &limit, SpentUSD: spent[id], UsesFallback: set.Fallback[id] == month})
	}
	sort.Slice(out.Bots, func(i, j int) bool {
		a, b := out.Bots[i], out.Bots[j]
		if a.SpentUSD != b.SpentUSD {
			return a.SpentUSD > b.SpentUSD
		}
		return a.BotID < b.BotID
	})
	return out, nil
}

func (s *Service) SetSpending(ctx context.Context, p SpendingPatch) error {
	s.spendingEditMu.Lock()
	defer s.spendingEditMu.Unlock()
	set, err := s.spendingSettings(ctx)
	if errors.Is(err, errNoLimits) && p.LimitUSD.Set {
		s.log.Warn("usage: new spending limits take the place of those that cannot be read", "err", err)
		err = nil
	}
	if err != nil {
		return err
	}
	if p.LimitUSD.Set {
		limit := p.LimitUSD.Value
		if limit != nil && !(*limit >= 0.01 && *limit <= 1_000_000) {
			return httpx.Invalid("A spending limit is at least $0.01 and at most $1,000,000.", "Check the fields and try again.")
		}
		switch {
		case p.BotID == "":
			set.All = limit
		case limit == nil:
			delete(set.Bots, p.BotID)
		default:
			if set.Bots == nil {
				set.Bots = map[string]float64{}
			}
			set.Bots[p.BotID] = *limit
		}
	}
	if p.UseFallback != nil && p.BotID != "" {
		if *p.UseFallback {
			if set.Fallback == nil {
				set.Fallback = map[string]string{}
			}
			_, _, set.Fallback[p.BotID] = s.month(ctx)
		} else {
			delete(set.Fallback, p.BotID)
		}
	}
	return s.st.SetSetting(ctx, spendingKey, string(domain.MustJSON(set)))
}

func (s *Service) MaySpend(ctx context.Context, botID string, pending float64) error {
	set, err := s.spendingSettings(ctx)
	if errors.Is(err, errNoLimits) {
		return err
	}
	if err != nil {
		s.log.Warn("usage: cannot read the spending limits", "err", err)
		return nil
	}
	own, has := set.Bots[botID]
	if !has && set.All == nil {
		return nil
	}
	from, to, _ := s.month(ctx)
	spent, err := s.st.SpentByBot(ctx, from)
	if err != nil {
		return fmt.Errorf("%w (%w)", errNoSum, err)
	}
	over := &OverLimit{ResetsAt: to.UTC(), day: to.Format("January 2")}
	if usd := spent[botID] + pending; has && usd >= own {
		over.LimitUSD, over.SpentUSD = own, usd
		return over
	}
	usd := pending
	for _, x := range spent {
		usd += x
	}
	if set.All != nil && usd >= *set.All {
		over.LimitUSD, over.SpentUSD, over.ForAll = *set.All, usd, true
		return over
	}
	return nil
}

func (s *Service) UsesFallback(ctx context.Context, botID string) bool {
	set, err := s.spendingSettings(ctx)
	if err != nil {
		s.log.Warn("usage: cannot read who may use a fallback brain at a limit", "err", err)
		return false
	}
	_, _, month := s.month(ctx)
	return set.Fallback[botID] == month
}

func (s *Service) Counted(b runtime.Brain) bool {
	if b.Kind != runtime.BrainAPI {
		return false
	}
	switch b.Provider {
	case "anthropic", "openai", "openrouter", "google":
		return true
	}
	_, ok := s.prices.of(b.Model)
	return ok
}

func (s *Service) warnSpending(ctx context.Context, botID, botName string) {
	s.spendingEditMu.Lock()
	defer s.spendingEditMu.Unlock()
	set, err := s.spendingSettings(ctx)
	if err == nil && set.All == nil && len(set.Bots) == 0 {
		return
	}
	var now Spending
	if err == nil {
		now, err = s.Spending(ctx)
	}
	if err != nil {
		s.log.Warn("usage: cannot check if a spending limit is near", "bot", botID, "err", err)
		return
	}
	_, to, month := s.month(ctx)
	tell := func(id, who, whose string, limit, spent float64) {
		if spent < limit*warnAt {
			return
		}
		mark := month + "|" + dollars(limit)
		if v, err := s.st.Setting(ctx, warnedPrefix+id); err != nil {
			s.log.Warn("usage: cannot read whether the user knows about a limit", "bot", id, "err", err)
			return
		} else if v == mark {
			return
		}
		title := fmt.Sprintf("%s used %d%% of %s spending limit", who, int(spent/limit*100), whose)
		then := "At the limit, turns on an API key stop until " + to.Format("January 2") + "."
		if spent >= limit {
			title = fmt.Sprintf("%s reached %s spending limit", who, whose)
			then = "Turns on an API key stop until " + to.Format("January 2") + ", or until you raise the limit."
		}
		err := s.notify(ctx, id, title, fmt.Sprintf("%s of %s this month. %s", dollars(spent), dollars(limit), then))
		if err == nil {
			err = s.st.SetSetting(ctx, warnedPrefix+id, mark)
		}
		if err != nil {
			s.log.Warn("usage: tell the user that a spending limit is near", "bot", id, "err", err)
		}
	}
	for _, b := range now.Bots {
		if b.BotID == botID && b.LimitUSD != nil {
			tell(botID, botName, "its", *b.LimitUSD, b.SpentUSD)
		}
	}
	if now.LimitUSD != nil {
		tell("", "Your bots", "the", *now.LimitUSD, now.SpentUSD)
	}
}
