package mailbox

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/commands"
	"github.com/emersion/go-imap/responses"
	"github.com/emersion/go-message/charset"
	"github.com/emersion/go-sasl"
)

func init() { imap.CharsetReader = charset.Reader }

var (
	ErrUnreachable = errors.New("the mail server cannot be reached")
	ErrBusy        = errors.New("the mail server is busy")
	ErrNoFolder    = errors.New("this folder is not in the mailbox")
)

var silence = 60 * time.Second

const (
	// idleRound is how long one IDLE lasts; many servers and routers drop a
	// connection that is quiet for longer.
	idleRound = 9 * time.Minute
	farewell  = 5 * time.Second
	longest   = 30 * time.Minute
)

type guard struct {
	net.Conn
	mu    sync.Mutex
	limit time.Duration
	end   time.Time
	room  int64
}

func (g *guard) expect(d time.Duration) { g.within(d, longest) }

func (g *guard) within(quiet, whole time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limit, g.end = quiet, time.Now().Add(whole)
	g.arm()
}

func (g *guard) atMost(room int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.room = room
}

func (g *guard) arm() {
	if g.limit > 0 {
		t := time.Now().Add(g.limit)
		if g.end.Before(t) {
			t = g.end
		}
		_ = g.Conn.SetDeadline(t)
	} else {
		_ = g.Conn.SetDeadline(time.Time{})
	}
}

func (g *guard) Read(b []byte) (int, error) {
	n, err := g.Conn.Read(b)
	if n > 0 {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.arm()
		if g.room > 0 {
			if g.room -= int64(n); g.room <= 0 {
				g.room = 1
				return 0, errTooMuch
			}
		}
	}
	return n, err
}

func (g *guard) Write(b []byte) (int, error) {
	n, err := g.Conn.Write(b)
	if n > 0 {
		g.mu.Lock()
		g.arm()
		g.mu.Unlock()
	}
	return n, err
}

// The libraries set deadlines per command; the guard decides alone.
func (g *guard) SetDeadline(time.Time) error      { return nil }
func (g *guard) SetReadDeadline(time.Time) error  { return nil }
func (g *guard) SetWriteDeadline(time.Time) error { return nil }

func tlsFor(host string, roots *x509.CertPool) *tls.Config {
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: roots}
}

func connect(ctx context.Context, host string, port int, security string, roots *x509.CertPool) (net.Conn, *guard, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	raw, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %s: %w", ErrUnreachable, addr, plainNet(err))
	}
	g := &guard{Conn: raw}
	g.expect(silence)
	if security != "tls" {
		return g, g, nil
	}
	tc := tls.Client(g, tlsFor(host, roots))
	if err := tc.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, nil, fmt.Errorf("%w: %s: %w", ErrUnreachable, addr, plainNet(err))
	}
	return tc, g, nil
}

func plainNet(err error) error {
	var dns *net.DNSError
	var op *net.OpError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.As(err, &dns) && dns.IsNotFound:
		return errors.New("there is no server with this name")
	case errors.As(err, &cert):
		return fmt.Errorf("its certificate is not valid (%w)", cert.Err)
	case errors.As(err, &op) && op.Timeout(), errors.Is(err, context.DeadlineExceeded):
		return errors.New("no answer")
	case strings.Contains(err.Error(), "connection refused"):
		return errors.New("the connection was refused")
	case strings.Contains(err.Error(), "first record does not look like a TLS handshake"):
		return errors.New("it does not speak TLS on this port")
	}
	return err
}

type Conn struct {
	c     *client.Client
	g     *guard
	in    *gate
	caps  map[string]bool
	stop  func() bool
	news  chan struct{}
	marks chan client.Update
	done  chan struct{}
	open  string
	write bool
}

