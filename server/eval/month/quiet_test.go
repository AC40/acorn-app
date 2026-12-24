package month

import "testing"

// The small set about quiet days: too small for the bounds of the others.
func TestQuietSet(t *testing.T) {
	s := load(t, "quiet")
	sc := score(s, "perfect")
	show(t, sc, "fact", "promise", "interruption", "urgent", "raised though done")
	if sc.FactsRight.Share() != 100 || sc.Raised.Share() != 100 || sc.RaisedDone.N != 0 || sc.Deserved.Share() != 100 || sc.QuietDays.N != 0 || sc.QuietDays.Of != 5 || sc.UrgentInTime.Share() != 100 {
		t.Fatalf("%+v", summary(sc))
	}
	if sc := score(s, "noisy"); sc.QuietDays.N < 3 || sc.RaisedDone.Share() < 80 {
		t.Fatalf("%+v", summary(sc))
	}
	if sc := score(s, "silent"); sc.Interruptions != 0 || sc.UrgentInTime.N != 0 {
		t.Fatalf("%+v", summary(sc))
	}
}
