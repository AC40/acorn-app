package api_test

import (
	"slices"
	"testing"

	"acorn/internal/doctor"
)

func TestDoctorOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	var got struct{ Checks []doctor.Check }
	h.do("GET", "/api/doctor", nil, 200, &got)
	state := func(id string) doctor.State {
		i := slices.IndexFunc(got.Checks, func(c doctor.Check) bool { return c.ID == id })
		if i < 0 {
			t.Fatalf("no check %q in %+v", id, got.Checks)
		}
		return got.Checks[i].State
	}
	if state("data") != "ok" || state("database") != "ok" || state("brains") != "fail" || state("backups") != "warn" {
		t.Fatalf("%+v", got.Checks)
	}
	h.do("PATCH", "/api/backups/settings", map[string]any{"every": "daily"}, 200, nil)
	h.do("GET", "/api/doctor", nil, 200, &got)
	if state("backups") != "ok" {
		t.Fatalf("%+v", got.Checks)
	}
	h.do("POST", "/api/doctor/brains/fix", nil, 409, nil)
	h.do("POST", "/api/doctor/data/fix", nil, 200, nil) // nothing to do
}
