package backup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/domain"
)

type fakePlace struct {
	ctx   context.Context
	files map[string][]byte
	stop  string
	put   chan struct{}
	held  chan struct{}
	fails map[string]error
	spoil bool
	puts  int
}

func (p *fakePlace) at(e *env) {
	e.connect = func(ctx context.Context, _ offsiteTarget) (offsitePlace, string, error) {
		p.ctx = ctx
		return p, "", p.stopped("sign in")
	}
}

func (p *fakePlace) stopped(call string) error {
	if p.stop != call {
		return p.fails[call]
	}
	<-p.ctx.Done()
	return errors.New("the connection is closed")
}

func (p *fakePlace) Put(_ context.Context, name string, r io.Reader) error {
	if p.put != nil {
		close(p.put)
		select {
		case <-p.held:
		case <-p.ctx.Done():
			return errors.New("the connection is closed")
		}
	}
	b, err := io.ReadAll(r)
	if err == nil {
		p.files[name] = b
		p.puts++
	}
	return err
}

func (p *fakePlace) Get(_ context.Context, name string) (io.ReadCloser, error) {
	if err := p.fails["get"]; err != nil {
		return nil, err
	}
	b := p.files[name]
	if p.spoil {
		b = append(bytes.Clone(b[:len(b)-1]), b[len(b)-1]^1)
	}
	return io.NopCloser(io.MultiReader(bytes.NewReader(b[:len(b)/2]), readerFunc(func([]byte) (int, error) {
		if err := p.stopped("read"); err != nil {
			return 0, err
		}
		return 0, io.EOF
	}), bytes.NewReader(b[len(b)/2:]))), nil
}

func (p *fakePlace) List(context.Context) ([]Copy, error) {
	out := []Copy{}
	for n, b := range p.files {
		out = append(out, Copy{Name: n, Size: int64(len(b))})
	}
	return out, p.stopped("list")
}

func (p *fakePlace) Delete(_ context.Context, name string) error { delete(p.files, name); return nil }
func (p *fakePlace) Close() error                                { return nil }

func (p *fakePlace) names() []string { return slices.Sorted(maps.Keys(p.files)) }

func TestOffsiteFaultOnTheWayDeletesNoCopy(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	p := &fakePlace{files: map[string][]byte{}}
	p.at(e)
	e.day()
	first := p.names()
	if len(first) != 1 || e.status(t).State != OffsiteOK {
		t.Fatalf("%v %+v", first, e.status(t))
	}
	copyNow := func() OffsiteStatus {
		t.Helper()
		if err := e.CopyNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		return e.idle(t).Offsite
	}
	for call, c := range map[string]struct {
		err  error
		code string
	}{"read": {errors.New("the connection broke"), "offsite_failed"}, "get": {os.ErrPermission, "not_allowed"}} {
		p.fails = map[string]error{call: c.err}
		if st := copyNow(); st.State != OffsiteFailed || st.Code != c.code || !slices.Equal(p.names(), first) {
			t.Errorf("%s: %+v, there: %v", call, st, p.names())
		}
	}
	p.fails = nil
	if st := copyNow(); st.State != OffsiteOK || p.puts != 1 {
		t.Errorf("%+v; a good copy was sent %d times", st, p.puts)
	}
	p.files[first[0]] = []byte("half a file")
	if st := copyNow(); st.State != OffsiteOK || p.puts != 2 || !Locked(p.files[first[0]]) {
		t.Errorf("%+v; a bad copy was not replaced (%d)", st, p.puts)
	}
}

func TestOffsiteStallEndsTheJob(t *testing.T) {
	t.Parallel()
	for _, stop := range []string{"sign in", "list", "read"} {
		synctest.Test(t, func(t *testing.T) {
			e := offsiteEnv(t, newFakeBox())
			p := &fakePlace{files: map[string][]byte{}}
			p.at(e)
			e.day()
			cs, err := e.Copies(t.Context())
			if err != nil || len(cs) != 1 {
				t.Fatalf("%v %v", cs, err)
			}
			p.stop = stop
			if err := e.Fetch(t.Context(), cs[0].Name); err != nil {
				t.Fatal(err)
			}
			begun := time.Now()
			o := e.idle(t)
			if f := o.Offsite.Fetched; f == nil || f.OK || !strings.Contains(f.Message, "does not answer") {
				t.Errorf("%s: %+v", stop, f)
			}
			if d := time.Since(begun); d < offsiteStall || d > 2*offsiteStall {
				t.Errorf("%s: it ended after %s", stop, d)
			}
		})
	}
}

