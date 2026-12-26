package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
)

func seqsOf(items []domain.Item) []int64 {
	out := []int64{}
	for _, it := range items {
		out = append(out, it.Seq)
	}
	return out
}

func TestSequenceHasNoGapsUnderConcurrency(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	b := newBot(t, s, "ada")
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindUserMessage, Status: domain.ItemDone, Author: domain.Author{Type: domain.AuthorUser}}
			if err := s.CreateItem(ctx, &it); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	items, more, err := s.ListItems(ctx, b.ThreadID, 0, 0, 50)
	if err != nil || more || len(items) != 20 {
		t.Fatalf("%d %v %v", len(items), more, err)
	}
	for i, it := range items {
		if it.Seq != int64(i+1) {
			t.Fatalf("seqs %v", seqsOf(items))
		}
	}
}

func TestItemPages(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	b := newBot(t, s, "ada")
	for range 20 {
		addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "hello", nil, time.Now())
	}
	for _, c := range []struct {
		name          string
		before, after int64
		want          []int64
		more          bool
	}{
		{"newest", 0, 0, []int64{16, 17, 18, 19, 20}, true},
		{"before", 11, 0, []int64{6, 7, 8, 9, 10}, true},
		{"first", 4, 0, []int64{1, 2, 3}, false},
		{"after", 0, 10, []int64{11, 12, 13, 14, 15}, true},
		{"last", 0, 18, []int64{19, 20}, false},
	} {
		items, more, err := s.ListItems(ctx, b.ThreadID, c.before, c.after, 5)
		if err != nil || more != c.more || !slices.Equal(seqsOf(items), c.want) {
			t.Errorf("%s: %v more %v: %v", c.name, seqsOf(items), more, err)
		}
	}
}

// With one kind and with several, the newest come, in the order of the thread.
func TestItemsByKind(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	b := newBot(t, s, "ada")
	for range 3 {
		addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "ask", nil, time.Now())
		addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "answer", nil, time.Now())
	}
	for _, c := range []struct {
		kinds []domain.ItemKind
		want  []int64
	}{
		{[]domain.ItemKind{domain.KindUserMessage}, []int64{1, 3}},
		{[]domain.ItemKind{domain.KindUserMessage, domain.KindAssistantMessage}, []int64{3, 4}},
		{nil, []int64{}},
	} {
		items, err := s.ItemsByKind(ctx, b.ThreadID, c.kinds, 5, 2)
		if err != nil || !slices.Equal(seqsOf(items), c.want) {
			t.Errorf("%v: %v %v", c.kinds, seqsOf(items), err)
		}
	}
}

func TestUnreadCountsOnlyAnswers(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	b := newBot(t, s, "ada")
	for range 10 {
		addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "ask", nil, time.Now())
		addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "answer", nil, time.Now())
	}
	got, err := s.Bot(ctx, b.ID)
	if err != nil || got.UnreadCount != 10 || domain.Deref(got.LastItemPreview) != "answer" {
		t.Fatalf("unread %d preview %q %v", got.UnreadCount, domain.Deref(got.LastItemPreview), err)
	}
	if err := s.MarkRead(ctx, b.ThreadID, 20); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Bot(ctx, b.ID); err != nil || got.UnreadCount != 0 {
		t.Fatalf("unread after read %d %v", got.UnreadCount, err)
	}
}

// A quiet answer (a routine run with nothing to report) is in the thread but
// is neither unread nor the preview. When it becomes a finding, it is both.
func TestQuietAnswer(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	b := newBot(t, s, "ada")
	addItem(t, s, b, domain.KindUserMessage, domain.ItemDone, "hello", nil, time.Now())
	q := addItem(t, s, b, domain.KindAssistantMessage, domain.ItemDone, "all fine, 41%", map[string]any{"quiet": true}, time.Now())
	got, err := s.Bot(ctx, b.ID)
	if err != nil || got.UnreadCount != 0 || domain.Deref(got.LastItemPreview) != "hello" {
		t.Fatalf("unread %d preview %q %v", got.UnreadCount, domain.Deref(got.LastItemPreview), err)
	}
	loud := "disk at 97%"
	q.Data, q.Text = json.RawMessage(`{}`), &loud
	if err := s.SaveItem(ctx, &q); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Bot(ctx, b.ID); err != nil || got.UnreadCount != 1 || domain.Deref(got.LastItemPreview) != loud {
		t.Fatalf("unread %d preview %q %v", got.UnreadCount, domain.Deref(got.LastItemPreview), err)
	}
}

func TestItemByClientUsesItsIndex(t *testing.T) {
	steps, err := list(context.Background(), openTest(t).db, func(row scanner) (step string, err error) {
		var id, parent, x int
		err = row.Scan(&id, &parent, &x, &step)
		return step, err
	}, "EXPLAIN QUERY PLAN "+itemByClientSQL, "t", "c")
	if err != nil || !strings.Contains(strings.Join(steps, " "), "items_client") {
		t.Fatalf("%q %v", steps, err)
	}
}
