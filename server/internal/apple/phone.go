package apple

import (
	"context"
	"slices"
	"strings"
	"time"

	"acorn/internal/tools"
)

func (s *Service) locationTools() []tools.Tool {
	return []tools.Tool{tool(s, "location_current", "Get the location", "Get where the user's iPhone is now: place and coordinates. It works only while Acorn is open on the iPhone.", reads, tools.Clean,
		tools.Schema(tools.Props{"device": tools.Str(deviceHelp)}), func(ctx context.Context, call tools.Call, a struct{ Device string }) (tools.Result, error) {
			var w struct {
				Latitude  float64   `json:"latitude"`
				Longitude float64   `json:"longitude"`
				Accuracy  float64   `json:"accuracyMeters"`
				At        time.Time `json:"at"`
				Place     string    `json:"place"`
				Rough     bool      `json:"rough"`
			}
			d, err := s.ask(ctx, request{call: call, kind: Location, action: "location", device: a.Device}, &w)
			if err != nil {
				return tools.Result{}, err
			}
			note := ""
			if w.Rough {
				note = "The user shares only the approximate place (some kilometers)."
			}
			loc := s.loc(ctx)
			return tools.Text(tools.Compact(struct {
				Place    string  `json:"place,omitempty"`
				Lat      float64 `json:"latitude"`
				Lon      float64 `json:"longitude"`
				Accuracy float64 `json:"accuracyMeters"`
				At       string  `json:"at"`
				TimeZone string  `json:"timeZone"`
				Device   string  `json:"device"`
				Note     string  `json:"note,omitempty"`
			}{w.Place, w.Latitude, w.Longitude, w.Accuracy, local(w.At, loc), loc.String(), d.Name, note})), nil
		})}
}

// healthMetrics with their units, in the order they are shown.
var healthMetrics = []string{"steps", "distance_km", "flights", "active_kcal", "exercise_min", "stand_hours", "sleep_hours",
	"resting_heart_rate", "heart_rate", "heart_rate_variability_ms", "weight_kg", "workouts"}

func (s *Service) healthTools() []tools.Tool {
	return []tools.Tool{tool(s, "health_read", "Read Health", "Read daily values from the Health app of the user's iPhone. It works only while Acorn is open on the iPhone and the iPhone is unlocked. This is private health data: use it only for what the user asked.", reads, tools.Clean,
		tools.Schema(tools.Props{"metrics": tools.Props{"type": "array", "items": tools.Props{"type": "string", "enum": healthMetrics}, "description": "What to read (default: steps, sleep_hours, active_kcal, workouts)."},
			"from": tools.Str("First day (default: 6 days ago)."), "to": tools.Str("Last day, included (default: today). At most 92 days."), "device": tools.Str(deviceHelp)}), s.healthRead)}
}

func (s *Service) healthRead(ctx context.Context, call tools.Call, a struct {
	Metrics          []string
	From, To, Device string
}) (tools.Result, error) {
	if len(a.Metrics) == 0 {
		a.Metrics = []string{"steps", "sleep_hours", "active_kcal", "workouts"}
	}
	for _, m := range a.Metrics {
		if !slices.Contains(healthMetrics, m) {
			return tools.Result{}, errorf("%q is not a metric. Use: %s.", m, strings.Join(healthMetrics, ", "))
		}
	}
	loc := s.loc(ctx)
	if a.From == "" {
		to := s.Now().In(loc)
		if a.To != "" {
			m, err := parseMoment("to", a.To, loc)
			if err != nil {
				return tools.Result{}, err
			}
			to = m.at
		}
		a.From = string(DayOf(to.AddDate(0, 0, -6)))
	}
	if a.To == "" {
		a.To = string(DayOf(s.Now().In(loc)))
	}
	sp, err := parseSpan(a.From, a.To, s.Now(), loc, 7, 92, true)
	if err != nil {
		return tools.Result{}, err
	}
	p := sp.params(loc)
	p["metrics"] = a.Metrics
	var out struct {
		Days []struct {
			Day    string             `json:"day"`
			Values map[string]float64 `json:"values"`
		} `json:"days"`
		Workouts []struct {
			Type     string    `json:"type"`
			Start    time.Time `json:"start"`
			Minutes  float64   `json:"minutes"`
			Kcal     float64   `json:"kcal"`
			Distance float64   `json:"distanceKm"`
		} `json:"workouts"`
	}
	d, err := s.ask(ctx, request{call: call, kind: Health, action: "health", params: p, device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	head := tools.Props{"timeZone": loc.String(), "device": d.Name}
	rows, found := make([]tools.Props, 0, len(out.Days)), false
	for _, day := range out.Days {
		row := tools.Props{"day": day.Day}
		for k, v := range day.Values {
			row[k], found = v, true
		}
		rows = append(rows, row)
	}
	if slices.Contains(a.Metrics, "workouts") {
		ws := []tools.Props{}
		for _, w := range out.Workouts {
			row := tools.Props{"type": w.Type, "start": local(w.Start, loc), "minutes": w.Minutes}
			if w.Kcal > 0 {
				row["kcal"] = w.Kcal
			}
			if w.Distance > 0 {
				row["distanceKm"] = w.Distance
			}
			ws, found = append(ws, row), true
		}
		head["workouts"] = ws
	}
	if !found {
		head["note"] = "No values. Either nothing was recorded, or the user did not allow Acorn to read it: iPhones do not tell apps which. The user can check in Settings › Privacy & Security › Health › Acorn."
	}
	return tools.Text(tools.Table(head, "days", rows, "")), nil
}
