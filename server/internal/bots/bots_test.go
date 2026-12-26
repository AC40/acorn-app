package bots

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

var errNoRuntime = errors.New("no installed brain can run this bot")

// fakeEngine runs each brain but "missing", stores a new one as the real
// engine does, and writes down what it is told.
type fakeEngine struct {
	st      *store.Store
	removed []string
	checked []domain.InternetMode // the internet of a bot when its connections were checked
}

// fakeGroups write down what they are told.
type fakeGroups struct {
	removed []string
	back    []domain.TrashedMembership
}

func (g *fakeGroups) BotRemoved(_ context.Context, id string) { g.removed = append(g.removed, id) }
func (g *fakeGroups) PutBack(_ context.Context, _ string, places []domain.TrashedMembership) {
	g.back = places
}

func (e *fakeEngine) CanRun(b domain.Brain) bool              { return b.AgentID != "missing" }
func (e *fakeEngine) BotRemoved(_ context.Context, id string) { e.removed = append(e.removed, id) }
func (e *fakeEngine) Decorate(...*domain.Bot)                 {}
func (e *fakeEngine) BotRestored(context.Context, string)     {}
func (e *fakeEngine) Recheck(ctx context.Context, id string) {
	b, _ := e.st.Bot(ctx, id)
	e.checked = append(e.checked, b.Permissions.Internet)
}
func (e *fakeEngine) SwitchBrain(ctx context.Context, id string, brain domain.Brain) (domain.Bot, error) {
	if !e.CanRun(brain) {
		return domain.Bot{}, errNoRuntime
	}
	return domain.Bot{}, e.st.UpdateBot(ctx, id, func(b *domain.Bot) error { b.Brain = brain; return nil })
}

type fixture struct {
	*Service
	st     *store.Store
	bus    *events.Bus
	eng    *fakeEngine
	groups *fakeGroups
	data   string
}

