package mailtest

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend"
	"github.com/emersion/go-imap/backend/backendutil"
	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/server"
	"github.com/emersion/go-sasl"

	"acorn/internal/domain"
)

type Server struct {
	Host               string
	IMAPPort, SMTPPort int

	mu      sync.Mutex
	users   map[string]*User
	updates chan backend.Update
	conns   map[net.Conn]bool
	down    bool
	noMove  bool
	full    bool
	logins  atomic.Int32
	smtp    string
	got     []Sent
	refuse  string
	busy    string
	trouble *trouble
	il, sl  net.Listener
	tls     *tls.Config
}

type Sent struct {
	From string
	To   []string
	Raw  []byte
}

type User struct {
	s        *Server
	name     string
	password string
	token    string
	boxes    map[string]*box
	order    []string
}

type box struct {
	u        *User
	name     string
	attr     string
	validity uint32
	next     uint32
	mails    []*memory.Message
	refusal  *imap.StatusResp
	damage   map[uint32]Damage
}

type Damage int

const (
	NoStructure Damage = iota + 1
	NoParts
	Unreadable
)

func New(t testing.TB) *Server {
	s := &Server{Host: "127.0.0.1", users: map[string]*User{}, updates: make(chan backend.Update, 1000), conns: map[net.Conn]bool{}}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	im := server.New(s)
	im.AllowInsecureAuth = true
	im.ErrorLog = quiet{}
	im.EnableAuth("XOAUTH2", func(c server.Conn) sasl.Server { return &bearer{s: s, c: c} })
	go im.Serve(inner)
	if s.il, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if s.sl, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	s.IMAPPort, s.SMTPPort = s.il.Addr().(*net.TCPAddr).Port, s.sl.Addr().(*net.TCPAddr).Port
	go s.accept(s.il, func(c net.Conn) { s.proxy(c, inner.Addr().String()) })
	go s.accept(s.sl, s.serveSMTP)
	t.Cleanup(func() { s.il.Close(); s.sl.Close(); im.Close(); s.Break() })
	return s
}

type TLSPorts struct {
	IMAP, IMAPStart, SMTP, SMTPStart int
	Roots                            *x509.CertPool
}

func (s *Server) TLS(t testing.TB) TLSPorts {
	hs := httptest.NewTLSServer(nil)
	defer hs.Close()
	conf := &tls.Config{Certificates: hs.TLS.Certificates}
	s.mu.Lock()
	s.tls = conf
	s.mu.Unlock()
	listen := func(serve func(net.Listener)) int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go serve(l)
		return l.Addr().(*net.TCPAddr).Port
	}
	im := server.New(struct{ backend.Backend }{s}) // hides Updates: the first server reads them
	im.AllowInsecureAuth, im.ErrorLog, im.TLSConfig = true, quiet{}, conf
	t.Cleanup(func() { im.Close() })
	out := TLSPorts{Roots: x509.NewCertPool()}
	out.Roots.AddCert(hs.Certificate())
	out.IMAP = listen(func(l net.Listener) { _ = im.Serve(tls.NewListener(l, conf)) })
	out.IMAPStart = listen(func(l net.Listener) { _ = im.Serve(l) })
	out.SMTP = listen(func(l net.Listener) { s.accept(tls.NewListener(l, conf), s.serveSMTP) })
	out.SMTPStart = listen(func(l net.Listener) { s.accept(l, s.serveSMTP) })
	return out
}

type quiet struct{}

func (quiet) Printf(string, ...any) {}
func (quiet) Println(...any)        {}

func (s *Server) accept(l net.Listener, f func(net.Conn)) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		down := s.down
		if !down {
			s.conns[c] = true
		}
		s.mu.Unlock()
		if down {
			c.Close()
			continue
		}
		go func() {
			f(c)
			c.Close()
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
		}()
	}
}

