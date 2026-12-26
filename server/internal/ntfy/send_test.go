package ntfy

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

// request is what a server of the test got.
type request struct {
	host, auth, text string
	at               time.Time
}

// servers is every ntfy server there is. They work until answer says else.
type servers struct {
	mu     sync.Mutex
	got    []request
	status map[string]int // by host
	slow   time.Duration  // until each answer
}

func (f *servers) RoundTrip(r *http.Request) (*http.Response, error) {
	var m message
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		return nil, err
	}
	time.Sleep(f.slow) // on the clock of the test
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, request{r.URL.Host, r.Header.Get("Authorization"), m.Message, time.Now()})
	status := f.status[r.URL.Host]
	if status == 0 {
		status = 200
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"x","event":"message"}`))}, nil
}

func (f *servers) answer(host string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[host] = status
}

func (f *servers) requests() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]request(nil), f.got...)
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// newService is on, with server a.example and its token.
func newService(t *testing.T) (*Service, *servers) {
	t.Helper()
	s := New(Deps{Store: openStore(t), Bus: events.NewBus(10), Log: slog.New(slog.DiscardHandler),
		AppOnline: func(context.Context) bool { return false },
		Muted:     func(_ context.Context, chat string) bool { return chat == "quiet" },
		Scrub:     func(_ context.Context, text string) string { return text }})
	f := &servers{status: map[string]int{}}
	s.http.Transport = f
	set(t, s, Input{Enabled: domain.Ptr(true), Server: domain.Ptr("https://a.example"), Topic: domain.Ptr("t"), Token: domain.Ptr("tk_a")})
	return s, f
}

func set(t *testing.T, s *Service, in Input) View {
	t.Helper()
	v, err := s.Set(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func problem(t *testing.T, s *Service) string {
	t.Helper()
	v, err := s.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return domain.Deref(v.Problem)
}

func noteEvent(botID string) events.Event {
	return event(events.TypeNotification, domain.Notification{ID: domain.NewID(), BotID: botID, Title: "News", CreatedAt: time.Now()})
}

func event(typ string, data any) events.Event {
	return events.Event{Type: typ, Data: domain.MustJSON(data)}
}

// running runs the service in a bubble of time until the test ends.
func running(t *testing.T, f func(t *testing.T, s *Service, web *servers)) {
	synctest.Test(t, func(t *testing.T) {
		s, web := newService(t)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { s.Run(ctx); close(done) }()
		defer func() { cancel(); <-done }()
		synctest.Wait()
		f(t, s, web)
	})
}

func TestTriesAgainWhenTheServerIsAway(t *testing.T) {
	running(t, func(t *testing.T, s *Service, web *servers) {
		web.answer("a.example", 503)
		s.Bus.Publish(events.TypeNotification, domain.Notification{ID: "1", CreatedAt: time.Now()})
		start := time.Now()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if n := len(web.requests()); n != 2 {
			t.Fatalf("%d tries in ten seconds", n)
		}
		web.answer("a.example", 200)
		time.Sleep(time.Hour)
		got := web.requests()
		if len(got) != 3 || got[1].at.Sub(start) != 5*time.Second || got[2].at.Sub(start) != 65*time.Second || problem(t, s) != "" {
			t.Errorf("%+v, problem %q", got, problem(t, s))
		}
	})
}

func TestGivesUpAndSaysWhy(t *testing.T) {
	running(t, func(t *testing.T, s *Service, web *servers) {
		web.answer("a.example", 503)
		s.Bus.Publish(events.TypeNotification, domain.Notification{ID: "1", CreatedAt: time.Now()})
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(web.requests()) != 3 || !strings.Contains(problem(t, s), "error 503") {
			t.Errorf("%+v, problem %q", web.requests(), problem(t, s))
		}
		// A refusal is an answer: asking again does not help.
		web.answer("a.example", 403)
		s.Bus.Publish(events.TypeNotification, domain.Notification{ID: "2", CreatedAt: time.Now()})
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(web.requests()) != 4 || !strings.Contains(problem(t, s), "does not accept the token") {
			t.Errorf("%+v, problem %q", web.requests(), problem(t, s))
		}
	})
}

// A message that waits for its next try belongs to the settings before.
func TestANewTokenNeverGoesToTheOldServer(t *testing.T) {
	running(t, func(t *testing.T, s *Service, web *servers) {
		web.answer("a.example", 503)
		s.Bus.Publish(events.TypeNotification, domain.Notification{ID: "1", CreatedAt: time.Now()})
		synctest.Wait()
		set(t, s, Input{Server: domain.Ptr("https://b.example"), Token: domain.Ptr("tk_b")})
		time.Sleep(time.Hour)
		synctest.Wait()
		for _, r := range web.requests() {
			if r.host == "a.example" && r.auth != "Bearer tk_a" || r.host == "b.example" && r.auth != "Bearer tk_b" {
				t.Errorf("%s got %q", r.host, r.auth)
			}
		}
		if len(web.requests()) != 1 || problem(t, s) != "" {
			t.Errorf("%+v, problem %q", web.requests(), problem(t, s))
		}
		s.Bus.Publish(events.TypeNotification, domain.Notification{ID: "2", CreatedAt: time.Now()})
		synctest.Wait()
		if got := web.requests(); len(got) != 2 || got[1].host != "b.example" || got[1].auth != "Bearer tk_b" {
			t.Errorf("%+v", got)
		}
	})
}

// The phone does not ring for each hour that the server was away.
func TestOldMessagesAreNotSent(t *testing.T) {
	running(t, func(t *testing.T, s *Service, web *servers) {
		web.answer("a.example", 503)
		for _, id := range []string{"1", "2", "3", "4"} {
			s.Bus.Publish(events.TypeNotification, domain.Notification{ID: id, CreatedAt: time.Now()})
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		// The third was next after 130 seconds.
		if n := len(web.requests()); n != 6 {
			t.Errorf("%d requests for four messages", n)
		}
	})
}

// What a slow answer of the server before says is no problem of the new one.
func TestAProblemOfTheServerBeforeIsNotShown(t *testing.T) {
	running(t, func(t *testing.T, s *Service, web *servers) {
		web.answer("a.example", 403)
		web.slow = time.Second
		s.Bus.Publish(events.TypeNotification, domain.Notification{ID: "1", CreatedAt: time.Now()})
		synctest.Wait()
		set(t, s, Input{Server: domain.Ptr("https://b.example")})
		time.Sleep(time.Minute)
		if len(web.requests()) != 1 || problem(t, s) != "" {
			t.Errorf("%+v, problem %q", web.requests(), problem(t, s))
		}
	})
}

func TestARefusedChangeChangesNothing(t *testing.T) {
	s, web := newService(t)
	for _, in := range []Input{
		{Server: domain.Ptr("https://b.example"), Topic: domain.Ptr("a b")},
		{Server: domain.Ptr("https://b.example"), Token: domain.Ptr("tk b")},
		{Server: domain.Ptr("ftp://b.example"), Token: domain.Ptr("tk_b")},
	} {
		if _, err := s.Set(t.Context(), in); err == nil {
			t.Errorf("%+v was taken", in)
		}
	}
	if _, err := s.Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := web.requests()[0]; got.host != "a.example" || got.auth != "Bearer tk_a" {
		t.Errorf("%+v", got)
	}
}

// A write that fails halfway leaves no token beside a server it is not for.
func TestAChangeThatCannotBeSavedKeepsTokensApart(t *testing.T) {
	s, web := newService(t)
	if _, err := s.Store.DB().Exec(`CREATE TRIGGER full BEFORE UPDATE ON settings WHEN NEW.key = 'ntfy' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(t.Context(), Input{Server: domain.Ptr("https://b.example"), Token: domain.Ptr("tk_b")}); err == nil {
		t.Fatal("saved")
	}
	if _, err := s.Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := web.requests()[0]; got.host != "a.example" || got.auth == "Bearer tk_b" {
		t.Errorf("%+v", got)
	}
}

