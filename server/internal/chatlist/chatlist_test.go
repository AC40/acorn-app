package chatlist

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

func newService(t *testing.T, chats ...string) (*Service, *store.Store, *events.Bus) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := domain.Now()
	for _, id := range chats {
		if id == "group" {
			err = st.CreateGroup(ctx, domain.Group{ID: id, Name: id, ThreadID: "t-" + id, CreatedAt: now, UpdatedAt: now})
		} else {
			err = st.CreateBot(ctx, domain.Bot{ID: id, Handle: id, Name: id, ThreadID: "t-" + id, CreatedAt: now, UpdatedAt: now})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	bus := events.NewBus(64)
	return New(st, bus, nil), st, bus
}

func in(section string) domain.Optional[string] {
	return domain.Optional[string]{Set: true, Value: section}
}

func names(l domain.ChatList) string {
	var out []string
	for _, s := range l.Sections {
		out = append(out, s.Name)
	}
	return strings.Join(out, " ")
}

func TestPlacesOfChats(t *testing.T) {
	s, _, bus := newService(t, "ada", "ben", "group")
	ctx := context.Background()
	must := func(l domain.ChatList, err error) domain.ChatList {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := must(s.Get(ctx))
	if l.Pins == nil || l.Sections == nil || l.Chats == nil { // clients read lists, not null
		t.Errorf("an empty list: %+v", l)
	}
	must(s.SetChat(ctx, "group", domain.ChatPlaceInput{Hidden: new(true), Muted: new(true)}))
	// A pinned chat is always in sight.
	l = must(s.SetChat(ctx, "group", domain.ChatPlaceInput{Pinned: new(true)}))
	if !slices.Equal(l.Pins, []string{"group"}) || l.Chats["group"] != (domain.ChatPlace{Muted: true}) {
		t.Errorf("pinned: %+v", l)
	}
	l = must(s.SetPins(ctx, []string{"ada", "ghost", "ada", "group"}))
	if !slices.Equal(l.Pins, []string{"ada", "group"}) {
		t.Errorf("pins %v", l.Pins)
	}
	l = must(s.AddSection(ctx, domain.ChatSectionInput{Name: new(" Work "), ChatIDs: []string{"ada", "ghost"}}))
	work := l.Sections[0].ID
	if l.Sections[0].Name != "Work" || !slices.Equal(l.Pins, []string{"group"}) || !maps.Equal(l.Chats, map[string]domain.ChatPlace{"ada": {SectionID: work}, "group": {Muted: true}}) {
		t.Errorf("with a section: %+v", l)
	}
	// Moving a pinned chat into a section takes it from the pins.
	l = must(s.SetChat(ctx, "group", domain.ChatPlaceInput{SectionID: in(work)}))
	if len(l.Pins) != 0 || l.Chats["group"].SectionID != work {
		t.Errorf("moved: %+v", l)
	}
	// The section goes, its chats do not.
	l = must(s.DeleteSection(ctx, work))
	if len(l.Sections) != 0 || !maps.Equal(l.Chats, map[string]domain.ChatPlace{"group": {Muted: true}}) {
		t.Errorf("without the section: %+v", l)
	}

	before := bus.Seq()
	for what, err := range map[string]error{
		"no such chat":    second(s.SetChat(ctx, "ghost", domain.ChatPlaceInput{Muted: new(true)})),
		"section is gone": second(s.SetChat(ctx, "ben", domain.ChatPlaceInput{SectionID: in(work)})),
		"delete twice":    second(s.DeleteSection(ctx, work)),
		"rename no one":   second(s.UpdateSection(ctx, work, domain.ChatSectionInput{Name: new("x")})),
		"no name":         second(s.AddSection(ctx, domain.ChatSectionInput{Name: new("  ")})),
		"a long name":     second(s.AddSection(ctx, domain.ChatSectionInput{Name: new(strings.Repeat("ä", MaxSectionName+1))})),
	} {
		if !errors.Is(err, ErrInvalid) && !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if bus.Seq() != before {
		t.Error("told the devices about changes that did not happen")
	}
}

func second(_ domain.ChatList, err error) error { return err }

func TestOrderOfSections(t *testing.T) {
	s, _, _ := newService(t)
	ctx := context.Background()
	id := map[string]string{}
	for _, n := range []string{"a", "b", "c"} {
		l, err := s.AddSection(ctx, domain.ChatSectionInput{Name: &n})
		if err != nil {
			t.Fatal(err)
		}
		id[n] = l.Sections[len(l.Sections)-1].ID
	}
	for _, c := range []struct {
		move string
		to   int
		want string
	}{{"a", 2, "b c a"}, {"a", 0, "a b c"}, {"b", 99, "a c b"}, {"b", -5, "b a c"}} {
		if l, err := s.UpdateSection(ctx, id[c.move], domain.ChatSectionInput{Index: &c.to}); err != nil || names(l) != c.want {
			t.Errorf("%s to %d: %q %v", c.move, c.to, names(l), err)
		}
	}
	l, err := s.UpdateSection(ctx, id["c"], domain.ChatSectionInput{Folded: new(true)})
	if err != nil || names(l) != "b a c" || !l.Sections[2].Folded {
		t.Errorf("folded: %+v %v", l, err)
	}
	for range MaxSections - 3 {
		if _, err := s.AddSection(ctx, domain.ChatSectionInput{Name: new("x"), Index: new(0)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddSection(ctx, domain.ChatSectionInput{Name: new("x")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("one more than the most: %v", err)
	}
}

// A deleted bot is out of sight, but a restore puts it where it was, also
// when the pins were sorted in between.
func TestDeletedChatKeepsItsPlace(t *testing.T) {
	s, st, _ := newService(t, "ada", "ben")
	ctx := context.Background()
	if _, err := s.SetPins(ctx, []string{"ada", "ben"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetChat(ctx, "ada", domain.ChatPlaceInput{Muted: new(true)}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteBot(ctx, "ada", domain.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Get(ctx); !slices.Equal(l.Pins, []string{"ben"}) || len(l.Chats) != 0 {
		t.Errorf("deleted, but listed: %+v", l)
	}
	if _, err := s.SetPins(ctx, []string{"ben"}); err != nil {
		t.Fatal(err)
	}
	if err := st.RestoreBot(ctx, "ada", "ada", domain.Now()); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Get(ctx); !slices.Equal(l.Pins, []string{"ben", "ada"}) || !l.Chats["ada"].Muted {
		t.Errorf("restored: %+v", l)
	}
	// Gone for good: nothing is left of it.
	s.Forget(ctx, "ada")
	if v, _ := st.Setting(ctx, settingKey); strings.Contains(v, "ada") {
		t.Errorf("still saved: %s", v)
	}
}

func TestBrokenListStartsNew(t *testing.T) {
	s, st, _ := newService(t, "ada")
	ctx := context.Background()
	if err := st.SetSetting(ctx, settingKey, `{"pins":`); err != nil {
		t.Fatal(err)
	}
	if l, err := s.SetPins(ctx, []string{"ada"}); err != nil || len(l.Pins) != 1 {
		t.Errorf("got %+v %v", l, err)
	}
}
