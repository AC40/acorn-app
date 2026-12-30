package backup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"acorn/internal/domain"
)

type box interface {
	patch() OffsitePatch
	names() []string
	read(name string) []byte
	write(name string, b []byte)
	setBroken(bool)
}

func (e *env) status(t *testing.T) OffsiteStatus {
	t.Helper()
	st, err := e.OffsiteStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

type sftpBox struct {
	t      *testing.T
	dir    string
	ln     net.Listener
	mu     sync.Mutex
	broken bool
	key    ssh.Signer
	allow  string
}

func hostSigner(t *testing.T) ssh.Signer {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newSFTPBox(t *testing.T) *sftpBox {
	b := &sftpBox{t: t, dir: t.TempDir(), key: hostSigner(t)}
	var err error
	if b.ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.ln.Close() })
	go func() {
		for {
			c, err := b.ln.Accept()
			if err != nil {
				return
			}
			go b.serve(c)
		}
	}()
	return b
}

func (b *sftpBox) serve(c net.Conn) {
	b.mu.Lock()
	broken, key, allow := b.broken, b.key, b.allow
	b.mu.Unlock()
	if broken {
		c.Close()
		return
	}
	conf := &ssh.ServerConfig{
		PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if m.User() == "me" && string(p) == "box password" {
				return nil, nil
			}
			return nil, errors.New("no")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if allow != "" && fingerprint(allow) == ssh.FingerprintSHA256(k) {
				return nil, nil
			}
			return nil, errors.New("no")
		}}
	conf.AddHostKey(key)
	_, chans, reqs, err := ssh.NewServerConn(c, conf)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range reqs {
				_ = r.Reply(r.Type == "subsystem", nil)
			}
		}()
		srv, _ := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(b.dir))
		go func() { _ = srv.Serve(); ch.Close() }()
	}
}

func (b *sftpBox) patch() OffsitePatch {
	port := b.ln.Addr().(*net.TCPAddr).Port
	return OffsitePatch{Kind: domain.Ptr(PlaceSFTP), Host: domain.Ptr("127.0.0.1"), Port: &port, User: domain.Ptr("me"), Folder: domain.Ptr("deep/copies"), Login: domain.Ptr("box password")}
}

func (b *sftpBox) names() []string {
	out := []string{}
	des, _ := os.ReadDir(filepath.Join(b.dir, "deep/copies"))
	for _, de := range des {
		out = append(out, de.Name())
	}
	return out
}

func (b *sftpBox) read(name string) []byte {
	d, _ := os.ReadFile(filepath.Join(b.dir, "deep/copies", name))
	return d
}

