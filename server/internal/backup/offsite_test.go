package backup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"acorn/internal/domain"
)

// box is another place with the files in it, however it is reached.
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

// --- SFTP ---

type sftpBox struct {
	t      *testing.T
	dir    string
	ln     net.Listener
	mu     sync.Mutex
	broken bool
	key    ssh.Signer
	allow  string // the authorized_keys line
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

// --- S3 ---

// s3Box is a small S3: it checks that each request is signed for what it is.
type s3Box struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	broken bool
	spoil  bool // hand files out changed
	refuse int  // the status of the answer to the next GET of a file
	once   bool // only to the next one
	cut    bool // break the connection off in the middle of a file
	puts   int  // files that came in
	files  map[string][]byte
	parts  map[string]map[int][]byte
	open   int // uploads in parts that were not ended
}

func newS3Box(t *testing.T) *s3Box {
	b := &s3Box{t: t, files: map[string][]byte{}, parts: map[string]map[int][]byte{}}
	b.srv = httptest.NewServer(b)
	t.Cleanup(b.srv.Close)
	return b
}

func (b *s3Box) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "<Error><Code>"+code+"</Code><Message>No</Message></Error>")
	}
	if b.broken {
		fail(403, "AccessDenied")
		return
	}
	sum := sha256.Sum256(body)
	again := r.Clone(context.Background())
	again.URL.Host = r.Host
	again.Header = http.Header{}
	if v := r.Header.Get("Content-Md5"); v != "" {
		again.Header.Set("Content-Md5", v)
	}
	at, _ := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	signer := newS3(Offsite{AccessKey: "AK", Region: "eu-test-1"}, "secret key")
	signer.now = func() time.Time { return at }
	signer.sign(again, r.URL.RawQuery, body)
	if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) || again.Header.Get("Authorization") != r.Header.Get("Authorization") {
		fail(403, "SignatureDoesNotMatch")
		return
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if bucket != "box" {
		fail(404, "NoSuchBucket")
		return
	}
	q := r.URL.Query()
	id := q.Get("uploadId")
	switch {
	case r.Method == "GET" && key == "":
		// Two in a page, to see the next pages.
		var keys []string
		for k := range b.files {
			if strings.HasPrefix(k, q.Get("prefix")) && k > q.Get("continuation-token") {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		more := len(keys) > 2
		_, _ = io.WriteString(w, `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
		for _, k := range keys[:min(2, len(keys))] {
			_, _ = io.WriteString(w, "<Contents><Key>"+k+"</Key><Size>"+strconv.Itoa(len(b.files[k]))+"</Size></Contents>")
		}
		if more {
			_, _ = io.WriteString(w, "<NextContinuationToken>"+keys[1]+"</NextContinuationToken>")
		}
		_, _ = io.WriteString(w, "<IsTruncated>"+strconv.FormatBool(more)+"</IsTruncated></ListBucketResult>")
	case r.Method == "GET":
		d, ok := b.files[key]
		if !ok {
			fail(404, "NoSuchKey")
			return
		}
		if status := b.refuse; status != 0 {
			if b.once {
				b.refuse = 0
			}
			fail(status, map[int]string{403: "AccessDenied", 503: "SlowDown"}[status])
			return
		}
		if b.cut {
			w.Header().Set("Content-Length", strconv.Itoa(len(d)))
			_, _ = w.Write(d[:len(d)/2])
			panic(http.ErrAbortHandler)
		}
		if b.spoil {
			d = append(bytes.Clone(d[:len(d)-1]), d[len(d)-1]^1)
		}
		_, _ = w.Write(d)
	case r.Method == "POST" && q.Has("uploads"):
		b.open++
		id = "up" + strconv.Itoa(len(b.parts))
		b.parts[id] = map[int][]byte{}
		_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>"+id+"</UploadId></InitiateMultipartUploadResult>")
	case r.Method == "PUT" && id != "":
		n, _ := strconv.Atoi(q.Get("partNumber"))
		b.parts[id][n] = body
		w.Header().Set("ETag", `"e`+strconv.Itoa(n)+`"`)
	case r.Method == "POST" && id != "":
		var done struct {
			Part []struct {
				PartNumber int
				ETag       string
			}
		}
		if err := xml.Unmarshal(body, &done); err != nil {
			b.t.Error(err)
		}
		var all []byte
		for _, p := range done.Part {
			if p.ETag != `"e`+strconv.Itoa(p.PartNumber)+`"` {
				b.t.Errorf("part %+v", p)
			}
			all = append(all, b.parts[id][p.PartNumber]...)
		}
		b.files[key] = all
		b.open--
	case r.Method == "DELETE" && id != "":
		b.open--
	case r.Method == "PUT":
		b.puts++
		b.files[key] = body
	case r.Method == "DELETE":
		delete(b.files, key)
		w.WriteHeader(204)
	}
}

func (b *s3Box) patch() OffsitePatch {
	return OffsitePatch{Kind: domain.Ptr(PlaceS3), Endpoint: domain.Ptr(b.srv.URL), Region: domain.Ptr("eu-test-1"), Bucket: domain.Ptr("box"),
		Folder: domain.Ptr("/my copies/"), AccessKey: domain.Ptr("AK"), Login: domain.Ptr("secret key")}
}

func (b *s3Box) names() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []string{}
	for k := range b.files {
		out = append(out, strings.TrimPrefix(k, "my copies/"))
	}
	slices.Sort(out)
	return out
}

func (b *s3Box) read(name string) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.files["my copies/"+name]
}

func (b *s3Box) write(name string, d []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files["my copies/"+name] = d
}
func (b *s3Box) setBroken(v bool) { b.mu.Lock(); b.broken = v; b.mu.Unlock() }

// --- tests ---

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

// day lets a day pass, with its automatic backup and the copy.
func (e *env) day() {
	e.now = e.now.Add(24 * time.Hour)
	e.Tick(context.Background())
	e.copyDue(context.Background())
}

func eachBox(t *testing.T, f func(t *testing.T, b box)) {
	t.Run("sftp", func(t *testing.T) { f(t, newSFTPBox(t)) })
	t.Run("s3", func(t *testing.T) { f(t, newS3Box(t)) })
}

func TestOffsiteCopies(t *testing.T) {
	t.Parallel()
	eachBox(t, func(t *testing.T, b box) {
		ctx := context.Background()
		e := offsiteEnv(t, b)
		if st := e.status(t); st.State != OffsiteWaiting {
			t.Fatalf("before the first: %+v", st)
		}
		if err := e.TestOffsite(ctx); err != nil {
			t.Fatal(err)
		}
		if n := b.names(); len(n) != 0 {
			t.Fatalf("the test left something: %v", n)
		}
		// Files of others, also ones that look nearly the same.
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

		// Back from there.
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
		// The copy of a server with another password stays locked.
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
	})
}

// idle waits until no job runs.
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
	eachBox(t, func(t *testing.T, b box) {
		ctx := context.Background()
		e := offsiteEnv(t, b)
		b.setBroken(true)
		e.day()
		st := e.status(t)
		if st.State != OffsiteFailed || st.Message == "" || st.Hint == "" || len(e.notes.titles) != 1 {
			t.Fatalf("after a failure: %+v, notes %v", st, e.notes.titles)
		}
		e.copyDue(ctx) // not yet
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
		// A new row of failures is news again.
		b.setBroken(true)
		e.day()
		if len(e.notes.titles) != 3 {
			t.Fatalf("notes: %v", e.notes.titles)
		}
	})
}

func TestOffsiteLateWithoutBackups(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := offsiteEnv(t, newS3Box(t))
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
	b := newS3Box(t)
	e := offsiteEnv(t, b)
	b.spoil = true
	e.day()
	if st := e.status(t); st.State != OffsiteFailed || st.Code != "damaged" || len(b.names()) != 0 {
		t.Fatalf("%+v %v", st, b.names())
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
		if err := e.TestOffsite(ctx); want == "" && err != nil || want != "" && (!errors.As(err, &p) || p.Code != want) {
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

	// With the key that Acorn makes.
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
	// Another server does not get the password of the first.
	if err := e.SetOffsite(ctx, OffsitePatch{On: domain.Ptr(false), SignIn: domain.Ptr(SignInPassword), Host: domain.Ptr("evil.example")}); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); st.HasLogin || st.HostKey != "" {
		t.Fatalf("the sign-in moved along: %+v", st)
	}
	for _, bad := range []OffsitePatch{{Host: domain.Ptr("a@b")}, {Folder: domain.Ptr("../x")}, {Keep: domain.Ptr(0)}, {Password: domain.Ptr("short")},
		{Endpoint: domain.Ptr("ftp://x")}, {On: domain.Ptr(true)}, {Kind: domain.Ptr(PlaceKind("floppy"))}} {
		var p *Problem
		if err := e.SetOffsite(ctx, bad); !errors.As(err, &p) {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestOffsiteStaysAwayFromCloudKeys(t *testing.T) {
	t.Parallel()
	for _, a := range []string{"169.254.169.254:80", "[fe80::1%25lo]:80", "0.0.0.0:80", "[fd00:ec2::254]:80"} {
		var p *Problem // any other error only says that this machine has no way there
		if _, err := offsiteDialer().Dial("tcp", a); !errors.As(err, &p) {
			t.Errorf("%s was not refused: %v", a, err)
		}
	}
}

func TestS3Parts(t *testing.T) {
	t.Parallel()
	b := newS3Box(t)
	p := newS3(Offsite{Endpoint: b.srv.URL, Region: "eu-test-1", Bucket: "box", AccessKey: "AK"}, "secret key")
	p.part = 1000
	for _, n := range []int{0, 999, 1000, 1001, 3000, 3500} {
		in := bytes.Repeat([]byte("0123456789"), 400)[:n]
		if err := p.Put(context.Background(), "f", bytes.NewReader(in)); err != nil {
			t.Fatal(n, err)
		}
		if !bytes.Equal(b.files["f"], in) {
			t.Errorf("%d bytes came as %d", n, len(b.files["f"]))
		}
	}
	// A fault that passes is tried again, also when the file is fetched.
	p.pause, b.refuse, b.once = 0, 503, true
	r, err := p.Get(context.Background(), "f")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || len(got) != 3500 {
		t.Errorf("read %d bytes, %v", len(got), err)
	}
	r.Close()
	// What breaks off leaves no parts behind.
	broken := io.MultiReader(bytes.NewReader(make([]byte, 2500)), iotestErr{})
	if err := p.Put(context.Background(), "g", broken); err == nil || b.open != 0 || b.files["g"] != nil {
		t.Errorf("broken off: %v, %d open", err, b.open)
	}
}

type iotestErr struct{}

func (iotestErr) Read([]byte) (int, error) { return 0, errors.New("the disk is gone") }

// The example "GET Object" of the AWS documentation for Signature Version 4.
func TestS3Signature(t *testing.T) {
	p := newS3(Offsite{AccessKey: "AKIA" + "IOSFODNN7EXAMPLE", Region: "us-east-1"}, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	p.now = func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) }
	req, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	p.sign(req, "", nil)
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41") {
		t.Fatal(got)
	}
}