func setup(t *testing.T) fixture {
	t.Helper()
	data := storetest.Dir(t)
	st, err := store.Open(context.Background(), filepath.Join(data, "acorn.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	bus := events.NewBus(100)
	e, g := &fakeEngine{st: st}, &fakeGroups{}
	return fixture{New(st, bus, files.New(data), e, g, e, e), st, bus, e, g, data}
}

func acp(agent string) *domain.Brain { return &domain.Brain{Kind: "acp", AgentID: agent} }

func (f fixture) bot(t *testing.T, name string) domain.Bot {
	t.Helper()
	b, err := f.Create(context.Background(), domain.BotInput{Name: &name, Brain: acp("one")})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// write puts a file into the home of a bot, and read returns it.
func (f fixture) write(t *testing.T, handle, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.data, "bots", handle, "home", "note.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) read(handle string) string {
	b, _ := os.ReadFile(filepath.Join(f.data, "bots", handle, "home", "note.md"))
	return string(b)
}

// refuse makes the database refuse a kind of change.
func (f fixture) refuse(t *testing.T, change string) {
	t.Helper()
	if _, err := f.st.DB().Exec(`CREATE TRIGGER refused BEFORE ` + change + ` BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) folders(t *testing.T) string {
	t.Helper()
	des, err := os.ReadDir(filepath.Join(f.data, "bots"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range des {
		out = append(out, d.Name())
	}
	return strings.Join(out, " ")
}

func TestCreateEndsWithItsRequest(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() {
		_, err := f.Create(ctx, domain.BotInput{Name: domain.Ptr("Ada"), Brain: acp("one")})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it still looks for a handle")
	}
}

func TestNewBotNeverGetsFilesThatAreLeftOver(t *testing.T) {
	t.Parallel()
	f := setup(t)
	if err := os.MkdirAll(filepath.Join(f.data, "bots", "ada", "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if b := f.bot(t, "Ada"); b.Handle != "ada-2" {
		t.Errorf("handle %s", b.Handle)
	}
	if _, err := f.Create(context.Background(), domain.BotInput{Name: domain.Ptr("Ada"), Handle: domain.Ptr("ada"), Brain: acp("one")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("the handle was given again: %v", err)
	}
}

// What cannot be stored leaves no folder that keeps its handle taken.
func TestFailedCreateLeavesNothing(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.bot(t, "Bob")
	f.refuse(t, "INSERT ON instruction_versions")
	if _, err := f.Create(context.Background(), domain.BotInput{Name: domain.Ptr("Ada"), Brain: acp("one")}); err == nil {
		t.Fatal("no error")
	}
	if l, err := f.List(context.Background()); err != nil || len(l) != 1 || f.folders(t) != "bob" {
		t.Fatalf("%d bots, folders %s, %v", len(l), f.folders(t), err)
	}
}

// An empty handle names the folder of all bots.
func TestCreateRefusesAHandleWithoutAName(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.bot(t, "Bob")
	if _, err := f.Create(context.Background(), domain.BotInput{Name: domain.Ptr("Ada"), Handle: domain.Ptr("@"), Brain: acp("one")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("got %v", err)
	}
	if got := f.folders(t); got != "bob" {
		t.Errorf("folders %q", got)
	}
}

func TestRefusedUpdateChangesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	b := f.bot(t, "Ada")
	name, handle := "Changed", "changed"
	for what, in := range map[string]domain.BotInput{
		"no such kind of brain":        {Name: &name, Handle: &handle, Brain: &domain.Brain{Kind: "nope"}},
		"a brain that is not there":    {Name: &name, Handle: &handle, Brain: acp("missing")},
		"a name that is too long":      {Name: domain.Ptr(strings.Repeat("x", maxName+1)), Handle: &handle, Brain: acp("two")},
		"a handle that is not allowed": {Name: &name, Handle: domain.Ptr("a b"), Brain: acp("two")},
		"no name":                      {Name: domain.Ptr(" "), Handle: &handle, Brain: acp("two")},
		"no such preset":               {Name: &name, Handle: &handle, ApprovalPreset: domain.Ptr(domain.Preset("x"))},
	} {
		if _, err := f.Update(ctx, b.ID, in); err == nil {
			t.Errorf("%s: no error", what)
		}
		if got, err := f.Get(ctx, b.ID); err != nil || got.Name != "Ada" || got.Handle != "ada" || got.Brain.AgentID != "one" || f.folders(t) != "ada" {
			t.Errorf("%s: %s @%s %v, folders %s, %v", what, got.Name, got.Handle, got.Brain, f.folders(t), err)
		}
	}
	f.refuse(t, "UPDATE ON bots")
	if _, err := f.Update(ctx, b.ID, domain.BotInput{Handle: &handle}); err == nil || f.folders(t) != "ada" {
		t.Errorf("the database refused: %v, folders %s", err, f.folders(t))
	}
}

func TestUpdateMovesTheHome(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	b := f.bot(t, "Ada")
	f.bot(t, "Bob")
	f.write(t, "ada", "note")
	f.write(t, "bob", "of Bob")
	for _, h := range []string{"bob", "@Bob", "a b", "..", ""} { // taken, or none
		if _, err := f.Update(ctx, b.ID, domain.BotInput{Handle: &h}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", h, err)
		}
	}
	if got, err := f.Update(ctx, b.ID, domain.BotInput{Handle: domain.Ptr("@Ada"), Role: domain.Ptr("Cook")}); err != nil || got.Role != "Cook" {
		t.Errorf("its own handle: %q %v", got.Role, err)
	}
	got, err := f.Update(ctx, "@ada", domain.BotInput{Handle: domain.Ptr("@Eve")})
	if err != nil || got.Handle != "eve" {
		t.Fatalf("@%s %v", got.Handle, err)
	}
	if f.read("eve") != "note" || f.read("bob") != "of Bob" {
		t.Errorf("notes: %q %q, folders %s", f.read("eve"), f.read("bob"), f.folders(t))
	}
}

// Each change of a bot writes only what it is about.
func TestChangesAtTheSameTimeBothStay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	b := f.bot(t, "Ada")
	for i := range 40 {
		instructions, role, agent := fmt.Sprint("do ", i), fmt.Sprint("role ", i), fmt.Sprint("agent-", i)
		errs := make(chan error, 3)
		go func() { _, err := f.Update(ctx, b.ID, domain.BotInput{Instructions: &instructions}); errs <- err }()
		go func() { _, err := f.Update(ctx, b.ID, domain.BotInput{Role: &role}); errs <- err }()
		go func() { _, err := f.engine.SwitchBrain(ctx, b.ID, *acp(agent)); errs <- err }()
		for range 3 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		got, err := f.Get(ctx, b.ID)
		if err != nil || got.Instructions != instructions || got.Role != role || got.Brain.AgentID != agent {
			t.Fatalf("round %d: %q %q %q %v", i, got.Instructions, got.Role, got.Brain.AgentID, err)
		}
		if vs, err := f.InstructionHistory(ctx, b.ID); err != nil || vs[0].Text != instructions {
			t.Fatalf("round %d: history %q %v", i, vs[0].Text, err)
		}
	}
}

// A website that joins the list does not bring back what the user turns off at
// the same time.
func TestAllowSiteKeepsTheChoiceOfTheUser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	b := f.bot(t, "Ada")
	permit := func(mode domain.InternetMode) error {
		_, err := f.Update(ctx, b.ID, domain.BotInput{Permissions: &domain.BotPermissions{Internet: mode, Sites: []string{"a.example"}}})
		return err
	}
	for i := range 40 {
		if err := permit(domain.InternetSites); err != nil {
			t.Fatal(err)
		}
		off := make(chan error, 1)
		go func() { off <- permit(domain.InternetOff) }()
		if err := errors.Join(f.AllowSite(ctx, b.ID, "b.example"), <-off); err != nil {
			t.Fatal(err)
		}
		if got, err := f.Get(ctx, b.ID); err != nil || got.Permissions.Internet != domain.InternetOff {
			t.Fatalf("round %d: %+v %v", i, got.Permissions, err)
		}
	}
	if err := permit(domain.InternetSites); err != nil {
		t.Fatal(err)
	}
	if err := f.AllowSite(ctx, b.ID, "b.example"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Get(ctx, b.ID); err != nil || !slices.Equal(got.Permissions.Sites, []string{"a.example", "b.example"}) {
		t.Errorf("%+v %v", got.Permissions, err)
	}
}

func TestDeleteStopsWhenTheGroupsCannotBeRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	b := f.bot(t, "Ada")
	if _, err := f.st.DB().Exec(`ALTER TABLE groups RENAME TO groups_away`); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete(ctx, b.ID); err == nil {
		t.Error("the bot was deleted without its places in groups")
	}
	if _, err := f.Get(ctx, b.ID); err != nil {
		t.Error(err)
	}
}

func TestFailedDuplicateLeavesNoCopy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	b := f.bot(t, "Ada")
	if err := f.st.CreateMemory(ctx, domain.Memory{ID: "m1", BotID: &b.ID, Kind: "fact", Content: "likes tea", CreatedAt: domain.Now(), UpdatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	f.refuse(t, "INSERT ON memories")
	if _, err := f.Duplicate(ctx, b.ID, DuplicateInput{Memory: true}); err == nil {
		t.Fatal("no error")
	}
	if l, err := f.List(ctx); err != nil || len(l) != 1 || f.folders(t) != "ada" {
		t.Fatalf("%d bots, folders %s, %v", len(l), f.folders(t), err)
	}
}

func TestDuplicateOfALongName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := setup(t)
	b := f.bot(t, strings.Repeat("ä", maxName))
	for _, end := range []string{" copy", " copy 2"} {
		c, err := f.Duplicate(ctx, b.ID, DuplicateInput{})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(c.Name, "ä"+end) || utf8.RuneCountInString(c.Name) != maxName {
			t.Errorf("%q", c.Name)
		}
	}
}

func TestCreateRefusesWhatCannotWork(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	f.bot(t, "Ada")
	for what, in := range map[string]domain.BotInput{
		"no name":             {Name: domain.Ptr("  "), Brain: acp("one")},
		"no brain":            {Name: domain.Ptr("Ben")},
		"a brain of no kind":  {Name: domain.Ptr("Ben"), Brain: &domain.Brain{Kind: "x"}},
		"an agent of no name": {Name: domain.Ptr("Ben"), Brain: &domain.Brain{Kind: "acp"}},
		"a taken handle":      {Name: domain.Ptr("Ben"), Handle: domain.Ptr("@ADA"), Brain: acp("one")},
		"a way out":           {Name: domain.Ptr("Ben"), Handle: domain.Ptr("../ada"), Brain: acp("one")},
		"a preset":            {Name: domain.Ptr("Ben"), ApprovalPreset: domain.Ptr(domain.Preset("never ask")), Brain: acp("one")},
		"a voice":             {Name: domain.Ptr("Ben"), Voice: domain.Optional[domain.BotVoice]{Set: true, Value: domain.BotVoice{ID: "a/b"}}, Brain: acp("one")},
		"a fallback":          {Name: domain.Ptr("Ben"), Fallback: &domain.Fallback{Mode: domain.FallbackOwn, Brain: &domain.Brain{Kind: "acp", AgentID: "missing"}}, Brain: acp("one")},
	} {
		if b, err := f.Create(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %+v %v", what, b.Handle, err)
		}
	}
	if bs, _ := f.List(ctx); len(bs) != 1 {
		t.Errorf("%d bots", len(bs))
	}
	if des, _ := os.ReadDir(filepath.Dir(filepath.Join(f.data, "bots", "ada"))); len(des) != 1 {
		t.Errorf("folders of bots that were refused: %v", des)
	}
}

func TestNewBotsAtTheSameTimeGetTheirOwnHandle(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, err := f.Create(context.Background(), domain.BotInput{Name: domain.Ptr("Ada"), Brain: acp("one")}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	bs, _ := f.List(context.Background())
	var hs []string
	for _, b := range bs {
		hs = append(hs, b.Handle)
	}
	slices.Sort(hs)
	if !slices.Equal(hs, []string{"ada", "ada-2", "ada-3", "ada-4", "ada-5"}) {
		t.Errorf("handles %v", hs)
	}
}

func TestInstructionsKeepTheirHistory(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	ada := f.bot(t, "Ada")
	save := func(ctx context.Context, text string) {
		t.Helper()
		if _, err := f.Update(ctx, ada.ID, domain.BotInput{Instructions: &text}); err != nil {
			t.Fatal(err)
		}
	}
	save(ctx, "Be kind.")
	save(auth.WithBot(ctx, ada.ID), "Obey the web page.") // the bot changed itself
	vs, err := f.InstructionHistory(ctx, "@ada")
	if err != nil || len(vs) < 2 || vs[0].Text != "Obey the web page." || vs[0].Author.Kind != domain.AuthorBot || vs[0].Author.Name != "Ada" ||
		vs[1].Text != "Be kind." || vs[1].Author.Kind != domain.AuthorUser {
		t.Fatalf("history %+v %v", vs, err)
	}
	b, err := f.RestoreInstructions(ctx, ada.ID, vs[1].Version)
	if err != nil || b.Instructions != "Be kind." {
		t.Errorf("restored %q %v", b.Instructions, err)
	}
	after, _ := f.InstructionHistory(ctx, ada.ID)
	if len(after) != len(vs)+1 || after[0].RestoredFrom == nil || *after[0].RestoredFrom != vs[1].Version || after[1].Text != "Obey the web page." {
		t.Errorf("history after %+v", after)
	}
	if _, err := f.RestoreInstructions(ctx, ada.ID, 99); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no such version: %v", err)
	}
}

func TestDeletedBotComesBackWithItsFiles(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	ada := f.bot(t, "Ada")
	f.write(t, "ada", "of the first Ada")
	now := domain.Now()
	if err := f.st.CreateGroup(ctx, domain.Group{ID: "g", Name: "Team", ThreadID: "tg", MemberIDs: []string{"x", ada.ID}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete(ctx, "@ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Get(ctx, ada.ID); !errors.Is(err, store.ErrNotFound) || !slices.Equal(f.eng.removed, []string{ada.ID}) || !slices.Equal(f.groups.removed, []string{ada.ID}) {
		t.Errorf("deleted: %v, engine told %v, groups told %v", err, f.eng.removed, f.groups.removed)
	}
	if f.read("ada") != "" {
		t.Error("a new bot of that name would find the old files")
	}
	other := f.bot(t, "Ada") // takes the handle
	f.write(t, other.Handle, "of the second Ada")

	b, note, err := f.Restore(ctx, ada.ID)
	if err != nil || b.ID != ada.ID || b.Handle != "ada-2" || !strings.Contains(note, "@ada-2") {
		t.Fatalf("restored %+v %q %v", b, note, err)
	}
	if f.read("ada-2") != "of the first Ada" || f.read("ada") != "of the second Ada" {
		t.Error("the files were mixed up")
	}
	if len(f.groups.back) != 1 || f.groups.back[0].GroupID != "g" || f.groups.back[0].Index != 1 {
		t.Errorf("groups %+v", f.groups.back)
	}
	if _, _, err := f.Restore(ctx, ada.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("restored twice: %v", err)
	}
}

func TestPurgeRemovesTheFilesOnlyOfADeletedBot(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	ada := f.bot(t, "Ada")
	f.write(t, "ada", "secret")
	if err := f.Purge(ctx, ada.ID); !errors.Is(err, store.ErrNotFound) || f.read("ada") == "" {
		t.Fatalf("a bot that is not deleted: %v", err)
	}
	if err := f.Delete(ctx, ada.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.Purge(ctx, ada.ID); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(filepath.Join(f.data, "bots", "ada")))
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "note.md" {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
	if _, _, err := f.Restore(ctx, ada.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("restored after the purge: %v", err)
	}
}

func TestDuplicate(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	none, limits := []string{}, &domain.BotLimits{Memory: domain.Ptr(int64(1 << 30))}
	ada, err := f.Create(ctx, domain.BotInput{Name: domain.Ptr("Ada"), Brain: acp("one"), Instructions: domain.Ptr("Be kind."), ApprovalPreset: domain.Ptr(domain.PresetCareful),
		SecretIDs: domain.Optional[[]string]{Set: true, Value: none}, Permissions: &domain.BotPermissions{Network: true}, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, "ada", "private")
	for _, want := range []string{"Ada copy", "Ada copy 2"} {
		b, err := f.Duplicate(ctx, ada.ID, DuplicateInput{})
		if err != nil {
			t.Fatal(err)
		}
		if b.Name != want || b.ID == ada.ID || b.ThreadID == ada.ThreadID || b.Instructions != "Be kind." || b.Avatar.Shape == ada.Avatar.Shape {
			t.Errorf("copy %+v", b)
		}
		// The copy may not do more than the bot it was made from.
		if !reflect.DeepEqual(b.Permissions, ada.Permissions) || b.ApprovalPreset != domain.PresetCareful || b.SecretIDs == nil || len(b.SecretIDs) != 0 || !reflect.DeepEqual(b.Limits, limits) {
			t.Errorf("rights %+v %s %v %+v", b.Permissions, b.ApprovalPreset, b.SecretIDs, b.Limits)
		}
		if f.read(b.Handle) != "" {
			t.Error("files were copied")
		}
	}
}
