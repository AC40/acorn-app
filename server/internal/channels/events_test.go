package channels

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/mailaccounts"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

// The bus drops a reader that is too slow. What was said in the gap still
// goes out.
func TestNothingIsLostWhenTheEventStreamDrops(t *testing.T) {
	ctx := context.Background()
	sent := make(chan string, 10)
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		result := "{}"
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			result = "[]"
			select {
			case <-r.Context().Done():
			case <-time.After(20 * time.Millisecond):
			}
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			sent <- p.Text
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":`+result+`}`)
	}))
	defer tg.Close()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := domain.Now()
	bot := domain.Bot{ID: "b1", Handle: "pal", Name: "Pal", ThreadID: "t1", CreatedAt: now, UpdatedAt: now}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSecret(ctx, domain.Secret{ID: "s1", Name: "TOKEN", CreatedAt: now, UpdatedAt: now}, "1:x"); err != nil {
		t.Fatal(err)
	}
	r := record{ID: "c1", Kind: domain.SourceTelegram, BotID: bot.ID, Enabled: true,
		Telegram: &tgConfig{TokenSecret: "TOKEN", ChatSwitches: ChatSwitches{SendNotifications: true}, Chats: []linkedChat{{ID: 7}}}}
	if err := st.SetSetting(ctx, settingPrefix+r.ID, string(domain.MustJSON(r))); err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(3 * followBuffer)
	online := make(chan struct{})
	s := New(Deps{Store: st, Bus: bus, Engine: &engine.Engine{}, Approvals: &approvals.Service{}, Files: files.New(t.TempDir()), Mail: &mailaccounts.Service{}, // no message comes in
		Log: slog.New(slog.DiscardHandler), TelegramURL: tg.URL, AppOnline: func(context.Context) bool {
			<-online // the reader stands still here
			return false
		}})
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bus.Publish(events.TypeNotification, domain.Notification{Title: "first"})
	for range followBuffer + 10 {
		bus.Publish(events.TypeItemDelta, nil)
	}
	bus.Publish(events.TypeNotification, domain.Notification{Title: "in the gap"})
	close(online)
	for _, want := range []string{"first", "in the gap"} {
		select {
		case got := <-sent:
			if !strings.Contains(got, want) {
				t.Fatalf("%q, want %q", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%q did not go out", want)
		}
	}
}
