package routines

import (
	"cmp"
	"context"
	"slices"
	"time"

	"acorn/internal/domain"
	"acorn/internal/usertz"
)

// WeekDays is how many days a week view shows.
const WeekDays = 7

// maxMarks is how many runs of one trigger a day shows one by one; more
// become a band.
const maxMarks = 12

// Week is when routines ran and will run, in the user's days.
type Week struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"` // not included
	Timezone string    `json:"timezone"`
	// Runs are single runs, the earliest first.
	Runs []WeekRun `json:"runs"`
	// Bands stand for the runs of a routine that runs often, one per day.
	Bands []WeekBand `json:"bands"`
}

// WeekRun is one run. Run is set when it was, not when it will be.
type WeekRun struct {
	RoutineID string             `json:"routineId"`
	At        time.Time          `json:"at"`
	Run       *domain.RoutineRun `json:"run,omitempty"`
}

// WeekBand is many runs of a routine on one day.
type WeekBand struct {
	RoutineID string    `json:"routineId"`
	First     time.Time `json:"first"`
	Last      time.Time `json:"last"`
	Count     int       `json:"count"`
	// EverySeconds is the time between two of them.
	EverySeconds int `json:"everySeconds"`
	// Past: these were; Failed of them failed.
	Past   bool `json:"past"`
	Failed int  `json:"failed"`
}

// Week returns the runs of WeekDays days from the day of start (the zero
// time: today), of one bot when botID is set.
func (s *Service) Week(ctx context.Context, botID string, start time.Time) (Week, error) {
	loc, now := usertz.Location(ctx, s.store), s.now()
	if start.IsZero() {
		start = now.In(loc)
	}
	y, m, d := start.Date()
	day := func(n int) time.Time { return time.Date(y, m, d+n, 0, 0, 0, 0, loc) }
	w := Week{From: day(0).UTC(), To: day(WeekDays).UTC(), Timezone: usertz.Label(loc), Runs: []WeekRun{}, Bands: []WeekBand{}}
	rs, err := s.List(ctx, botID)
	if err != nil {
		return w, err
	}
	live := map[string]bool{}
	for _, r := range rs {
		live[r.ID] = true
		for _, times := range upcoming(r, now, w.From, w.To) {
			w.add(r.ID, loc, times, nil)
		}
	}
	past, err := s.store.RoutineRunsBetween(ctx, w.From, w.To)
	if err != nil {
		return w, err
	}
	was := map[string][]domain.RoutineRun{}
	for _, r := range past {
		if live[r.RoutineID] {
			was[r.RoutineID] = append(was[r.RoutineID], r)
		}
	}
	for id, runs := range was {
		times := make([]time.Time, len(runs))
		for i, r := range runs {
			times[i] = r.StartedAt
		}
		w.add(id, loc, times, runs)
	}
	slices.SortFunc(w.Runs, func(a, b WeekRun) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.RoutineID, b.RoutineID))
	})
	slices.SortFunc(w.Bands, func(a, b WeekBand) int {
		return cmp.Or(a.First.Compare(b.First), cmp.Compare(a.RoutineID, b.RoutineID))
	})
	return w, nil
}

// add puts sorted times into the week: day by day, one by one or as a band.
// runs belong to times that were.
func (w *Week) add(id string, loc *time.Location, times []time.Time, runs []domain.RoutineRun) {
	for i := 0; i < len(times); {
		j := i + 1
		for y, d := times[i].In(loc).Year(), times[i].In(loc).YearDay(); j < len(times) && times[j].In(loc).YearDay() == d && times[j].In(loc).Year() == y; j++ {
		}
		if j-i <= maxMarks {
			for k := i; k < j; k++ {
				e := WeekRun{RoutineID: id, At: times[k]}
				if runs != nil {
					e.Run = &runs[k]
				}
				w.Runs = append(w.Runs, e)
			}
		} else {
			b := WeekBand{RoutineID: id, First: times[i], Last: times[j-1], Count: j - i, Past: runs != nil}
			gap := times[i+1].Sub(times[i])
			for k := i + 1; k < j; k++ {
				gap = min(gap, times[k].Sub(times[k-1]))
			}
			b.EverySeconds = int(gap.Round(time.Second).Seconds())
			for k := i; runs != nil && k < j; k++ {
				if runs[k].Status == domain.RunError {
					b.Failed++
				}
			}
			w.Bands = append(w.Bands, b)
		}
		i = j
	}
}

// upcoming returns the coming runs of each schedule of a routine in
// [from, to). It asks the same Next as the scheduler.
func upcoming(r domain.Routine, now, from, to time.Time) [][]time.Time {
	if !r.Enabled {
		return nil
	}
	if r.EndsAt != nil && r.EndsAt.Before(to) {
		to = r.EndsAt.Add(1) // a run at that moment still happens
	}
	first := from
	if first.Before(now) || r.MaxRuns > 0 {
		first = now // which runs are left is counted from here
	}
	type run struct {
		at   time.Time
		trig int
	}
	var all []run
	for i, t := range r.Triggers {
		if t.Type != domain.TriggerSchedule || t.Paused || t.Schedule == nil || t.State.NextRunAt == nil {
			continue
		}
		at := t.State.NextRunAt
		if at.Before(first) {
			at = Next(*t.Schedule, first.Add(-1), at)
		}
		for ; at != nil && at.Before(to); at = Next(*t.Schedule, *at, at) {
			all = append(all, run{*at, i})
		}
	}
	slices.SortStableFunc(all, func(a, b run) int { return a.at.Compare(b.at) })
	if r.MaxRuns > 0 {
		all = all[:min(len(all), max(0, r.MaxRuns-r.RunCount))]
	}
	out := make([][]time.Time, len(r.Triggers))
	for _, x := range all {
		if !x.at.Before(from) {
			out[x.trig] = append(out[x.trig], x.at)
		}
	}
	return out
}