func Dial(ctx context.Context, a Account) (*Conn, error) {
	host, port, sec := a.server()
	if host == "" {
		return nil, errors.New("the mail address is not complete")
	}
	nc, g, err := connect(ctx, host, port, sec, a.roots)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { g.Conn.Close() })
	fail := func(err error) (*Conn, error) {
		stop()
		g.Conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	in := newGate(nc, g)
	if err := in.greeting(); errors.Is(err, errTooMuch) {
		return fail(err)
	} else if err != nil {
		return fail(fmt.Errorf("%w: %s does not answer like a mail server", ErrUnreachable, host))
	}
	if sec == "starttls" {
		if err := in.startTLS(ctx, tlsFor(host, a.roots)); err != nil {
			return fail(fmt.Errorf("%w: %s: no encryption with STARTTLS: %w", ErrUnreachable, host, plainNet(err)))
		}
	}
	cl, err := client.New(in)
	if err != nil {
		return fail(fmt.Errorf("%w: %s does not answer like a mail server", ErrUnreachable, host))
	}
	cl.ErrorLog = discardMailText
	c := &Conn{c: cl, g: g, in: in, stop: stop, news: make(chan struct{}, 1)}
	updates := make(chan client.Update, 64)
	cl.Updates = updates
	c.marks, c.done = updates, make(chan struct{})
	in.open()
	go c.listen(updates)
	if err := c.signIn(a); err != nil {
		return fail(err)
	}
	if c.caps, err = c.capability(); err != nil {
		return fail(c.lost(err))
	}
	c.identify()
	c.g.expect(0)
	return c, nil
}

var discardMailText = log.New(io.Discard, "", 0)

var settled client.Update = &client.StatusUpdate{}

func (c *Conn) settle() {
	select {
	case c.marks <- settled:
	case <-c.c.LoggedOut():
		return
	}
	select {
	case <-c.done:
	case <-c.c.LoggedOut():
	}
}

func (c *Conn) listen(updates <-chan client.Update) {
	for {
		select {
		case u := <-updates:
			if u == settled {
				select {
				case <-c.news:
				default:
				}
				select {
				case c.done <- struct{}{}:
				case <-c.c.LoggedOut():
				}
				continue
			}
			switch u.(type) {
			case *client.MailboxUpdate, *client.ExpungeUpdate, *client.MessageUpdate:
				select {
				case c.news <- struct{}{}:
				default:
				}
			}
		case <-c.c.LoggedOut():
			return
		}
	}
}

func (c *Conn) lost(err error) error {
	if err == nil {
		return nil
	}
	if s, ok := c.in.goodbye(); ok {
		return fmt.Errorf("%w: it closed the connection: %s", ErrBusy, clipLine(s))
	}
	if c.in.flooded() {
		return errTooMuch
	}
	if errors.Is(err, ErrUnreachable) || errors.Is(err, ErrBusy) || errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("%w: the connection broke off", ErrUnreachable)
}

func clipLine(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

type StatusError struct {
	Code string
	Info string
}

func (e *StatusError) Error() string { return "the mail server says: " + e.Info }

func (c *Conn) run(cmd imap.Commander, h responses.Handler) (*imap.StatusResp, error) {
	c.g.expect(silence)
	defer c.g.expect(0)
	st, err := c.execute(cmd, h)
	if err != nil {
		if c.in.ended() {
			return nil, c.lost(err)
		}
		return nil, err
	}
	if st == nil {
		return nil, c.lost(errors.New("closed"))
	}
	if st.Type == imap.StatusRespNo || st.Type == imap.StatusRespBad {
		return st, &StatusError{Code: strings.ToUpper(string(st.Code)), Info: clipLine(st.Info)}
	}
	return st, nil
}

func (c *Conn) execute(cmd imap.Commander, h responses.Handler) (*imap.StatusResp, error) {
	asks, values := 0, maxValues
	if _, ok := h.(*flagsRes); ok {
		values = maxFlagValues
	}
	switch h.(type) {
	case nil:
	case *responses.Idle:
		asks = 1
	case *responses.Authenticate:
		asks = signInQuestions
	default:
		t := &turn{h: h}
		defer t.finish()
		h = t
	}
	c.in.begin(asks, values)
	defer c.in.begin(0, maxValues)
	return c.c.Execute(cmd, h)
}

type turn struct {
	mu   sync.Mutex
	h    responses.Handler
	over bool
}

func (t *turn) Handle(resp imap.Resp) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return responses.ErrUnhandled
	}
	return t.h.Handle(resp)
}

func (t *turn) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.over = true
}

type capabilityRes map[string]bool

