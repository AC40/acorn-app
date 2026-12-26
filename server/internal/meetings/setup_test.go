package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/meetings/stack"
)

func TestInUse(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	rec := r.s.newRecord(r.bot.ID, "x", domain.MeetingBot)
	at := time.Now()
	rec.State, rec.StartedAt, rec.EndedAt, rec.Work.JoinerID, rec.Problem = domain.MeetingFailed, &at, &at, "bot_1", problem("no_audio", "x", "", true)
	if err := r.st.CreateMeeting(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if calls, unsaved, err := InUse(ctx, r.st); calls != 0 || unsaved != 1 || err != nil {
		t.Fatal(calls, unsaved, err)
	}
	if err := r.s.Disconnect(ctx); err == nil {
		t.Fatal("the only copy of a recording was removed")
	}
	// Deleted by the user, and gone at the joiner: nothing is in the way.
	r.at.set("ended", "meeting_ended")
	r.call("DELETE", "/api/meetings/"+rec.ID, nil, 204)
	r.nothingLeft()
	if err := r.s.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
}

// One missed answer is a busy server, two are a joiner that is down; and the
// apps hear of every change, also of one that a request of an app found.
func TestOneMissedAnswerIsNotDown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stop() // the service also asks the joiner by itself, and an answer to that counts too
	var down atomic.Bool
	front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		if down.Load() {
			w.WriteHeader(502)
			return
		}
		next.ServeHTTP(w, q)
	})
	state := func() string {
		r.s.setup.mu.Lock()
		r.s.setup.health.checkedAt = time.Time{}.Add(time.Hour) // long ago
		r.s.setup.mu.Unlock()
		return r.call("GET", "/api/meetings/setup", nil, 200)["joiner"].(map[string]any)["state"].(string)
	}
	if s := state(); s != "ready" {
		t.Fatal(s)
	}
	bus := r.s.Bus.(*events.Bus)
	sub, _, _, _ := bus.Subscribe(0, 100)
	defer sub.Close()
	down.Store(true)
	if s := state(); s != "ready" {
		t.Fatal("one miss: " + s)
	}
	if s := state(); s != "unreachable" {
		t.Fatal("two misses: " + s)
	}
	down.Store(false)
	if s := state(); s != "ready" {
		t.Fatal("it is back: " + s)
	}
	limit := time.After(10 * time.Second)
	for _, want := range []string{"unreachable", "ready"} {
		for got := ""; got != want; {
			select {
			case e := <-sub.C:
				var set Setup
				if e.Type == events.TypeMeetingsSetup && json.Unmarshal(e.Data, &set) == nil {
					got = set.Joiner.State
				}
			case <-limit:
				t.Fatal("the apps did not hear: " + want)
			}
		}
	}
}

// A list that cannot be read is not an empty list: writing it back would lose
// what is in it.
func TestAListThatCannotBeReadIsNotOverwritten(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "BEGIN:VCALENDAR\r\nX-WR-CALNAME:Team\r\nEND:VCALENDAR\r\n")
	}))
	defer web.Close()
	r.call("POST", "/api/meetings/feeds", map[string]any{"url": web.URL + "/a.ics"}, 200)
	r.key.broken.Store(true)
	r.call("POST", "/api/meetings/feeds", map[string]any{"url": web.URL + "/b.ics"}, 500)
	r.call("DELETE", "/api/meetings/feeds/x", nil, 500)
	r.key.broken.Store(false)
	if f := r.call("GET", "/api/meetings/setup", nil, 200)["feeds"].([]any); len(f) != 1 {
		t.Fatal(f)
	}

	ctx := context.Background()
	for _, key := range []string{keySettings, keyLeftovers, keyMe, keyUpcoming} {
		if err := r.st.SetSetting(ctx, key, "{broken"); err != nil {
			t.Fatal(err)
		}
	}
	r.call("PATCH", "/api/meetings/settings", map[string]any{"autoJoin": true}, 500)
	r.s.addMeName(ctx, "Clara")
	r.s.clear(ctx, leftover{Joiner: "bot_9", Meeting: "m"})
	r.s.Refresh(ctx)
	for _, key := range []string{keySettings, keyLeftovers, keyMe, keyUpcoming} {
		if raw, _ := r.st.Setting(ctx, key); raw != "{broken" {
			t.Errorf("%s was overwritten: %s", key, raw)
		}
	}
	// The end of the run must not wait for lists that stay broken.
	for _, key := range []string{keySettings, keyLeftovers, keyMe, keyUpcoming} {
		_ = r.st.SetSetting(ctx, key, "")
	}
}