func (s *Server) proxy(c net.Conn, addr string) {
	b, err := net.Dial("tcp", addr)
	if err != nil {
		return
	}
	defer b.Close()
	var talk sync.Mutex
	var idles atomic.Bool
	go func() {
		defer b.Close()
		in := bufio.NewReader(c)
		for {
			line, err := in.ReadBytes('\n')
			verb := verbOf(line)
			idles.Store(verb == WhileIdle)
			if verb != WhileIdle {
				talk.Lock()
				s.interrupt(verb, c)
				talk.Unlock()
			}
			if _, werr := b.Write(line); werr != nil || err != nil {
				return
			}
		}
	}()
	r := bufio.NewReader(b)
	for first := true; ; first = false {
		line, err := r.ReadBytes('\n')
		talk.Lock()
		if first && s.interrupt(InsteadOfGreeting, c) {
			line = nil
		}
		s.mu.Lock()
		if s.noMove && bytes.Contains(line, []byte("CAPABILITY")) {
			line = bytes.ReplaceAll(line, []byte(" MOVE"), nil)
		}
		s.mu.Unlock()
		idle := bytes.HasPrefix(line, []byte("+")) && idles.Load()
		_, werr := c.Write(line)
		if first {
			s.interrupt(AfterGreeting, c)
		}
		if idle {
			s.interrupt(WhileIdle, c)
		}
		talk.Unlock()
		if werr != nil || err != nil {
			return
		}
	}
}

func (s *Server) Break() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		c.Close()
	}
}

func (s *Server) Down(v bool) {
	s.mu.Lock()
	s.down = v
	s.mu.Unlock()
	if v {
		s.Break()
	}
}

func (s *Server) NoMove() { s.mu.Lock(); s.noMove = true; s.mu.Unlock() }

func (s *Server) Full(v bool) { s.mu.Lock(); s.full = v; s.mu.Unlock() }

func (s *Server) Busy(text string) { s.mu.Lock(); s.busy = text; s.mu.Unlock() }

func (s *Server) Logins() int { return int(s.logins.Load()) }

const (
	Works          = ""
	LostBeforeDot  = "lost-before-dot"
	LostAfterDot   = "lost-after-dot"
	VanishAfterDot = "vanish-after-dot"
	RejectData     = "reject-data"
	NoSubmission   = "no-submission"
)

func (s *Server) SMTP(mode string) { s.mu.Lock(); s.smtp = mode; s.mu.Unlock() }

func (s *Server) Refuse(addr string) { s.mu.Lock(); s.refuse = addr; s.mu.Unlock() }

func (s *Server) Got() []Sent { s.mu.Lock(); defer s.mu.Unlock(); return slices.Clone(s.got) }

func (s *Server) User(address, password string) *User {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := &User{s: s, name: address, password: password, boxes: map[string]*box{}}
	for _, n := range [][2]string{{"INBOX", ""}, {"Sent", imap.SentAttr}, {"Drafts", imap.DraftsAttr}, {"Trash", imap.TrashAttr}, {"Junk", imap.JunkAttr}} {
		u.make(n[0], n[1])
	}
	s.users[address] = u
	return u
}

func (u *User) make(name, attr string) *box {
	b := &box{u: u, name: name, attr: attr, validity: uint32(len(u.order) + 100), next: 1}
	u.boxes[name] = b
	u.order = append(u.order, name)
	return b
}

func (u *User) SetPassword(p string) {
	u.s.mu.Lock()
	u.password = p
	u.s.mu.Unlock()
	u.s.Break()
}

func (u *User) SetToken(v string) { u.s.mu.Lock(); u.token = v; u.s.mu.Unlock() }

func (u *User) Folder(name, attr string) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	u.make(name, attr)
}

func (u *User) Remove(name string) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	delete(u.boxes, name)
	u.order = slices.DeleteFunc(u.order, func(s string) bool { return s == name })
}

func (u *User) Renumber(name string) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	b := u.boxes[name]
	b.validity += 1000
	for i, m := range b.mails {
		c := *m
		c.Uid = uint32(i + 1)
		b.mails[i] = &c
	}
	b.next = uint32(len(b.mails) + 1)
}

func (u *User) Refuse(folder, code, text string) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	u.boxes[folder].refusal = &imap.StatusResp{Type: imap.StatusRespNo, Code: imap.StatusRespCode(code), Info: text}
}

func (u *User) Damage(folder string, uid uint32, d Damage) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	b := u.boxes[folder]
	if b.damage == nil {
		b.damage = map[uint32]Damage{}
	}
	b.damage[uid] = d
}

