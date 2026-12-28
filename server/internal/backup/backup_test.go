package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/mailaccounts"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/vault"
)

type fakeBus struct{}

func (fakeBus) Publish(string, any) {}

type notes struct{ titles []string }

func (n *notes) Notify(_ context.Context, bot, title, body string, _ *string) (domain.Notification, error) {
	n.titles = append(n.titles, title)
	return domain.Notification{}, nil
}

type env struct {
	*Service
	notes *notes
	disk  Disk
	now   time.Time
	data  string
}

func setup(t *testing.T) *env {
	t.Helper()
	data := t.TempDir()
	k, err := vault.Load(data)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), storetest.File(t, filepath.Join(data, dbName)), k)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{notes: &notes{}, data: data, now: time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC), disk: grade(100*gb, 50*gb)}
	e.Service = New(Options{Store: st, Bus: fakeBus{}, Notify: e.notes, DataDir: data, Version: "t",
		Disk: func(string) (Disk, error) { return e.disk, nil }, Now: func() time.Time { return e.now }})
	return e
}

func TestTheCopyOfMailStaysOutOfTheBackups(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	for _, dir := range []string{mailaccounts.Folder, "bots"} {
		if err := os.Mkdir(filepath.Join(data, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := contentFolders(data); err != nil || !slices.Equal(got, []string{"bots"}) {
		t.Fatalf("%q %v", got, err)
	}
}

func TestCrypt(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 1, 64 << 10, 64<<10 + 1, 200_000} {
		in := make([]byte, n)
		rand.New(rand.NewSource(1)).Read(in)
		var out bytes.Buffer
		if err := Encrypt(&out, bytes.NewReader(in), "correct horse"); err != nil {
			t.Fatal(err)
		}
		enc := out.Bytes()
		if !Locked(enc) || n > 32 && bytes.Contains(enc, in[:32]) {
			t.Fatal("not encrypted")
		}
		open := func(b []byte, pw string) ([]byte, error) {
			r, err := Decrypt(bytes.NewReader(b), pw)
			if err != nil {
				return nil, err
			}
			return io.ReadAll(r)
		}
		if got, err := open(enc, "correct horse"); err != nil || !bytes.Equal(got, in) {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if _, err := open(enc, "wrong horse"); !errors.Is(err, ErrPassword) {
			t.Fatalf("wrong password: %v", err)
		}
		for _, bad := range [][]byte{enc[:len(enc)-1], append(bytes.Clone(enc[:len(enc)-1]), enc[len(enc)-1]^1)} {
			if _, err := open(bad, "correct horse"); err == nil {
				t.Fatalf("%d bytes: a damaged file was accepted", n)
			}
		}
		if n > 64<<10 {
			if _, err := open(enc[:headerSize+64<<10+16], "correct horse"); err == nil {
				t.Fatal("a file without its end was accepted")
			}
		}
	}
}

func tarOf(t *testing.T, hs []tar.Header, bodies map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	m, _ := json.Marshal(Manifest{Format: 1, Bytes: 10})
	bodies[manifestName] = string(m)
	for _, h := range append([]tar.Header{{Name: manifestName, Typeflag: tar.TypeReg}}, hs...) {
		h.Size, h.Mode = int64(len(bodies[h.Name])), 0o644
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(bodies[h.Name]))
	}
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func TestExtractStaysInside(t *testing.T) {
	t.Parallel()
	for name, hs := range map[string][]tar.Header{
		"dots":     {{Name: "../evil", Typeflag: tar.TypeReg}},
		"absolute": {{Name: "/tmp/evil", Typeflag: tar.TypeReg}},
		"link":     {{Name: "bots/out", Typeflag: tar.TypeSymlink, Linkname: "../../"}, {Name: "bots/out/evil", Typeflag: tar.TypeReg}},
	} {
		outer := t.TempDir()
		dir := filepath.Join(outer, "in")
		_ = os.Mkdir(dir, 0o700)
		b := tarOf(t, hs, map[string]string{"../evil": "x", "/tmp/evil": "x", "bots/out/evil": "x"})
		if err := extract(context.Background(), bytes.NewReader(b), dir, dir, 1<<20, func(int64) {}); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Stat(filepath.Join(outer, "evil")); err == nil {
			t.Errorf("%s: wrote outside", name)
		}
	}
	dir := t.TempDir()
	b := tarOf(t, []tar.Header{{Name: "shared/big", Typeflag: tar.TypeReg}}, map[string]string{"shared/big": strings.Repeat("x", 5000)})
	if err := extract(context.Background(), bytes.NewReader(b), dir, dir, 1000, func(int64) {}); err == nil {
		t.Error("more than the limit was unpacked")
	}
	if _, err := ReadManifest(strings.NewReader("hello")); err == nil {
		t.Error("text is a backup")
	}
}

func TestSchedule(t *testing.T) {
	t.Parallel()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	c := Settings{Every: EveryDay, Time: "03:30"}
	if got := c.slot(now, berlin, false); !got.Equal(time.Date(2026, 5, 5, 1, 30, 0, 0, time.UTC)) {
		t.Errorf("next day: %v", got)
	}
	if got := c.slot(now, berlin, true); !got.Equal(time.Date(2026, 5, 4, 1, 30, 0, 0, time.UTC)) {
		t.Errorf("last day: %v", got)
	}
	c = Settings{Every: EveryWeek, Time: "03:30", Weekday: 0}
	if got := c.slot(now, berlin, false); !got.Equal(time.Date(2026, 5, 10, 1, 30, 0, 0, time.UTC)) {
		t.Errorf("next Sunday: %v", got)
	}
	if got := c.slot(now, berlin, true); !got.Equal(time.Date(2026, 5, 3, 1, 30, 0, 0, time.UTC)) {
		t.Errorf("last Sunday: %v", got)
	}
}

func kinds(t *testing.T, s *Service) string {
	t.Helper()
	bs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range bs {
		out = append(out, string(b.Kind))
	}
	return strings.Join(out, " ")
}

func TestScheduledBackupsAndKeep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := setup(t)
	e.Tick(ctx)
	if k := kinds(t, e.Service); k != "" {
		t.Fatalf("off, but made: %s", k)
	}
	c := DefaultSettings()
	c.Every, c.Time, c.Keep = EveryDay, "03:30", 2
	if err := e.SetSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	e.Tick(ctx)
	if k := kinds(t, e.Service); k != "" {
		t.Fatalf("a new schedule made up for a past time: %s", k)
	}
	if _, err := e.Make(ctx); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		e.now = e.now.Add(24 * time.Hour)
		e.Tick(ctx)
		e.Tick(ctx)
	}
	if k := kinds(t, e.Service); k != "auto auto manual" {
		t.Fatalf("kept: %s", k)
	}
	e.now = e.now.Add(240 * time.Hour)
	e.Tick(ctx)
	e.Tick(ctx)
	bs, _ := e.List()
	if len(bs) != 3 || !bs[0].CreatedAt.Equal(e.now) {
		t.Fatalf("after ten days: %d", len(bs))
	}
	for _, bad := range []Settings{{Every: "x", Time: "03:30", Keep: 1, MaxBytes: gb}, {Every: EveryDay, Time: "25:00", Keep: 1, MaxBytes: gb},
		{Every: EveryDay, Time: "03:30", Keep: 0, MaxBytes: gb}, {Every: EveryDay, Time: "03:30", Keep: 1, MaxBytes: 1}} {
		var p *Problem
		if err := e.SetSettings(ctx, bad); !errors.As(err, &p) {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestLimitAndDisk(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := setup(t)
	c := DefaultSettings()
	c.Every, c.MaxBytes = EveryDay, 100*mb
	if err := e.SetSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, 101*mb)
	rand.New(rand.NewSource(2)).Read(big)
	_ = os.MkdirAll(filepath.Join(e.data, "shared"), 0o755)
	if err := os.WriteFile(filepath.Join(e.data, "shared", "big"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	var p *Problem
	if _, err := e.Make(ctx); !errors.As(err, &p) || p.Code != "backup_limit" {
		t.Fatalf("over the limit: %v", err)
	}
	des, _ := os.ReadDir(e.dir())
	if len(des) != 0 {
		t.Fatalf("something half-made stays: %v", des)
	}
	e.now = e.now.Add(24 * time.Hour)
	e.Tick(ctx)
	if len(e.notes.titles) != 1 || e.notes.titles[0] != "The automatic backup failed" {
		t.Fatalf("told: %v", e.notes.titles)
	}
	c.MaxBytes = 10 * gb
	_ = e.SetSettings(ctx, c)
	e.disk = grade(100*gb, 900*mb)
	if _, err := e.Make(ctx); !errors.As(err, &p) || p.Code != "disk_low" {
		t.Fatalf("full disk: %v", err)
	}
	o, _ := e.Overview(ctx)
	if o.Last == nil || o.Last.OK || o.Job != nil {
		t.Fatalf("last: %+v", o.Last)
	}
}

func TestDiskWarnings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := setup(t)
	level := ""
	for _, step := range []struct {
		free int64
		want int
	}{{50 * gb, 0}, {4 * gb, 1}, {3 * gb, 1}, {800 * mb, 2}, {700 * mb, 2}, {5*gb + 100*mb, 2}, {4 * gb, 2}, {20 * gb, 2}, {4 * gb, 3}} {
		e.disk = grade(100*gb, step.free)
		level = e.watchDisk(ctx, level)
		if len(e.notes.titles) != step.want {
			t.Fatalf("%d MB free: %v", step.free/mb, e.notes.titles)
		}
	}
	if g := grade(2000*gb, 12*gb); g.Level != DiskOK {
		t.Errorf("12 GB free of 2 TB: %s", g.Level)
	}
}

func TestDeleteAndIDs(t *testing.T) {
	t.Parallel()
	e := setup(t)
	b, err := e.Make(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"../acorn.db", "", "..", "a/b", ".hidden"} {
		if err := e.Delete(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if err := e.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if k := kinds(t, e.Service); k != "" {
		t.Fatal(k)
	}
}

func TestUploadRefusesOtherFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := setup(t)
	var p *Problem
	if _, err := e.Upload(ctx, strings.NewReader("not a backup")); !errors.As(err, &p) || p.Code != "not_a_backup" {
		t.Fatalf("text: %v", err)
	}
	b, err := e.Make(ctx)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := e.Path(b.ID)
	raw, _ := os.ReadFile(path)
	if _, err := e.Upload(ctx, bytes.NewReader(raw[:len(raw)-100])); !errors.As(err, &p) || p.Code != "damaged" {
		t.Fatalf("cut off: %v", err)
	}
	if _, err := e.Upload(ctx, bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	if k := kinds(t, e.Service); !strings.Contains(k, "uploaded") {
		t.Fatal(k)
	}
}

func TestSwapSurvivesACrash(t *testing.T) {
	t.Parallel()
	build := func(t *testing.T) (string, *plan) {
		data := t.TempDir()
		p := &plan{Stage: stagePrefix + "1", Old: oldPrefix + "1", Swapping: true, Entries: []string{dbName, "bots", "shared", keyName}, Remove: []string{"extra"}}
		put := func(dir, text string, names ...string) {
			for _, n := range names {
				f := filepath.Join(dir, n)
				if !strings.Contains(n, ".") {
					f = filepath.Join(f, "f")
				}
				_ = os.MkdirAll(filepath.Dir(f), 0o700)
				if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		put(data, "old", dbName, dbName+"-wal", "bots", "extra", keyName)
		put(filepath.Join(data, p.Stage), "new", dbName, "bots", "shared", keyName)
		return data, p
	}
	read := func(data, n string) string {
		f := filepath.Join(data, n)
		if !strings.Contains(n, ".") {
			f = filepath.Join(f, "f")
		}
		b, _ := os.ReadFile(f)
		return string(b)
	}
	check := func(t *testing.T, data, want string) {
		t.Helper()
		got := ""
		for _, n := range []string{dbName, dbName + "-wal", "bots", "shared", keyName, "extra"} {
			got += read(data, n) + ","
		}
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	const after, before = "new,,new,new,new,,", "old,old,old,,old,old,"
	data, p := build(t)
	if err := p.swap(data); err != nil {
		t.Fatal(err)
	}
	check(t, data, after)
	if err := p.swapBack(data); err != nil {
		t.Fatal(err)
	}
	check(t, data, before)

	moves := [][2]string{{dbName + "-wal", "o"}, {dbName, "o"}, {dbName, "n"}, {"bots", "o"}, {"bots", "n"}, {"shared", "n"}, {keyName, "o"}, {keyName, "n"}, {"extra", "o"}}
	for cut := range len(moves) + 1 {
		for _, back := range []bool{false, true} {
			data, p := build(t)
			_ = os.MkdirAll(filepath.Join(data, p.Old), 0o700)
			for _, m := range moves[:cut] {
				from, to := filepath.Join(data, m[0]), filepath.Join(data, p.Old, m[0])
				if m[1] == "n" {
					from, to = filepath.Join(data, p.Stage, m[0]), filepath.Join(data, m[0])
				}
				if err := os.Rename(from, to); err != nil {
					t.Fatal(err)
				}
			}
			if back {
				if err := p.swapBack(data); err != nil {
					t.Fatalf("cut %d, back: %v", cut, err)
				}
				check(t, data, before)
				continue
			}
			if err := p.swap(data); err != nil {
				t.Fatalf("cut %d: %v", cut, err)
			}
			check(t, data, after)
		}
	}
}

func TestBackupNamesWhatItCouldNotRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
	}
	t.Parallel()
	ctx := context.Background()
	e := setup(t)
	putFile(t, "x", e.data, "bots", "ada", "folder", "a.md")
	putFile(t, "x", e.data, "bots", "ada", "file.md")
	for _, n := range []string{"folder", "file.md"} {
		p := filepath.Join(e.data, "bots", "ada", n)
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(p, 0o700)
	}
	if _, err := e.Make(ctx); err != nil {
		t.Fatal(err)
	}
	o, err := e.Overview(ctx)
	if err != nil || o.Last == nil {
		t.Fatalf("%+v %v", o, err)
	}
	if want := []string{"bots/ada/folder", "bots/ada/file.md"}; !o.Last.OK || !slices.Equal(o.Last.Skipped, want) || !strings.HasPrefix(o.Last.Message, "2 files could not be read") {
		t.Errorf("%+v", o.Last)
	}
}

func TestAnOldLockedBackupStillOpens(t *testing.T) {
	t.Parallel()
	old, err := hex.DecodeString("41434f524e424b01000003e8000102030405060708090a0b0c0d0e0f20212223242526" +
		"9e346f05e0878ad385999204672fb97a98417ada8421aaf0747228cde0")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Decrypt(bytes.NewReader(old), "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || string(got) != "an old backup" {
		t.Fatalf("%q %v", got, err)
	}
	if got := hex.EncodeToString(nonceOf([]byte("\x01\x02\x03\x04\x05\x06\x07"), 0x0a0b0c0d, false)); got != "010203040506070a0b0c0d00" {
		t.Errorf("the nonce of a later block: %s", got)
	}
}

func TestABackupHasEachFileItsDatabaseCanName(t *testing.T) {
	t.Parallel()
	e := setup(t)
	step := func(text string, _ float64) {
		if text == "Copying the database" {
			putFile(t, "x", e.data, "uploads", "new", "a.md")
		}
	}
	b, _, err := write(t.Context(), writeOptions{dataDir: e.data, kind: KindManual, now: e.now, disk: e.Disk, step: step})
	if err != nil {
		t.Fatal(err)
	}
	if b.Manifest.Files != 1 {
		t.Errorf("%d files", b.Manifest.Files)
	}
}