func TestTheJoinerOfTheUserIsReadAgainAfterAFailure(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	if err := r.st.SealSetting(ctx, keyRemote, string(domain.MustJSON(remoteJoiner{r.at.URL, "key"}))); err != nil {
		t.Fatal(err)
	}
	r.key.broken.Store(true)
	r.s.forgetJoiner()
	r.s.joiner()
	r.key.broken.Store(false)
	if j := r.s.joiner(); j == nil || j.own {
		t.Fatalf("the user's Attendee is forgotten: %+v", j)
	}
}

// A setup that has only begun ends when the user takes the joiner away, and
// does not come back as a failure.
func TestTheJoinerIsTakenAwayDuringItsSetup(t *testing.T) {
	t.Parallel()
	if why := stack.Supported(); why != "" {
		t.Skip(why)
	}
	r := newRig(t)
	r.s.setup.mu.Lock()
	r.s.setup.docker = &stack.Docker{}
	r.s.setup.mu.Unlock()
	made := make(chan bool, 1)
	r.s.installStack = func(ctx context.Context, _ *stack.Docker, _ stack.Options, _ stack.Progress) (stack.Connection, error) {
		select {
		case <-ctx.Done():
			made <- false
			return stack.Connection{}, ctx.Err()
		case <-time.After(20 * time.Second):
			made <- true
			return stack.Connection{}, nil
		}
	}
	r.call("POST", "/api/meetings/joiner/install", nil, 202)
	j := r.call("DELETE", "/api/meetings/joiner", nil, 200)["joiner"].(map[string]any)
	if j["state"] != "not_set_up" || r.s.setup.isInstalling() {
		t.Fatal(j)
	}
	select {
	case ok := <-made:
		if ok {
			t.Fatal("the setup went on")
		}
	default: // it was stopped before it began
	}
}

func TestTheSizeOfTheAudioIsMeasuredAgainAfterAChange(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	size := func() float64 {
		return r.call("GET", "/api/meetings/setup", nil, 200)["storage"].(map[string]any)["bytes"].(float64)
	}
	if n := size(); n != 0 {
		t.Fatal(n)
	}
	id := r.recorded("client-0300", said("eng", "speaker_0|0|Hello"))
	if n := size(); n != 3 {
		t.Fatal(n)
	}
	if err := r.s.Drop(id); err != nil {
		t.Fatal(err)
	}
	if n := size(); n != 0 {
		t.Fatal(n)
	}
}

// Addresses that cannot be opened any more must not lock the user out.
func TestUnreadableCalendarAddressesCanBeRemoved(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if err := r.st.SealSetting(context.Background(), keyFeeds, `[{"id":"a","url":"https://example.com/a.ics"}]`); err != nil {
		t.Fatal(err)
	}
	r.key.broken.Store(true)
	feeds := r.call("GET", "/api/meetings/setup", nil, 200)["feeds"].([]any)
	if len(feeds) != 1 || feeds[0].(map[string]any)["problem"] == nil {
		t.Fatal(feeds)
	}
	after := r.call("DELETE", "/api/meetings/feeds/"+feeds[0].(map[string]any)["id"].(string), nil, 200)["feeds"].([]any)
	if len(after) != 0 {
		t.Fatal(after)
	}
}