func (u *User) Put(folder, raw string, flags ...string) uint32 {
	return u.PutAt(folder, raw, time.Now(), flags...)
}

func (u *User) PutAt(folder, raw string, at time.Time, flags ...string) uint32 {
	if !strings.Contains(raw, "\r\n") {
		raw = strings.ReplaceAll(raw, "\n", "\r\n")
	}
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	return u.boxes[folder].add([]byte(raw), at, flags)
}

func (b *box) add(raw []byte, at time.Time, flags []string) uint32 {
	uid := b.next
	b.next++
	b.mails = append(b.mails, &memory.Message{Uid: uid, Date: at.Truncate(time.Second), Size: uint32(len(raw)), Flags: slices.Clone(flags), Body: raw})
	b.tell()
	return uid
}

func (b *box) tell() {
	st := imap.NewMailboxStatus(b.name, []imap.StatusItem{imap.StatusMessages})
	st.Messages = uint32(len(b.mails))
	select {
	case b.u.s.updates <- &backend.MailboxUpdate{Update: backend.NewUpdate(b.u.name, b.name), MailboxStatus: st}:
	default:
	}
}

func (u *User) Mails(folder string) (out []string) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	if b := u.boxes[folder]; b != nil {
		for _, m := range b.mails {
			out = append(out, string(m.Body))
		}
	}
	return out
}

func (u *User) Flags(folder string) (out [][]string) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	for _, m := range u.boxes[folder].mails {
		out = append(out, slices.Clone(m.Flags))
	}
	return out
}

func (s *Server) IMAP() domain.MailServer {
	return domain.MailServer{Host: s.Host, Port: s.IMAPPort, Security: domain.MailPlain}
}

func (s *Server) Submission() domain.MailServer {
	return domain.MailServer{Host: s.Host, Port: s.SMTPPort, Security: domain.MailPlain}
}

func Mail(id, from, to, subject, text string) string {
	return fmt.Sprintf("Message-Id: <%s@x.test>\nFrom: %s\nTo: %s\nSubject: %s\nDate: Tue, 22 Dec 2026 10:00:00 +0100\nContent-Type: text/plain; charset=utf-8\n\n%s\n", id, from, to, subject, text)
}

func (s *Server) Login(_ *imap.ConnInfo, name, password string) (backend.User, error) {
	s.logins.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy != "" {
		return nil, errors.New(s.busy)
	}
	u := s.users[name]
	if u == nil || u.password != password || password == "" {
		return nil, errors.New("Authentication failed.")
	}
	return &session{u}, nil
}

func (s *Server) Updates() <-chan backend.Update { return s.updates }

type bearer struct {
	s *Server
	c server.Conn
}

func (b *bearer) Next(resp []byte) ([]byte, bool, error) {
	if resp == nil {
		return []byte{}, false, nil
	}
	b.s.logins.Add(1)
	name, tok, _ := strings.Cut(strings.TrimPrefix(string(resp), "user="), "\x01auth=Bearer ")
	tok = strings.TrimRight(tok, "\x01")
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	u := b.s.users[name]
	if u == nil || u.token == "" || u.token != tok {
		return nil, true, errors.New("AUTHENTICATE failed.")
	}
	ctx := b.c.Context()
	ctx.State, ctx.User = imap.AuthenticatedState, &session{u}
	return nil, true, nil
}

type session struct{ u *User }

func (x *session) Username() string { return x.u.name }
func (x *session) Logout() error    { return nil }

func (x *session) ListMailboxes(bool) (out []backend.Mailbox, err error) {
	x.u.s.mu.Lock()
	defer x.u.s.mu.Unlock()
	for _, n := range x.u.order {
		out = append(out, &view{x.u.boxes[n]})
	}
	return out, nil
}

func (x *session) GetMailbox(name string) (backend.Mailbox, error) {
	x.u.s.mu.Lock()
	defer x.u.s.mu.Unlock()
	if b := x.u.boxes[name]; b != nil {
		return &view{b}, nil
	}
	return nil, backend.ErrNoSuchMailbox
}