type fakeBox struct{ box }

func newFakeBox() fakeBox { return fakeBox{} }

func (fakeBox) patch() OffsitePatch {
	return OffsitePatch{Host: domain.Ptr("a.example"), User: domain.Ptr("me"), Folder: domain.Ptr("box"), Login: domain.Ptr("box password")}
}

func heldPlace(e *env) *fakePlace {
	p := &fakePlace{files: map[string][]byte{}, put: make(chan struct{}), held: make(chan struct{})}
	p.at(e)
	return p
}

func TestOffsiteMoveDuringACopy(t *testing.T) {
	t.Parallel()
	for name, move := range map[string]OffsitePatch{
		"server": {Host: domain.Ptr("b.example"), Login: domain.Ptr("other password")},
		"folder": {Folder: domain.Ptr("other")},
	} {
		e := offsiteEnv(t, newFakeBox())
		p := heldPlace(e)
		if _, err := e.Make(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := e.CopyNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		<-p.put
		e.now = e.now.Add(30 * 24 * time.Hour)
		if err := e.SetOffsite(t.Context(), move); err != nil {
			t.Fatal(err)
		}
		if st := e.idle(t).Offsite; st.State != OffsiteWaiting || st.LastOK != nil || len(p.files) != 0 || len(e.notes.titles) != 0 {
			t.Errorf("%s: %+v, notes %v", name, st, e.notes.titles)
		}
	}
}

func TestOffsiteCopyEndsAfterTheMove(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	p := heldPlace(e)
	if _, err := e.Make(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.CopyNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-p.put
	if moved, err := e.changeOffsite(t.Context(), OffsitePatch{Folder: domain.Ptr("other")}); err != nil || !moved {
		t.Fatal(moved, err)
	}
	close(p.held)
	if st := e.idle(t).Offsite; st.State != OffsiteWaiting || st.LastOK != nil || len(p.files) != 1 {
		t.Fatalf("%+v, there: %d", st, len(p.files))
	}
}

func TestOffsiteCopyThatWasCancelled(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		end     func(*env)
		pending bool
	}{
		"by the user":             {func(e *env) { e.Cancel() }, false},
		"by a stop of the server": {func(e *env) { e.stop() }, true},
	} {
		e := offsiteEnv(t, newFakeBox())
		p := heldPlace(e)
		b, err := e.Make(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := e.CopyNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		<-p.put
		c.end(e)
		if st := e.idle(t).Offsite; st.State != OffsiteWaiting {
			t.Errorf("%s: %+v", name, st)
		}
		if st, err := e.offsiteState(t.Context()); err != nil || (st.Pending == b.ID) != c.pending {
			t.Errorf("%s: pending %q, %v", name, st.Pending, err)
		}
	}
}

func TestOffsiteUnreadableSettingsStay(t *testing.T) {
	t.Parallel()
	for _, key := range []string{offsiteKey, offsiteStateKey} {
		e := offsiteEnv(t, newFakeBox())
		p := &fakePlace{files: map[string][]byte{}}
		p.at(e)
		if err := e.Store.SetSetting(t.Context(), key, "{"); err != nil {
			t.Fatal(err)
		}
		if err := e.SetOffsite(t.Context(), OffsitePatch{Keep: domain.Ptr(5)}); err == nil {
			t.Errorf("%s: a change was accepted", key)
		}
		if _, err := e.OffsiteStatus(t.Context()); err == nil {
			t.Errorf("%s: the page shows a state", key)
		}
		if err := e.TestOffsite(t.Context(), OffsitePatch{}); err == nil {
			t.Errorf("%s: it signed in", key)
		}
		e.day()
		if v, err := e.Store.Setting(t.Context(), key); v != "{" || err != nil || len(p.files) != 0 {
			t.Errorf("%s: %q %v, copied %d", key, v, err, len(p.files))
		}
	}
}

func TestOffsiteSecretsThatDoNotOpen(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	if err := e.Store.SetSetting(t.Context(), offsiteSecretKey, `"AAAA"`); err != nil {
		t.Fatal(err)
	}
	o, err := e.Overview(t.Context())
	if st := o.Offsite; err != nil || st.State != OffsiteFailed || st.Hint == "" || st.HasLogin {
		t.Fatalf("%+v %v", o, err)
	}
	if e.day(); len(e.notes.titles) != 1 {
		t.Fatalf("the user heard %v", e.notes.titles)
	}
	if err := e.SetOffsite(t.Context(), OffsitePatch{Keep: domain.Ptr(5)}); err == nil {
		t.Fatal("a change replaced the secrets")
	}
}

func TestOffsiteTestLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	p := &fakePlace{files: map[string][]byte{}, fails: map[string]error{"get": &Problem{Code: "not_allowed", Message: "No."}}}
	p.at(e)
	var got *Problem
	if err := e.TestOffsite(t.Context(), OffsitePatch{}); !errors.As(err, &got) || got.Code != "not_allowed" || len(p.files) != 0 {
		t.Fatalf("%v, there: %v", err, p.files)
	}
}

func TestOffsiteStateOfAnOlderVersion(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	if err := e.Store.SetSetting(t.Context(), offsiteStateKey, `{"id":"0123abcd","since":"2026-05-04T12:00:00Z","lastOk":"0001-01-01T00:00:00Z","lastTry":"2026-05-04T12:00:00Z","Code":"unreachable","Message":"The other place does not answer.","Hint":"Check it.","told":true}`); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); st.State != OffsiteFailed || st.Code != "unreachable" || st.Hint != "Check it." {
		t.Fatalf("%+v", st)
	}
}

