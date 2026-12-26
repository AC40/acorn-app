package usage

import (
	"context"
	"testing"
	"time"
)

func TestResetOf(t *testing.T) {
	a, b, c := time.Now().Add(time.Hour), time.Now().Add(48*time.Hour), time.Now().Add(72*time.Hour)
	session := Window{ID: "five_hour", UsedPercent: 100, ResetsAt: &a}
	half := Window{ID: "seven_day", UsedPercent: 60, ResetsAt: &b}
	week := Window{ID: "seven_day", UsedPercent: 99.6, ResetsAt: &b}
	opus := Window{ID: "seven_day_opus", UsedPercent: 100, ResetsAt: &c}
	for name, x := range map[string]struct {
		ws    []Window
		model string
		want  *time.Time
	}{
		"nothing full":           {[]Window{half}, "haiku", nil},
		"session":                {[]Window{session, half}, "haiku", &a},
		"both: the later one":    {[]Window{session, week}, "haiku", &b},
		"opus window for opus":   {[]Window{session, opus}, "claude-opus-4", &c},
		"opus window for haiku":  {[]Window{session, opus}, "haiku", &a},
		"opus window, model n/k": {[]Window{opus}, "", nil},
		"no reset time":          {[]Window{{ID: "extra_usage", UsedPercent: 100}}, "haiku", nil},
	} {
		s := NewLimits(LimitsDeps{OnChange: func([]Limits) {}, MonthSpend: func(context.Context) map[string]float64 { return nil }, Sources: func(context.Context) []Source {
			return []Source{{ID: "claude-acp", Read: func(context.Context) (Limits, error) { return Limits{Windows: x.ws}, nil }}}
		}})
		got := s.ResetOf(context.Background(), "claude-acp", x.model)
		if (got == nil) != (x.want == nil) || got != nil && !got.Equal(*x.want) {
			t.Errorf("%s: got %v want %v", name, got, x.want)
		}
		if s.ResetOf(context.Background(), "other", x.model) != nil {
			t.Error("a source that is not there has a reset")
		}
	}
}