func (x *session) CreateMailbox(name string) error {
	x.u.s.mu.Lock()
	defer x.u.s.mu.Unlock()
	if x.u.boxes[name] != nil {
		return backend.ErrMailboxAlreadyExists
	}
	x.u.make(name, "")
	return nil
}

func (x *session) DeleteMailbox(string) error         { return errors.New("no") }
func (x *session) RenameMailbox(string, string) error { return errors.New("no") }

type view struct{ b *box }

func (v *view) lock() func() { v.b.u.s.mu.Lock(); return v.b.u.s.mu.Unlock }

func (v *view) Name() string { return v.b.name }

func (v *view) Info() (*imap.MailboxInfo, error) {
	i := &imap.MailboxInfo{Delimiter: "/", Name: v.b.name}
	if v.b.attr != "" {
		i.Attributes = []string{v.b.attr}
	}
	return i, nil
}

func (v *view) Status(items []imap.StatusItem) (*imap.MailboxStatus, error) {
	defer v.lock()()
	if v.b.refusal != nil {
		return nil, &imap.ErrStatusResp{Resp: v.b.refusal}
	}
	st := imap.NewMailboxStatus(v.b.name, items)
	st.PermanentFlags = []string{"\\*"}
	st.Messages, st.UidNext, st.UidValidity = uint32(len(v.b.mails)), v.b.next, v.b.validity
	return st, nil
}

func (v *view) SetSubscribed(bool) error { return nil }
func (v *view) Check() error             { return nil }

func (v *view) each(uid bool, set *imap.SeqSet, f func(i int, m *memory.Message)) {
	for i, m := range v.b.mails {
		id := uint32(i + 1)
		if uid {
			id = m.Uid
		}
		if set.Contains(id) || set.Dynamic() && i == len(v.b.mails)-1 {
			f(i, m)
		}
	}
}

func (v *view) ListMessages(uid bool, set *imap.SeqSet, items []imap.FetchItem, ch chan<- *imap.Message) error {
	defer close(ch)
	var out []*imap.Message
	var broken error
	unlock := v.lock()
	v.each(uid, set, func(i int, m *memory.Message) {
		damage := v.b.damage[m.Uid]
		if damage == Unreadable {
			broken = errors.New("internal fault")
		}
		f, err := m.Fetch(uint32(i+1), items)
		if err != nil || broken != nil {
			return
		}
		f.Flags = slices.Clone(f.Flags)
		if damage == NoStructure {
			delete(f.Items, imap.FetchBodyStructure)
		}
		for sec := range f.Body {
			if damage == NoParts && len(sec.Path) > 0 {
				delete(f.Body, sec)
				delete(f.Items, sec.FetchItem())
			}
		}
		out = append(out, f)
	})
	unlock()
	for _, m := range out {
		ch <- m
	}
	return broken
}

func (v *view) SearchMessages(uid bool, crit *imap.SearchCriteria) (ids []uint32, err error) {
	defer v.lock()()
	for i, m := range v.b.mails {
		if ok, err := m.Match(uint32(i+1), crit); err != nil || !ok {
			continue
		}
		if uid {
			ids = append(ids, m.Uid)
		} else {
			ids = append(ids, uint32(i+1))
		}
	}
	return ids, nil
}

func (v *view) CreateMessage(flags []string, at time.Time, body imap.Literal) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if at.IsZero() {
		at = time.Now()
	}
	defer v.lock()()
	v.b.add(raw, at, flags)
	return nil
}

func (v *view) UpdateMessagesFlags(uid bool, set *imap.SeqSet, op imap.FlagsOp, flags []string) error {
	defer v.lock()()
	v.each(uid, set, func(_ int, m *memory.Message) {
		m.Flags = backendutil.UpdateFlags(slices.Clone(m.Flags), op, flags)
	})
	return nil
}

func (v *view) CopyMessages(uid bool, set *imap.SeqSet, dest string) error {
	defer v.lock()()
	d := v.b.u.boxes[dest]
	if d == nil {
		return &imap.ErrStatusResp{Resp: &imap.StatusResp{Type: imap.StatusRespNo, Code: imap.CodeTryCreate, Info: "No such mailbox"}}
	}
	if v.b.u.s.full {
		return errors.New("over quota")
	}
	v.each(uid, set, func(_ int, m *memory.Message) { d.add(m.Body, m.Date, m.Flags) })
	return nil
}