func TestTheLastBackupIsOneThatEnded(t *testing.T) {
	t.Parallel()
	e := setup(t)
	last := func() *Outcome {
		t.Helper()
		o, err := e.LastBackup(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	room := e.Disk
	e.Disk = func(dir string) (Disk, error) { e.Cancel(); return room(dir) }
	if _, err := e.Make(t.Context()); !errors.Is(err, context.Canceled) || last() != nil {
		t.Fatalf("%v: %+v", err, last())
	}
	e.Disk = room
	if _, err := e.Make(t.Context()); err != nil || last() == nil || !last().OK {
		t.Fatalf("%v: %+v", err, last())
	}
	e.finish(t.Context(), Outcome{Kind: JobRestore, Message: "The restore was cancelled."})
	if o := last(); o.Kind != JobBackup || !o.OK {
		t.Fatalf("%+v", o)
	}
}

type spoilingPlace struct {
	*fakePlace
	err error
}

func (p spoilingPlace) Get(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("something else")), nil
}

func (p spoilingPlace) Delete(context.Context, string) error { return p.err }

func TestTheLogDoesNotNameTheServerOfTheCopies(t *testing.T) {
	t.Parallel()
	secret := errors.New("box.home.test refused the user kim")
	e := offsiteEnv(t, newFakeBox())
	var log bytes.Buffer
	e.Log = slog.New(slog.NewTextHandler(&log, nil))
	said := func(want string) {
		t.Helper()
		if s := log.String(); strings.Contains(s, "home.test") || !strings.Contains(s, want) {
			t.Errorf("want %q in\n%s", want, s)
		}
		log.Reset()
	}
	p := &fakePlace{files: map[string][]byte{}}
	e.connect = func(context.Context, offsiteTarget) (offsitePlace, string, error) {
		return spoilingPlace{p, secret}, "", nil
	}
	e.day()
	e.idle(t)
	said(`remove a damaged copy" id=`)
	p.fails = map[string]error{"sign in": secret}
	p.at(e)
	if err := e.CopyNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	said("copy to the other place")
	if err := e.Fetch(t.Context(), nameOfCopy("0a1b2c3d", e.now)); err != nil {
		t.Fatal(err)
	}
	e.idle(t)
	said("fetch a copy")
}

func (e *env) storedPlace(t *testing.T) string {
	t.Helper()
	var all []string
	for _, key := range []string{offsiteKey, offsiteStateKey, offsiteSecretKey} {
		v, err := e.Store.Setting(context.Background(), key)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, v)
	}
	return strings.Join(all, "\n")
}