func TestSettingsThatCannotBeReadAreNotReplaced(t *testing.T) {
	s, _ := newService(t)
	const broken = `{"enabled":`
	if err := s.Store.SetSetting(t.Context(), settingKey, broken); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(t.Context(), Input{Notes: domain.Ptr(false)}); err == nil {
		t.Error("a change of settings that nobody could read")
	}
	if _, err := s.Get(t.Context()); err == nil {
		t.Error("the page shows settings that nobody could read")
	}
	if v, _ := s.Store.Setting(t.Context(), settingKey); v != broken {
		t.Errorf("replaced by %s", v)
	}
	s.handle(t.Context(), noteEvent(""))
	if len(s.queue) != 0 {
		t.Error("a message with settings from nowhere")
	}
}

// Which news go out, by what the user chose.
func TestOnlyWhatTheUserWants(t *testing.T) {
	for _, c := range []struct {
		name string
		in   Input
		ev   events.Event
		used bool // an app is in use
		want int
	}{
		{"a note", Input{}, noteEvent("loud"), false, 1},
		{"turned off", Input{Enabled: domain.Ptr(false)}, noteEvent("loud"), false, 0},
		{"no notes", Input{Notes: domain.Ptr(false)}, noteEvent("loud"), false, 0},
		{"other news are off", Input{Approvals: domain.Ptr(false), Answers: domain.Ptr(false), Errors: domain.Ptr(false)}, noteEvent("loud"), false, 1},
		{"no approvals", Input{Approvals: domain.Ptr(false)}, event(events.TypeApprovalRequest, domain.ApprovalRequest{ID: "a", State: domain.ApprovalPending, CreatedAt: time.Now()}), false, 0},
		{"a muted bot", Input{}, noteEvent("quiet"), false, 0},
		{"an app is in use", Input{}, noteEvent("loud"), true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, web := newService(t)
			s.AppOnline = func(context.Context) bool { return c.used }
			set(t, s, c.in)
			s.handle(t.Context(), c.ev)
			if len(s.queue) != c.want {
				t.Errorf("%d messages", len(s.queue))
			}
			// The user sees the test in each case.
			if _, err := s.Test(t.Context()); err != nil || len(web.requests()) != 1 {
				t.Errorf("the test: %v %v", web.requests(), err)
			}
		})
	}
}

func TestAFullQueueDoesNotStopTheEvents(t *testing.T) {
	s, _ := newService(t)
	for range maxQueue + 5 {
		s.handle(t.Context(), noteEvent("loud"))
	}
	if len(s.queue) != maxQueue {
		t.Errorf("%d wait", len(s.queue))
	}
}

func TestATokenThatCannotBeOpenedIsNotLeftOut(t *testing.T) {
	s, web := newService(t)
	sealed := string(domain.MustJSON([]byte("sealed by another key")))
	if err := s.Store.SetSetting(t.Context(), tokenKey, sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Test(t.Context()); err == nil || !strings.Contains(err.Error(), "Enter it again") || len(web.requests()) != 0 {
		t.Errorf("%v %v", err, web.requests())
	}
}