func (v *view) MoveMessages(uid bool, set *imap.SeqSet, dest string) error {
	if err := v.CopyMessages(uid, set, dest); err != nil {
		return err
	}
	defer v.lock()()
	gone := map[*memory.Message]bool{}
	v.each(uid, set, func(_ int, m *memory.Message) { gone[m] = true })
	v.b.mails = slices.DeleteFunc(v.b.mails, func(m *memory.Message) bool { return gone[m] })
	return nil
}

func (v *view) Expunge() error {
	defer v.lock()()
	v.b.mails = slices.DeleteFunc(v.b.mails, func(m *memory.Message) bool { return slices.Contains(m.Flags, imap.DeletedFlag) })
	return nil
}

func (s *Server) serveSMTP(c net.Conn) {
	_, secure := c.(*tls.Conn)
	r := bufio.NewReader(c)
	say := func(l string) { _, _ = io.WriteString(c, l+"\r\n") }
	read := func() (string, bool) {
		l, err := r.ReadString('\n')
		return strings.TrimRight(l, "\r\n"), err == nil
	}
	say("220 mail.test ESMTP")
	var m Sent
	for {
		l, ok := read()
		if !ok {
			return
		}
		s.mu.Lock()
		mode, refuse, conf := s.smtp, s.refuse, s.tls
		s.mu.Unlock()
		up := strings.ToUpper(l)
		switch {
		case strings.HasPrefix(up, "EHLO"):
			say("250-mail.test")
			if conf != nil && !secure {
				say("250-STARTTLS")
			}
			say("250-8BITMIME\r\n250-SMTPUTF8\r\n250 AUTH PLAIN XOAUTH2")
		case up == "STARTTLS" && conf != nil && !secure:
			say("220 go on")
			c, secure = tls.Server(c, conf), true
			r.Reset(c)
		case strings.HasPrefix(up, "AUTH "):
			f := strings.Fields(l)
			raw, _ := base64.StdEncoding.DecodeString(f[len(f)-1])
			good := false
			s.mu.Lock()
			if strings.EqualFold(f[1], "PLAIN") {
				p := strings.Split(string(raw), "\x00")
				good = len(p) == 3 && s.users[p[1]] != nil && s.users[p[1]].password == p[2]
			} else {
				name, tok, _ := strings.Cut(strings.TrimPrefix(string(raw), "user="), "\x01auth=Bearer ")
				u := s.users[name]
				good = u != nil && u.token != "" && u.token == strings.TrimRight(tok, "\x01")
			}
			s.mu.Unlock()
			switch {
			case mode == NoSubmission:
				say("535 5.7.139 Authentication unsuccessful, SmtpClientAuthentication is disabled for the Tenant.")
			case good:
				say("235 ok")
			default:
				say("535 5.7.8 wrong name or password")
			}
		case strings.HasPrefix(up, "MAIL FROM:"):
			m = Sent{From: strings.Trim(l[10:], "<> ")}
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			to := strings.Trim(l[8:], "<> ")
			if to == refuse {
				say("550 5.1.1 no such user")
				continue
			}
			m.To = append(m.To, to)
			say("250 ok")
		case up == "DATA":
			say("354 go on")
			var b bytes.Buffer
			for {
				l, ok := read()
				if !ok || mode == LostBeforeDot {
					return
				}
				if l == "." {
					break
				}
				b.WriteString(strings.TrimPrefix(l, ".") + "\r\n")
			}
			m.Raw = b.Bytes()
			switch mode {
			case VanishAfterDot:
				return
			case RejectData:
				say("554 5.7.1 looks like spam")
				continue
			}
			s.mu.Lock()
			s.got = append(s.got, m)
			for _, to := range m.To {
				if u := s.users[to]; u != nil {
					u.boxes["INBOX"].add(m.Raw, time.Now(), nil)
				}
			}
			s.mu.Unlock()
			if mode == LostAfterDot {
				return
			}
			say("250 taken")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}