func TestOffsiteTestThatFailsChangesNothing(t *testing.T) {
	t.Parallel()
	for name, patch := range map[string]OffsitePatch{
		"the stored place": {},
		"another server":   {Host: domain.Ptr("b.example"), Login: domain.Ptr("other password")},
		"another user":     {User: domain.Ptr("you"), Login: domain.Ptr("other password")},
		"another folder":   {Folder: domain.Ptr("other")},
		"another password": {Login: domain.Ptr("other password")},
		"a key":            {SignIn: domain.Ptr(SignInKey)},
		"a new host key":   {ForgetHostKey: true},
	} {
		e := offsiteEnv(t, newFakeBox())
		p := &fakePlace{files: map[string][]byte{}}
		for _, known := range []string{"ssh-ed25519 AAAA", ""} {
			if err := e.setOffsiteState(t.Context(), e.status(t).Offsite, func(st *offsiteState) { st.HostKey, st.LastOK, st.LastTry = known, e.now, e.now }); err != nil {
				t.Fatal(err)
			}
			before := e.storedPlace(t)
			for _, step := range []string{"sign in", "get", "list", "cancelled"} {
				ctx, cancel := context.WithCancel(t.Context())
				p.fails = map[string]error{step: os.ErrPermission}
				e.connect = func(context.Context, offsiteTarget) (offsitePlace, string, error) {
					if step == "cancelled" {
						cancel()
					}
					return p, "ssh-ed25519 BBBB", p.fails["sign in"]
				}
				if err := e.TestOffsite(ctx, patch); err == nil {
					t.Errorf("%s, %s: the test passed", name, step)
				}
				cancel()
				if e.storedPlace(t) != before {
					t.Fatalf("%s, %s, host key %q: the stored place changed", name, step, known)
				}
			}
		}
	}
}

func TestOffsiteTestThatPassesKeepsThePlace(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	p := &fakePlace{files: map[string][]byte{}}
	if err := e.setOffsiteState(t.Context(), e.status(t).Offsite, func(st *offsiteState) { st.LastOK = e.now }); err != nil {
		t.Fatal(err)
	}
	var asked offsiteTarget
	e.connect = func(_ context.Context, to offsiteTarget) (offsitePlace, string, error) {
		asked = to
		return p, "ssh-ed25519 BBBB", nil
	}
	if err := e.TestOffsite(t.Context(), OffsitePatch{Host: domain.Ptr("b.example"), Login: domain.Ptr("other password")}); err != nil {
		t.Fatal(err)
	}
	now, err := e.offsiteTarget(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if asked.Host != "b.example" || asked.secrets.Login != "other password" || asked.state.HostKey != "" {
		t.Errorf("tested %+v", asked)
	}
	if now.Offsite != asked.Offsite || now.secrets != asked.secrets || now.state.HostKey != "ssh-ed25519 BBBB" || !now.state.LastOK.IsZero() || !now.On {
		t.Errorf("stored %+v", now)
	}
}

func TestOffsiteTestDoesNotUndoAChangeMadeMeanwhile(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change OffsitePatch
		code   string
	}{
		"another server": {OffsitePatch{Host: domain.Ptr("c.example"), Login: domain.Ptr("third password")}, "conflict"},
		"more copies":    {OffsitePatch{Keep: domain.Ptr(9)}, ""},
	} {
		e := offsiteEnv(t, newFakeBox())
		p := &fakePlace{files: map[string][]byte{}}
		e.connect = func(context.Context, offsiteTarget) (offsitePlace, string, error) {
			return p, "", e.SetOffsite(t.Context(), c.change)
		}
		err := e.TestOffsite(t.Context(), OffsitePatch{Folder: domain.Ptr("other")})
		o := e.status(t).Offsite
		if c.code == "" && (err != nil || o.Folder != "other" || o.Keep != 9) || c.code != "" && (problemCode(err) != c.code || o.Host != "c.example" || o.Folder != "box") {
			t.Errorf("%s: %v, stored %+v", name, err, o)
		}
	}
}