func (b *sftpBox) write(name string, d []byte) {
	_ = os.MkdirAll(filepath.Join(b.dir, "deep/copies"), 0o755)
	if err := os.WriteFile(filepath.Join(b.dir, "deep/copies", name), d, 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *sftpBox) setBroken(v bool) { b.mu.Lock(); b.broken = v; b.mu.Unlock() }

func offsiteEnv(t *testing.T, b box) *env {
	t.Helper()
	e := setup(t)
	ctx := context.Background()
	c, err := e.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Every = EveryDay
	if err := e.SetSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	p := b.patch()
	p.Password, p.On, p.Keep = domain.Ptr("a long password"), domain.Ptr(true), domain.Ptr(2)
	if err := e.SetOffsite(ctx, p); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) day() {
	e.now = e.now.Add(24 * time.Hour)
	e.Tick(context.Background())
	e.copyDue(context.Background())
}

func TestOffsiteCopies(t *testing.T) {
	t.Parallel()
	{
		b := newSFTPBox(t)
		ctx := context.Background()
		e := offsiteEnv(t, b)
		if st := e.status(t); st.State != OffsiteWaiting {
			t.Fatalf("before the first: %+v", st)
		}
		if err := e.TestOffsite(ctx, OffsitePatch{}); err != nil {
			t.Fatal(err)
		}
		if n := b.names(); len(n) != 0 {
			t.Fatalf("the test left something: %v", n)
		}
		others := []string{"acorn-20200101-000000.acornbackup", "acorn-0123abcd-20200101-000000.acornbackup", "acorn-notes.acornbackup", "holiday.jpg"}
		for _, n := range others {
			b.write(n, []byte("not yours"))
		}
		for range 4 {
			e.day()
		}
		st := e.status(t)
		if st.State != OffsiteOK || st.LastOK == nil || !st.LastOK.Equal(e.now) || len(e.notes.titles) != 0 {
			t.Fatalf("after four days: %+v, notes %v", st, e.notes.titles)
		}
		own := []string{}
		for _, n := range b.names() {
			if !slices.Contains(others, n) {
				own = append(own, n)
			}
		}
		if len(own) != 2 || len(b.names()) != len(others)+2 {
			t.Fatalf("there: %v", b.names())
		}
		d := b.read(own[1])
		if !Locked(d) {
			t.Fatal("the copy is not locked")
		}
		r, err := Decrypt(bytes.NewReader(d), "a long password")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadManifest(r); err != nil {
			t.Fatal(err)
		}
		cs, err := e.Copies(ctx)
		if err != nil || len(cs) != 4 || cs[0].Name != own[1] || !cs[0].Own || cs[3].Own {
			t.Fatalf("list: %v %+v", err, cs)
		}

		fetched := func(name string) Backup {
			t.Helper()
			if err := e.Fetch(ctx, name); err != nil {
				t.Fatal(err)
			}
			o := e.idle(t)
			if o.Offsite.Fetched == nil || !o.Offsite.Fetched.OK {
				t.Fatalf("fetch: %+v", o.Offsite.Fetched)
			}
			for _, x := range o.Backups {
				if x.ID == o.Offsite.Fetched.BackupID {
					return x
				}
			}
			t.Fatal("it is not in the list")
			return Backup{}
		}
		if x := fetched(cs[0].Name); x.Locked || x.Manifest == nil || x.Kind != KindUploaded {
			t.Fatalf("fetched: %+v", x)
		}
		var other bytes.Buffer
		if err := Encrypt(&other, strings.NewReader("x"), "another password"); err != nil {
			t.Fatal(err)
		}
		b.write(others[1], other.Bytes())
		if x := fetched(others[1]); !x.Locked {
			t.Fatalf("fetched: %+v", x)
		}
		if err := e.Fetch(ctx, "holiday.jpg"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("a file that is no copy: %v", err)
		}
	}
}

func (e *env) idle(t *testing.T) Overview {
	t.Helper()
	e.running.Wait()
	o, err := e.Overview(context.Background())
	if err != nil || o.Job != nil {
		t.Fatalf("job %+v, %v", o.Job, err)
	}
	return o
}

func TestOffsiteFailures(t *testing.T) {
	t.Parallel()
	{
		b := newSFTPBox(t)
		ctx := context.Background()
		e := offsiteEnv(t, b)
		b.setBroken(true)
		e.day()
		st := e.status(t)
		if st.State != OffsiteFailed || st.Message == "" || st.Hint == "" || len(e.notes.titles) != 1 {
			t.Fatalf("after a failure: %+v, notes %v", st, e.notes.titles)
		}
		e.copyDue(ctx)
		if got := e.status(t); !got.LastTry.Equal(*st.LastTry) {
			t.Fatal("it did not wait an hour")
		}
		e.now = e.now.Add(offsiteRetry)
		e.copyDue(ctx)
		if got := e.status(t); !got.LastTry.Equal(e.now) || len(e.notes.titles) != 1 {
			t.Fatalf("no new try, or a second note: %+v %v", got, e.notes.titles)
		}
		for range 4 {
			e.day()
		}
		if len(e.notes.titles) != 2 || !strings.Contains(e.notes.titles[1], "for days") {
			t.Fatalf("after days: %v", e.notes.titles)
		}
		b.setBroken(false)
		e.now = e.now.Add(offsiteRetry)
		e.copyDue(ctx)
		if st := e.status(t); st.State != OffsiteOK || len(b.names()) != 1 {
			t.Fatalf("after the repair: %+v %v", st, b.names())
		}
		b.setBroken(true)
		e.day()
		if len(e.notes.titles) != 3 {
			t.Fatalf("notes: %v", e.notes.titles)
		}
	}
}

func TestOffsiteLateWithoutBackups(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := offsiteEnv(t, newFakeBox())
	c, err := e.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Every = EveryOff
	if err := e.SetSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(offsiteLate + time.Minute)
	e.copyDue(ctx)
	e.copyDue(ctx)
	if st := e.status(t); st.State != OffsiteLate || len(e.notes.titles) != 1 {
		t.Fatalf("%+v %v", st, e.notes.titles)
	}
}

func TestOffsiteSpoiledCopyIsNoCopy(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	p := &fakePlace{files: map[string][]byte{}, spoil: true}
	p.at(e)
	e.day()
	if st := e.status(t); st.State != OffsiteFailed || st.Code != "damaged" || len(p.files) != 0 {
		t.Fatalf("%+v %v", st, p.files)
	}
}

func TestCopiesToS3StopAndTheUserHearsItOnce(t *testing.T) {
	t.Parallel()
	e := offsiteEnv(t, newFakeBox())
	if err := e.Store.SetSetting(t.Context(), offsiteKey, `{"on":true,"kind":"s3","folder":"acorn","keep":5,"port":22,"signIn":"password","endpoint":"https://s3.example.com","bucket":"mine","accessKey":"AK"}`); err != nil {
		t.Fatal(err)
	}
	e.day()
	e.day()
	if st := e.status(t); st.State != OffsiteOff || st.Kind != PlaceSFTP || !slices.Equal(e.notes.titles, []string{"Offsite backups are off"}) {
		t.Fatalf("%+v, notes %v", st, e.notes.titles)
	}
	if err := e.SetOffsite(t.Context(), OffsitePatch{On: domain.Ptr(true), Host: domain.Ptr("nas.local"), User: domain.Ptr("me"), Login: domain.Ptr("box password")}); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); st.State != OffsiteWaiting || st.Kind != PlaceSFTP {
		t.Fatalf("%+v", st)
	}
}