func (r capabilityRes) Handle(resp imap.Resp) error {
	name, fields, ok := imap.ParseNamedResp(resp)
	if !ok || name != "CAPABILITY" {
		return responses.ErrUnhandled
	}
	for _, f := range fields {
		if s, ok := f.(string); ok {
			r[s] = true
		}
	}
	return nil
}

func (c *Conn) capability() (map[string]bool, error) {
	caps := capabilityRes{}
	_, err := c.run(&commands.Capability{}, caps)
	return caps, err
}

func (c *Conn) signIn(a Account) error {
	user := a.User
	if user == "" {
		user = a.Address
	}
	caps, err := c.capability()
	if err != nil {
		return c.lost(err)
	}
	var auth sasl.Client
	switch {
	case a.Token != "":
		auth = &xoauth2{user: user, token: a.Token}
	case caps["LOGINDISABLED"] && caps["AUTH=PLAIN"]:
		auth = sasl.NewPlainClient("", user, a.Password)
	case caps["LOGINDISABLED"]:
		return fmt.Errorf("%w: it does not take a password on this connection", ErrSignIn)
	}
	if auth == nil {
		_, err = c.run(&commands.Login{Username: user, Password: a.Password}, nil)
	} else {
		mech, ir, _ := auth.Start()
		cmd := &commands.Authenticate{Mechanism: mech}
		res := &responses.Authenticate{Mechanism: auth, RepliesCh: make(chan []byte, 10)}
		if caps["SASL-IR"] {
			cmd.InitialResponse = ir
		} else {
			res.InitialResponse = ir
		}
		_, err = c.run(cmd, res)
	}
	if err != nil {
		var no *StatusError
		if errors.As(err, &no) {
			if temporary(no) {
				return fmt.Errorf("%w: %s", ErrBusy, no.Info)
			}
			return fmt.Errorf("%w: %s", ErrSignIn, no.Info)
		}
		return c.lost(err)
	}
	recordForAllFolders := &imap.MailboxStatus{Items: map[imap.StatusItem]any{}}
	c.c.SetState(imap.AuthenticatedState, recordForAllFolders)
	return nil
}

