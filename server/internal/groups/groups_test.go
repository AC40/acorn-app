package groups

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func TestJoinNames(t *testing.T) {
	t.Parallel()
	a, b, c := "Aleksandra Wiśniewska-Kowalczyk", "Christopher Montgomery-Featherstone III", "Bartholomew Fitzgerald"
	for _, x := range []struct {
		names []string
		want  string
	}{
		{nil, "Group"},
		{[]string{"Ana"}, "Ana"},
		{[]string{"Ana", "Ben", "Cy"}, "Ana, Ben and Cy"},
		{[]string{"Ana", "Ben", "Cy", "Di", "Eve"}, "Ana, Ben, Cy and 2 more"},
		{[]string{a, b, c}, a + " and 2 more"},
		{[]string{strings.Repeat("x", 90), "Ben"}, strings.Repeat("x", 68) + "… and 1 more"},
	} {
		got := joinNames(x.names)
		if len([]rune(got)) > nameMax {
			t.Errorf("%d characters: %q", len([]rune(got)), got)
		}
		if got != x.want {
			t.Errorf("got %q, want %q", got, x.want)
		}
	}
}

// idle is an engine in which no group works.
type idle struct{}

func (idle) GroupStatusOf(string) domain.GroupStatus {
	return domain.GroupStatus{State: domain.StateIdle}
}
func (idle) StopSession(domain.Session)        {}
func (idle) StopGroup(context.Context, string) {}

// setup is a service on an empty store, and a way to add a bot to it.
func setup(t *testing.T) (*Service, func(handle string) domain.Bot) {
	t.Helper()
	st, err := store.Open(context.Background(), storetest.File(t, filepath.Join(t.TempDir(), "a.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, events.NewBus(100), nil, idle{}), func(handle string) domain.Bot {
		t.Helper()
		now := domain.Now()
		b := domain.Bot{ID: domain.NewID(), Handle: handle, Name: strings.ToUpper(handle[:1]) + handle[1:], ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
		if err := st.CreateBot(context.Background(), b); err != nil {
			t.Fatal(err)
		}
		return b
	}
}

func TestGroupCreateValidates(t *testing.T) {
	t.Parallel()
	s, bot := setup(t)
	ctx := context.Background()
	a := bot("ana")
	b := bot("ben")
	if _, err := s.Create(ctx, domain.GroupInput{MemberIDs: []string{a.ID}}); err == nil {
		t.Fatal("a group of one was made")
	}
	if _, err := s.Create(ctx, domain.GroupInput{MemberIDs: []string{a.ID, "nobody"}}); err == nil {
		t.Fatal("an unknown member was taken")
	}
	g, err := s.Create(ctx, domain.GroupInput{MemberIDs: []string{"@ben", a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Ben and Ana" || len(g.MemberIDs) != 2 || g.MemberIDs[0] != b.ID || g.MaxAnswers != 3 {
		t.Fatalf("group %+v", g)
	}
	if _, err := s.Update(ctx, g.ID, domain.GroupInput{MaxAnswers: domain.Ptr(0)}); err == nil {
		t.Fatal("maxAnswers 0 was taken")
	}
}