func TestOffsiteHostKeyAndSignIn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := newSFTPBox(t)
	e := offsiteEnv(t, b)
	code := func(want string) {
		t.Helper()
		var p *Problem
		if err := e.TestOffsite(ctx, OffsitePatch{}); want == "" && err != nil || want != "" && (!errors.As(err, &p) || p.Code != want) {
			t.Fatalf("want %q, got %v", want, err)
		}
	}
	code("")
	first := e.status(t).HostKey
	if first != ssh.FingerprintSHA256(b.key.PublicKey()) {
		t.Fatalf("the key is not shown: %q", first)
	}
	b.mu.Lock()
	b.key = hostSigner(t)
	b.mu.Unlock()
	code("host_key_changed")
	if e.status(t).HostKey != first {
		t.Fatal("a new key was taken by itself")
	}
	if err := e.SetOffsite(ctx, OffsitePatch{ForgetHostKey: true}); err != nil {
		t.Fatal(err)
	}
	code("")
	if err := e.SetOffsite(ctx, OffsitePatch{Login: domain.Ptr("wrong")}); err != nil {
		t.Fatal(err)
	}
	code("sign_in_failed")

	if err := e.SetOffsite(ctx, OffsitePatch{SignIn: domain.Ptr(SignInKey)}); err != nil {
		t.Fatal(err)
	}
	code("sign_in_failed")
	b.mu.Lock()
	b.allow = e.status(t).PublicKey
	b.mu.Unlock()
	code("")
}

func TestOffsiteKeepsItsSecrets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := newSFTPBox(t)
	e := offsiteEnv(t, b)
	if err := e.SetOffsite(ctx, OffsitePatch{SignIn: domain.Ptr(SignInKey)}); err != nil {
		t.Fatal(err)
	}
	st := e.status(t)
	if !st.HasLogin || !st.HasPassword || st.PublicKey == "" {
		t.Fatalf("%+v", st)
	}
	shown, _ := json.Marshal(st)
	var stored strings.Builder
	rows, err := e.Store.DB().Query(`SELECT value FROM settings`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		stored.WriteString(v + "\n")
	}
	for _, secret := range []string{"box password", "a long password", "PRIVATE KEY"} {
		if strings.Contains(string(shown), secret) || strings.Contains(stored.String(), secret) {
			t.Errorf("%q is readable", secret)
		}
	}
	if err := e.SetOffsite(ctx, OffsitePatch{On: domain.Ptr(false), SignIn: domain.Ptr(SignInPassword), Host: domain.Ptr("evil.example")}); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); st.HasLogin || st.HostKey != "" {
		t.Fatalf("the sign-in moved along: %+v", st)
	}
	for _, bad := range []OffsitePatch{{Host: domain.Ptr("a@b")}, {Folder: domain.Ptr("../x")}, {Keep: domain.Ptr(0)}, {Password: domain.Ptr("short")},
		{On: domain.Ptr(true)}, {Kind: domain.Ptr(PlaceKind("floppy"))}, {Kind: domain.Ptr(PlaceKind("s3")), On: domain.Ptr(true)}} {
		var p *Problem
		if err := e.SetOffsite(ctx, bad); !errors.As(err, &p) {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestOffsiteStaysAwayFromCloudKeys(t *testing.T) {
	t.Parallel()
	for _, a := range []string{"169.254.169.254:80", "[fe80::1%25lo]:80", "0.0.0.0:80", "[fd00:ec2::254]:80"} {
		var p *Problem
		if _, err := offsiteDialer().Dial("tcp", a); !errors.As(err, &p) {
			t.Errorf("%s was not refused: %v", a, err)
		}
	}
}

func TestCopiesOfTheScriptAreInTheList(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile("testdata/offsite-backup-script")
	if _, held := os.Stat("../../eval/month/sets/held.packed"); errors.Is(err, fs.ErrNotExist) && errors.Is(held, fs.ErrNotExist) {
		t.Skip("the public copy has no tools/offsite-backup.sh")
	}
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^name="(.*)\$\(date -u \+(.*)\)(.*)"$`).FindSubmatch(script)
	if m == nil {
		t.Fatal("the script names its copies in another way")
	}
	date := strings.NewReplacer("%Y", "2026", "%m", "05", "%d", "04", "%H", "12", "%M", "30", "%S", "59").Replace(string(m[2]))
	c, ok := parseCopy(string(m[1])+date+string(m[3]), "0a1b2c3d", 1)
	if !ok || c.Own || !c.CreatedAt.Equal(time.Date(2026, 5, 4, 12, 30, 59, 0, time.UTC)) {
		t.Errorf("%+v %v", c, ok)
	}
}
