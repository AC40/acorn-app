package reminders

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

type world struct {
	t       *testing.T
	st      *store.Store
	s       *Service
	now     time.Time
	device  string
	inUse   bool
	phoneOn bool
	late    map[string]time.Time
	kept    map[string]bool
	got     []string
}

func (w *world) AppThatShowsReminders(context.Context) (string, bool)  { return w.device, w.inUse }
func (w *world) TakesRequests(context.Context) bool                    { return w.phoneOn }
func (w *world) ToldLate(id string) (time.Time, bool)                  { return w.late[id], w.kept[id] }
func (w *world) Remind(_ context.Context, rs []domain.ApprovalRequest) { w.take("phone", rs) }
func (w *world) Publish(_ string, data any) {
	r := data.(Reminder)
	w.take(r.DeviceID, r.Requests)
}

func (w *world) take(place string, rs []domain.ApprovalRequest) {
	var ids []string
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	slices.Sort(ids)
	for _, id := range ids {
		place += " " + id
	}
	w.got = append(w.got, w.now.Format("15:04 ")+place)
}

func newWorld(t *testing.T) *world {
	t.Helper()
	st, err := store.Open(t.Context(), storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	w := &world{t: t, st: st, now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC), device: "mac", inUse: true, late: map[string]time.Time{}, kept: map[string]bool{}}
	w.s = New(Deps{Store: st, Bus: w, Apps: w, Phone: w, Muted: func(_ context.Context, chat string) bool { return chat == "quiet" }})
	return w
}

func (w *world) ask(id, bot string, ends time.Duration) domain.ApprovalRequest {
	w.t.Helper()
	r := domain.ApprovalRequest{ID: id, BotID: bot, Kind: approvals.KindQuestion, Title: "?", State: domain.ApprovalPending, CreatedAt: w.now}
	if ends > 0 {
		r.ExpiresAt = domain.Ptr(w.now.Add(ends))
	}
	if err := w.st.CreateApprovalRequest(w.t.Context(), r); err != nil {
		w.t.Fatal(err)
	}
	return r
}

func (w *world) end(r domain.ApprovalRequest, state domain.ApprovalState) {
	w.t.Helper()
	r.State, r.DecidedAt = state, &w.now
	if err := w.st.ResolveApprovalRequest(w.t.Context(), r, nil); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) pass(d time.Duration) {
	for end := w.now.Add(d); w.now.Before(end); {
		w.now = w.now.Add(20 * time.Second)
		w.s.remind(w.t.Context(), w.now)
	}
}

func (w *world) want(want ...string) {
	w.t.Helper()
	if !slices.Equal(w.got, want) {
		w.t.Errorf("got %q, want %q", w.got, want)
	}
}

func TestTwoRemindersAndNeverAgain(t *testing.T) {
	w := newWorld(t)
	w.ask("a", "b", 0)
	w.pass(48 * time.Hour)
	w.want("10:15 mac a", "14:00 mac a")
}

func TestARequestThatEndsAfterHalfAnHourRemindsOnce(t *testing.T) {
	w := newWorld(t)
	r := w.ask("a", "b", 30*time.Minute)
	w.pass(30 * time.Minute)
	w.end(r, domain.ApprovalExpired)
	w.pass(6 * time.Hour)
	w.want("10:15 mac a")
}

func TestNoReminderForWhatHasItsAnswerOrIsAboutToEnd(t *testing.T) {
	w := newWorld(t)
	w.end(w.ask("answered", "b", 0), domain.ApprovalAllowed)
	w.end(w.ask("stopped", "b", 0), domain.ApprovalCancelled)
	w.ask("ends", "b", 15*time.Minute+30*time.Second)
	w.ask("muted", "quiet", 0)
	w.pass(5 * time.Hour)
	w.want()
}

func TestRequestsCloseTogetherShareOne(t *testing.T) {
	w := newWorld(t)
	w.ask("a", "b", 0)
	w.pass(4 * time.Minute)
	w.ask("b", "c", 0)
	w.pass(6 * time.Minute)
	w.ask("later", "b", 0)
	w.pass(6 * time.Hour)
	w.want("10:15 mac a b", "10:25 mac later", "14:00 mac a b", "14:10 mac later")
}

func TestOnePlaceReminds(t *testing.T) {
	for _, c := range []struct {
		name         string
		device       string
		inUse, phone bool
		want         []string
	}{
		{"an app in use", "mac", true, true, []string{"10:15 mac a"}},
		{"nobody is there", "mac", false, true, []string{"10:15 phone a"}},
		{"nobody is there and no ntfy", "mac", false, false, []string{"10:15 mac a"}},
		{"nowhere", "", false, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.device, w.inUse, w.phoneOn = c.device, c.inUse, c.phone
			w.ask("a", "b", 0)
			w.pass(time.Hour)
			w.want(c.want...)
		})
	}
}

func TestAfterAFirstAlertThatCameLateTheReminderWaits(t *testing.T) {
	w := newWorld(t)
	w.inUse, w.phoneOn = false, true
	w.ask("a", "b", 0)
	w.kept["a"] = true
	w.pass(16 * time.Minute)
	w.want()
	w.kept["a"], w.late["a"] = false, w.now
	w.pass(6 * time.Hour)
	w.want("10:31 phone a", "14:00 phone a")
}

func TestAServerThatSleptRemindsOnce(t *testing.T) {
	w := newWorld(t)
	w.ask("a", "b", 0)
	w.now = w.now.Add(5 * time.Hour)
	w.pass(6 * time.Hour)
	w.want("15:00 mac a")
}