func temporary(e *StatusError) bool {
	switch e.Code {
	case "AUTHENTICATIONFAILED", "AUTHORIZATIONFAILED", "EXPIRED":
		return false
	case "UNAVAILABLE", "INUSE", "LIMIT", "SERVERBUG":
		return true
	}
	s := strings.ToLower(e.Info)
	for _, w := range []string{"too many", "temporar", "try again", "unavailable", "rate limit", "internal error", "server error", "simultaneous"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func (c *Conn) identify() {
	if c.caps["ID"] {
		_, _ = c.run(&imap.Command{Name: "ID", Arguments: []any{[]any{"name", "Acorn"}}}, nil)
	}
}

func (c *Conn) Close() {
	if !c.in.ended() {
		c.g.within(farewell, farewell)
		c.in.begin(0, maxValues)
		_ = c.c.Logout()
	}
	c.stop()
	c.g.Conn.Close()
}

func (c *Conn) Noop() error {
	_, err := c.run(&commands.Noop{}, nil)
	return err
}

func (c *Conn) Idle(stop <-chan struct{}) error {
	if !c.caps["IDLE"] {
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		select {
		case <-stop:
			return nil
		case <-c.news:
			return nil
		case <-c.c.LoggedOut():
			return c.lost(errors.New("closed"))
		case <-t.C:
			return c.Noop()
		}
	}
	end := make(chan struct{})
	done := make(chan error, 1)
	c.g.expect(idleRound + time.Minute)
	defer c.g.expect(0)
	go func() {
		st, err := c.execute(&commands.Idle{}, &responses.Idle{Stop: end, RepliesCh: make(chan []byte, 10)})
		if err == nil && st != nil {
			err = st.Err()
		}
		done <- err
	}()
	t := time.NewTimer(idleRound)
	defer t.Stop()
	var err error
	finished := false
	select {
	case <-stop:
	case <-c.news:
	case <-t.C:
	case err = <-done:
		finished = true
	}
	close(end)
	if !finished {
		c.g.expect(silence)
		err = <-done
	}
	if err != nil {
		return c.lost(err)
	}
	return nil
}

const (
	RoleInbox   = "inbox"
	RoleSent    = "sent"
	RoleDrafts  = "drafts"
	RoleArchive = "archive"
	RoleJunk    = "junk"
	RoleTrash   = "trash"
	RoleAll     = "all"
)

type Folder struct {
	Name    string
	Delim   string
	Role    string
	Virtual bool
}

var roleAttrs = map[string]string{"\\sent": RoleSent, "\\drafts": RoleDrafts, "\\archive": RoleArchive, "\\junk": RoleJunk, "\\trash": RoleTrash, "\\all": RoleAll}

var roleNames = map[string]string{
	"sent": RoleSent, "sent items": RoleSent, "sent messages": RoleSent, "sent mail": RoleSent, "gesendet": RoleSent, "gesendete objekte": RoleSent,
	"gesendete elemente": RoleSent, "gesendete nachrichten": RoleSent, "envoyés": RoleSent, "messages envoyés": RoleSent, "enviados": RoleSent, "inviata": RoleSent, "posta inviata": RoleSent,
	"drafts": RoleDrafts, "draft": RoleDrafts, "entwürfe": RoleDrafts, "entwurf": RoleDrafts, "brouillons": RoleDrafts, "borradores": RoleDrafts, "bozze": RoleDrafts,
	"archive": RoleArchive, "archiv": RoleArchive, "archives": RoleArchive, "archivo": RoleArchive, "archivio": RoleArchive,
	"junk": RoleJunk, "spam": RoleJunk, "junk e-mail": RoleJunk, "junk email": RoleJunk, "bulk mail": RoleJunk, "spamverdacht": RoleJunk, "junk-e-mail": RoleJunk, "unerwünscht": RoleJunk, "courrier indésirable": RoleJunk,
	"trash": RoleTrash, "deleted": RoleTrash, "deleted items": RoleTrash, "deleted messages": RoleTrash, "papierkorb": RoleTrash, "gelöscht": RoleTrash, "gelöschte objekte": RoleTrash, "gelöschte elemente": RoleTrash, "corbeille": RoleTrash, "papelera": RoleTrash, "cestino": RoleTrash,
}

func (c *Conn) Folders() ([]Folder, error) {
	var list []*imap.MailboxInfo
	ch := make(chan *imap.MailboxInfo, 64)
	done := make(chan struct{})
	go func() {
		for m := range ch {
			list = append(list, m)
		}
		close(done)
	}()
	_, err := c.run(&commands.List{Mailbox: "*"}, &responses.List{Mailboxes: ch})
	close(ch)
	<-done
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	var out []Folder
	for _, m := range list {
		f := Folder{Name: m.Name, Delim: m.Delimiter}
		skip := false
		for _, at := range m.Attributes {
			switch at := strings.ToLower(at); {
			case at == "\\noselect" || at == "\\nonexistent":
				skip = true
			case at == "\\flagged" || at == "\\important":
				f.Virtual = true
			case roleAttrs[at] != "":
				f.Role = roleAttrs[at]
			}
		}
		if skip {
			continue
		}
		if strings.EqualFold(m.Name, "INBOX") {
			f.Name, f.Role = "INBOX", RoleInbox
		}
		if f.Role != "" {
			taken[f.Role] = true
		}
		out = append(out, f)
	}
	depth := func(f Folder) int {
		n := f.Name
		if f.Delim != "" {
			n = strings.TrimPrefix(n, "INBOX"+f.Delim)
			return strings.Count(n, f.Delim)
		}
		return 0
	}
	for d := range 2 {
		for i, f := range out {
			if f.Role != "" || depth(f) != d {
				continue
			}
			leaf := f.Name
			if f.Delim != "" {
				leaf = leaf[strings.LastIndex(leaf, f.Delim)+1:]
			}
			if r := roleNames[strings.ToLower(leaf)]; r != "" && !taken[r] {
				out[i].Role, taken[r] = r, true
			}
		}
	}
	slices.SortStableFunc(out, func(x, y Folder) int {
		if (x.Role == RoleInbox) != (y.Role == RoleInbox) {
			if x.Role == RoleInbox {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out, nil
}

func (c *Conn) Create(name string) error {
	_, err := c.run(&commands.Create{Mailbox: name}, nil)
	var no *StatusError
	if errors.As(err, &no) && (no.Code == "ALREADYEXISTS" || strings.Contains(strings.ToLower(no.Info), "exist")) {
		err = nil
	}
	if err == nil {
		_, _ = c.run(&commands.Subscribe{Mailbox: name}, nil)
	}
	return err
}

type Status struct {
	Validity uint32
	UIDNext  uint32
	Messages uint32
}

func folderErr(folder string, err error) error {
	var no *StatusError
	if errors.As(err, &no) && !temporary(no) {
		return fmt.Errorf("%w: %q (%s)", ErrNoFolder, folder, no.Info)
	}
	return err
}

func (c *Conn) Open(folder string, write bool) (Status, error) {
	if folder == "" {
		folder = "INBOX"
	}
	c.open = ""
	st := &imap.MailboxStatus{Name: folder, Items: map[imap.StatusItem]any{}}
	sel := &selectRes{Select: responses.Select{Mailbox: st}}
	done, err := c.run(&commands.Select{Mailbox: folder, ReadOnly: !write}, sel)
	if err != nil {
		return Status{}, folderErr(folder, err)
	}
	c.open, c.write = folder, write && done.Code != imap.CodeReadOnly
	c.settle()
	return Status{Validity: st.UidValidity, UIDNext: st.UidNext, Messages: sel.count}, nil
}

func (c *Conn) Current() string { return c.open }

func (c *Conn) Writable() bool { return c.write }

// selectRes also counts the mails. The client goes on to change its own count
// when mail comes in, so nobody else can read that one.
type selectRes struct {
	responses.Select
	count uint32
}

func (r *selectRes) Handle(resp imap.Resp) error {
	if name, fields, ok := imap.ParseNamedResp(resp); ok && name == "EXISTS" && len(fields) > 0 {
		if n, err := imap.ParseNumber(fields[0]); err == nil {
			r.count = n
		}
		return responses.ErrUnhandled
	}
	return r.Select.Handle(resp)
}

type searchRes struct{ ids []uint32 }

func (r *searchRes) Handle(resp imap.Resp) error {
	name, fields, ok := imap.ParseNamedResp(resp)
	if !ok || name != "SEARCH" {
		return responses.ErrUnhandled
	}
	for _, f := range fields {
		if id, err := imap.ParseNumber(f); err == nil {
			r.ids = append(r.ids, id)
		}
	}
	return nil
}

func (c *Conn) Search(crit *imap.SearchCriteria) ([]uint32, error) {
	try := func(charset string) ([]uint32, error) {
		r := &searchRes{}
		_, err := c.run(&commands.Uid{Cmd: &commands.Search{Charset: charset, Criteria: crit}}, r)
		slices.Sort(r.ids)
		return slices.Compact(r.ids), err
	}
	ascii := true
	for _, l := range [][]string{crit.Body, crit.Text} {
		for _, s := range l {
			ascii = ascii && isASCII(s)
		}
	}
	for _, l := range crit.Header {
		for _, s := range l {
			ascii = ascii && isASCII(s)
		}
	}
	if ascii {
		return try("")
	}
	ids, err := try("UTF-8")
	var no *StatusError
	if errors.As(err, &no) && no.Code != "BADCHARSET" {
		if again, err2 := try(""); err2 == nil {
			return again, nil
		}
	}
	return ids, err
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func uidSet(uids []uint32) *imap.SeqSet {
	set := new(imap.SeqSet)
	set.AddNum(uids...)
	return set
}

func (c *Conn) fetch(set *imap.SeqSet, items []imap.FetchItem, f func(*imap.Message)) error {
	ch := make(chan *imap.Message, 16)
	done := make(chan struct{})
	go func() {
		for m := range ch {
			f(m)
		}
		close(done)
	}()
	_, err := c.run(&commands.Uid{Cmd: &commands.Fetch{SeqSet: set, Items: items}}, &responses.Fetch{Messages: ch, SeqSet: set, Uid: true})
	close(ch)
	<-done
	return err
}

type flagsRes struct {
	from uint32
	each func(uid uint32, flags []string)
}

func (r *flagsRes) Handle(resp imap.Resp) error {
	name, fields, ok := imap.ParseNamedResp(resp)
	if !ok || name != "FETCH" || len(fields) < 2 {
		return responses.ErrUnhandled
	}
	items, _ := fields[1].([]any)
	m := &imap.Message{}
	if err := m.Parse(items); err != nil {
		return err
	}
	if _, ok := m.Items[imap.FetchFlags]; !ok || m.Uid == 0 {
		return responses.ErrUnhandled
	}
	if m.Uid >= r.from {
		r.each(m.Uid, m.Flags)
	}
	return nil
}

func (c *Conn) Flags(from uint32, each func(uid uint32, flags []string)) error {
	set := new(imap.SeqSet)
	set.AddRange(max(from, 1), 0)
	_, err := c.run(&commands.Uid{Cmd: &commands.Fetch{SeqSet: set, Items: []imap.FetchItem{imap.FetchUid, imap.FetchFlags}}}, &flagsRes{from: from, each: each})
	return err
}

func (c *Conn) Append(folder string, flags []string, at time.Time, raw []byte) (uint32, error) {
	st, err := c.run(&commands.Append{Mailbox: folder, Flags: flags, Date: at, Message: bytes.NewReader(raw)}, nil)
	if err != nil {
		var no *StatusError
		if errors.As(err, &no) && no.Code == "TRYCREATE" {
			return 0, fmt.Errorf("%w: %q", ErrNoFolder, folder)
		}
		return 0, err
	}
	if st.Code == "APPENDUID" && len(st.Arguments) == 2 {
		uid, _ := imap.ParseNumber(st.Arguments[1])
		return uid, nil
	}
	return 0, nil
}

func (c *Conn) SetFlag(uids []uint32, flag string, on bool) error {
	op := imap.FlagsOp(imap.AddFlags)
	if !on {
		op = imap.RemoveFlags
	}
	_, err := c.run(&commands.Uid{Cmd: &commands.Store{SeqSet: uidSet(uids), Item: imap.FormatFlagsOp(op, true), Value: []any{imap.RawString(flag)}}}, nil)
	return err
}

var ErrLeftBehind = errors.New("the mails were copied, and the old ones are only marked as deleted")

func (c *Conn) Move(uids []uint32, dst string) error {
	set := uidSet(uids)
	if c.caps["MOVE"] {
		_, err := c.run(&commands.Uid{Cmd: &commands.Move{SeqSet: set, Mailbox: dst}}, nil)
		return moveErr(dst, err)
	}
	// Mails someone else marked as deleted would go with a plain EXPUNGE.
	marked := imap.NewSearchCriteria()
	marked.WithFlags = []string{imap.DeletedFlag}
	others := false
	if !c.caps["UIDPLUS"] {
		ids, err := c.Search(marked)
		if err != nil {
			return err
		}
		for _, id := range ids {
			others = others || !slices.Contains(uids, id)
		}
	}
	if _, err := c.run(&commands.Uid{Cmd: &commands.Copy{SeqSet: set, Mailbox: dst}}, nil); err != nil {
		return moveErr(dst, err)
	}
	if err := c.SetFlag(uids, imap.DeletedFlag, true); err != nil {
		return fmt.Errorf("%w (%w)", ErrLeftBehind, err)
	}
	var err error
	switch {
	case c.caps["UIDPLUS"]:
		_, err = c.run(&commands.Uid{Cmd: &imap.Command{Name: "EXPUNGE", Arguments: []any{set}}}, nil)
	case others:
		return ErrLeftBehind
	default:
		_, err = c.run(&commands.Expunge{}, nil)
	}
	if err != nil {
		return fmt.Errorf("%w (%w)", ErrLeftBehind, err)
	}
	return nil
}

func moveErr(dst string, err error) error {
	var no *StatusError
	if errors.As(err, &no) && no.Code == "TRYCREATE" {
		return fmt.Errorf("%w: %q", ErrNoFolder, dst)
	}
	return err
}

type xoauth2 struct{ user, token string }

func (x *xoauth2) Start() (string, []byte, error) {
	return "XOAUTH2", []byte("user=" + x.user + "\x01auth=Bearer " + x.token + "\x01\x01"), nil
}

// Next answers the error details with an empty line; the "no" follows.
func (x *xoauth2) Next([]byte) ([]byte, error) { return []byte{}, nil }
