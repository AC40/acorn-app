package engine_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
)

// While the server stops, apps can still send. Nothing starts any more, and
// what came in is answered after the next start, once.
func TestMessagesThatComeDuringAStopWaitForTheNextStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := startSrv(t, dir, fakeruntime.Echo, nil, nil)
	const bots = 24
	var all []domain.Bot
	for i := range bots {
		all = append(all, s.bot("bot"+string(rune('a'+i)), domain.BotPermissions{}))
	}
	g, err := s.groups.Create(s.ctx, domain.GroupInput{Name: domain.Ptr("Team"), MemberIDs: []string{all[0].ID, all[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	s.talk(all[0], "hello")
	var senders sync.WaitGroup
	begin := make(chan struct{})
	for _, b := range all {
		senders.Go(func() {
			<-begin
			if _, err := s.eng.SendUserMessage(s.ctx, b.ID, engine.MessageInput{Text: "during the stop"}); err != nil {
				t.Error(err)
			}
		})
	}
	close(begin)
	s.eng.Stop()
	senders.Wait()

	ran := len(s.fake.Runtimes())
	late := s.say(all[0], "after the stop")
	if _, err := s.eng.SendGroupMessage(s.ctx, g.ID, engine.MessageInput{Text: "@bota to the group"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.FreshSession(s.ctx, all[0].ID); !errors.Is(err, engine.ErrStopped) {
		t.Errorf("a fresh session after the stop: %v", err)
	}
	if _, err := s.eng.Compact(s.ctx, all[0].ID); !errors.Is(err, engine.ErrStopped) {
		t.Errorf("a compaction after the stop: %v", err)
	}
	if _, err := s.eng.AskBare(s.ctx, all[0].ID, "system", "prompt", "test"); !errors.Is(err, engine.ErrStopped) {
		t.Errorf("a question after the stop: %v", err)
	}
	s.eng.Stop() // whoever was started late would be waited for here
	if it, err := s.store.Item(s.ctx, late.ID); err != nil || it.Status != domain.ItemQueued {
		t.Errorf("the late message is %q (%v), want it to wait", it.Status, err)
	}
	if n := len(s.fake.Runtimes()); n != ran {
		t.Errorf("%d brains started after the stop", n-ran)
	}
	s.store.Close()

	s = startSrv(t, dir, fakeruntime.Echo, nil, nil)
	defer s.stop()
	answers := func(items []domain.Item, text string) (n int) {
		for _, it := range items {
			if it.Kind == domain.KindAssistantMessage && strings.Contains(domain.Deref(it.Text), text) {
				n++
			}
		}
		return n
	}
	for _, b := range all {
		s.waitFor("the answer of "+b.Name, func() bool { return answers(s.items(b), "during the stop") > 0 && s.idle(b) })
	}
	s.waitFor("the late answer", func() bool { return answers(s.items(all[0]), "after the stop") > 0 && s.idle(all[0]) })
	s.waitFor("the answer in the group", func() bool {
		items, _, err := s.store.ListItems(s.ctx, g.ThreadID, 0, 0, 100)
		return err == nil && answers(items, "to the group") > 0
	})
	for _, b := range all[1:] {
		if n := answers(s.items(b), "during the stop"); n != 1 {
			t.Errorf("%s answered %d times", b.Name, n)
		}
	}
}
