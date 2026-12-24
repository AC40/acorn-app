package mailbox

import (
	"context"
	"crypto/tls"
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
	// ErrUnreachable: no working connection to the mail server.
	ErrUnreachable = errors.New("the mail server cannot be reached")
	// ErrBusy: the server is there but does not let us in right now.
	ErrBusy = errors.New("the mail server is busy")
	// ErrNoFolder: the folder is not there (any more).
	ErrNoFolder = errors.New("this folder is not in the mailbox")
)

const (
	// silence is how long a server may say nothing while it owes an answer.
	// A slow server that keeps sending is never cut off.
	silence = 60 * time.Second
	// idleRound is how long one IDLE lasts; many servers and routers drop a
	// connection that is quiet for longer.
	idleRound = 9 * time.Minute
	// maxFetch is the most bytes one mail may bring in one answer.
	maxFetch = 40 << 20
)

// guard closes a connection that stays silent for too long. The time counts
// from the last byte, not from the start of a command.
type guard struct {
	net.Conn
	mu    sync.Mutex
	limit time.Duration
}

func (g *guard) expect(d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limit = d
	g.arm()
}

func (g *guard) arm() {
	if g.limit > 0 {
		_ = g.Conn.SetDeadline(time.Now().Add(g.limit))
	} else {
		_ = g.Conn.SetDeadline(time.Time{})
	}
}

func (g *guard) Read(b []byte) (int, error) {
	n, err := g.Conn.Read(b)
	if n > 0 {
		g.mu.Lock()
		g.arm()
		g.mu.Unlock()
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

// TLSConfig is how servers are checked (nil = the certificates of the system).
var TLSConfig *tls.Config

func tlsFor(host string) *tls.Config {
	if TLSConfig == nil {
		return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}
	c := TLSConfig.Clone()
	c.ServerName = host
	return c
}

// connect opens the line to a server. With STARTTLS the caller upgrades.
func connect(ctx context.Context, host string, port int, security string) (net.Conn, *guard, error) {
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
	tc := tls.Client(g, tlsFor(host))
	if err := tc.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, nil, fmt.Errorf("%w: %s: %w", ErrUnreachable, addr, plainNet(err))
	}
	return tc, g, nil
}

// plainNet shortens network errors to what a person can use.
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

// Conn is an open, signed-in IMAP connection. It is used by one goroutine at
// a time.
type Conn struct {
	c     *client.Client
	g     *guard
	caps  map[string]bool
	stop  func() bool
	news  chan struct{}
	bye   chan string
	marks chan client.Update // the way into listen
	done  chan struct{}
	open  string // the folder that is open
	write bool
	st    *imap.MailboxStatus
}

// Dial connects and signs in. ctx covers the whole life of the connection.
func Dial(ctx context.Context, a Account) (*Conn, error) {
	host, port, sec := a.server()
	if host == "" {
		return nil, errors.New("the mail address is not complete")
	}
	nc, g, err := connect(ctx, host, port, sec)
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
	cl, err := client.New(nc)
	if err != nil {
		return fail(fmt.Errorf("%w: %s does not answer like a mail server", ErrUnreachable, host))
	}
	cl.ErrorLog = log.New(io.Discard, "", 0) // may hold mail text; errors come back to the caller, too
	c := &Conn{c: cl, g: g, stop: stop, news: make(chan struct{}, 1), bye: make(chan string, 1)}
	updates := make(chan client.Update, 64)
	cl.Updates = updates
	c.marks, c.done = updates, make(chan struct{})
	go c.listen(updates)
	if sec == "starttls" {
		if err := cl.StartTLS(tlsFor(host)); err != nil {
			return fail(fmt.Errorf("%w: %s: no encryption with STARTTLS: %w", ErrUnreachable, host, plainNet(err)))
		}
	}
	if err := c.signIn(a); err != nil {
		return fail(err)
	}
	if c.caps, err = cl.Capability(); err != nil {
		return fail(c.lost(err))
	}
	c.identify()
	c.g.expect(0)
	return c, nil
}

// settled marks the point up to which news is old.
var settled client.Update = &client.StatusUpdate{}

// settle forgets the news so far: the answer to opening a folder is none.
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

// listen drains what the server says on its own; a full channel would block
// the connection.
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
			switch u := u.(type) {
			case *client.StatusUpdate:
				if u.Status != nil && u.Status.Type == imap.StatusRespBye {
					select {
					case c.bye <- u.Status.Info:
					default:
					}
				}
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

// lost explains an error of the line, with the goodbye of the server if it
// said one.
func (c *Conn) lost(err error) error {
	if err == nil {
		return nil
	}
	select {
	case s := <-c.bye:
		return fmt.Errorf("%w: it closed the connection: %s", ErrBusy, clipLine(s))
	default:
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

// StatusError is a "no" of the server to a command.
type StatusError struct {
	Code string
	Info string
}

func (e *StatusError) Error() string { return "the mail server says: " + e.Info }

// run executes a command. A "no" is a *StatusError, a broken line is
// ErrUnreachable or ErrBusy.
func (c *Conn) run(cmd imap.Commander, h responses.Handler) (*imap.StatusResp, error) {
	c.g.expect(silence)
	defer c.g.expect(0)
	st, err := c.c.Execute(cmd, h)
	if err != nil {
		if c.dead() {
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

func (c *Conn) dead() bool {
	select {
	case <-c.c.LoggedOut():
		return true
	default:
		return c.c.State() == imap.LogoutState
	}
}

// Has reports whether the server knows an extension.
func (c *Conn) Has(name string) bool { return c.caps[name] }

func (c *Conn) signIn(a Account) error {
	user := a.User
	if user == "" {
		user = a.Address
	}
	caps, err := c.c.Capability()
	if err != nil {
		return c.lost(err)
	}
	var st *imap.StatusResp
	var auth sasl.Client
	var bearer *xoauth2
	switch {
	case a.Token != "":
		bearer = &xoauth2{user: user, token: a.Token}
		auth = bearer
	case caps["LOGINDISABLED"] && caps["AUTH=PLAIN"]:
		auth = sasl.NewPlainClient("", user, a.Password)
	case caps["LOGINDISABLED"]:
		return fmt.Errorf("%w: it does not take a password on this connection", ErrSignIn)
	}
	if auth == nil {
		st, err = c.run(&commands.Login{Username: user, Password: a.Password}, nil)
	} else {
		mech, ir, _ := auth.Start()
		cmd := &commands.Authenticate{Mechanism: mech}
		res := &responses.Authenticate{Mechanism: auth, RepliesCh: make(chan []byte, 10)}
		if caps["SASL-IR"] {
			cmd.InitialResponse = ir
		} else {
			res.InitialResponse = ir
		}
		st, err = c.run(cmd, res)
	}
	if err != nil {
		var no *StatusError
		if errors.As(err, &no) {
			if temporary(no) {
				return fmt.Errorf("%w: %s", ErrBusy, no.Info)
			}
			return fmt.Errorf("%w: %s", ErrSignIn, no.Info)
		}
		return err
	}
	_ = st
	c.c.SetState(imap.AuthenticatedState, nil)
	return nil
}

// temporary tells a refusal that passes by itself from a wrong password.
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

// identify tells the server who we are; some want it before a folder opens.
func (c *Conn) identify() {
	if c.caps["ID"] {
		_, _ = c.run(&imap.Command{Name: "ID", Arguments: []any{[]any{"name", "Acorn"}}}, nil)
	}
}

// Close signs out.
func (c *Conn) Close() {
	if !c.dead() {
		c.g.expect(5 * time.Second)
		_ = c.c.Logout()
	}
	c.stop()
	c.g.Conn.Close()
}

// Noop asks for news on servers without IDLE and keeps the line open.
func (c *Conn) Noop() error {
	_, err := c.run(&commands.Noop{}, nil)
	return err
}

// News is signalled when the server told about a change in the open folder.
func (c *Conn) News() <-chan struct{} { return c.news }

// Idle waits until the server has news, stop is closed or the round is over
// (then it returns nil and the caller goes on). It needs an open folder.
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
		st, err := c.c.Execute(&commands.Idle{}, &responses.Idle{Stop: end, RepliesCh: make(chan []byte, 10)})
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

// --- folders ---

// Roles of folders.
const (
	RoleInbox   = "inbox"
	RoleSent    = "sent"
	RoleDrafts  = "drafts"
	RoleArchive = "archive"
	RoleJunk    = "junk"
	RoleTrash   = "trash"
	RoleAll     = "all"
)

// Folder is a folder of a mailbox.
type Folder struct {
	Name  string
	Delim string
	Role  string
	// Virtual folders show mail of other folders again (Gmail: Starred).
	Virtual bool
}

var roleAttrs = map[string]string{"\\sent": RoleSent, "\\drafts": RoleDrafts, "\\archive": RoleArchive, "\\junk": RoleJunk, "\\trash": RoleTrash, "\\all": RoleAll}

// roleNames are the names providers use when they do not say what a folder is.
var roleNames = map[string]string{
	"sent": RoleSent, "sent items": RoleSent, "sent messages": RoleSent, "sent mail": RoleSent, "gesendet": RoleSent, "gesendete objekte": RoleSent,
	"gesendete elemente": RoleSent, "gesendete nachrichten": RoleSent, "envoyés": RoleSent, "messages envoyés": RoleSent, "enviados": RoleSent, "inviata": RoleSent, "posta inviata": RoleSent,
	"drafts": RoleDrafts, "draft": RoleDrafts, "entwürfe": RoleDrafts, "entwurf": RoleDrafts, "brouillons": RoleDrafts, "borradores": RoleDrafts, "bozze": RoleDrafts,
	"archive": RoleArchive, "archiv": RoleArchive, "archives": RoleArchive, "archivo": RoleArchive, "archivio": RoleArchive,
	"junk": RoleJunk, "spam": RoleJunk, "junk e-mail": RoleJunk, "junk email": RoleJunk, "bulk mail": RoleJunk, "spamverdacht": RoleJunk, "junk-e-mail": RoleJunk, "unerwünscht": RoleJunk, "courrier indésirable": RoleJunk,
	"trash": RoleTrash, "deleted": RoleTrash, "deleted items": RoleTrash, "deleted messages": RoleTrash, "papierkorb": RoleTrash, "gelöscht": RoleTrash, "gelöschte objekte": RoleTrash, "gelöschte elemente": RoleTrash, "corbeille": RoleTrash, "papelera": RoleTrash, "cestino": RoleTrash,
}

// Folders lists the folders that can be opened, the inbox first.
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
	// Names only count where the server gave no attribute, and first the
	// folders at the top.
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

// Create makes a folder. A folder that is already there is fine.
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

// Status is the state of a folder.
type Status struct {
	Validity uint32
	UIDNext  uint32 // 0 when the server does not tell
	Messages uint32
}

// Status asks for the state of a folder without opening it.
func (c *Conn) Status(folder string) (Status, error) {
	res := &responses.Status{Mailbox: new(imap.MailboxStatus)}
	_, err := c.run(&commands.Status{Mailbox: folder, Items: []imap.StatusItem{imap.StatusMessages, imap.StatusUidNext, imap.StatusUidValidity}}, res)
	if err != nil {
		return Status{}, folderErr(folder, err)
	}
	m := res.Mailbox
	return Status{Validity: m.UidValidity, UIDNext: m.UidNext, Messages: m.Messages}, nil
}

func folderErr(folder string, err error) error {
	var no *StatusError
	if errors.As(err, &no) && !temporary(no) {
		return fmt.Errorf("%w: %q (%s)", ErrNoFolder, folder, no.Info)
	}
	return err
}

// Open opens a folder, for writing only when something is to be changed.
// It asks again also when the folder is open, to get its present state.
func (c *Conn) Open(folder string, write bool) (Status, error) {
	if folder == "" {
		folder = "INBOX"
	}
	c.open = ""
	c.g.expect(silence)
	defer c.g.expect(0)
	st, err := c.c.Select(folder, !write)
	if err != nil {
		if c.dead() {
			return Status{}, c.lost(err)
		}
		return Status{}, fmt.Errorf("%w: %q (%s)", ErrNoFolder, folder, clipLine(err.Error()))
	}
	c.open, c.write, c.st = folder, write && !st.ReadOnly, st
	c.settle()
	return Status{Validity: st.UidValidity, UIDNext: st.UidNext, Messages: st.Messages}, nil
}

// Current is the folder that is open.
func (c *Conn) Current() string { return c.open }

// Writable reports whether the open folder can be changed.
func (c *Conn) Writable() bool { return c.write }

type searchRes struct{ ids []uint32 }

func (r *searchRes) Handle(resp imap.Resp) error {
	name, fields, ok := imap.ParseNamedResp(resp)
	if !ok || name != "SEARCH" {
		return responses.ErrUnhandled
	}
	for _, f := range fields { // several answers add up
		if id, err := imap.ParseNumber(f); err == nil {
			r.ids = append(r.ids, id)
		}
	}
	return nil
}

// Search returns the uids that match, in order.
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
		return try("") // every server can do this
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

// fetch runs a FETCH and hands every answer to f. An answer that cannot be
// read ends it with an error, but the connection stays usable.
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

// Flags returns the flags of the mails from uid on.
func (c *Conn) Flags(from uint32) (map[uint32][]string, error) {
	set := new(imap.SeqSet)
	set.AddRange(max(from, 1), 0)
	out := map[uint32][]string{}
	err := c.fetch(set, []imap.FetchItem{imap.FetchUid, imap.FetchFlags}, func(m *imap.Message) {
		if m.Uid >= from { // "n:*" always holds the last mail
			out[m.Uid] = m.Flags
		}
	})
	return out, err
}

// --- changes ---

// Append puts a mail into a folder and returns its uid when the server tells.
func (c *Conn) Append(folder string, flags []string, at time.Time, raw []byte) (uint32, error) {
	st, err := c.run(&commands.Append{Mailbox: folder, Flags: flags, Date: at, Message: newLiteral(raw)}, nil)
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

type literal struct {
	*strings.Reader
	n int
}

func newLiteral(b []byte) *literal { return &literal{strings.NewReader(string(b)), len(b)} }

func (l *literal) Len() int { return l.Reader.Len() }

// SetFlag adds or removes a flag in the open folder.
func (c *Conn) SetFlag(uids []uint32, flag string, on bool) error {
	op := imap.FlagsOp(imap.AddFlags)
	if !on {
		op = imap.RemoveFlags
	}
	_, err := c.run(&commands.Uid{Cmd: &commands.Store{SeqSet: uidSet(uids), Item: imap.FormatFlagsOp(op, true), Value: []any{imap.RawString(flag)}}}, nil)
	return err
}

// ErrLeftBehind: the mails are in the new folder, but the server gives no
// safe way to take only them out of the old one. They are marked there.
var ErrLeftBehind = errors.New("the mails were copied, and the old ones are only marked as deleted")

// Move moves mails of the open folder. It never removes a mail that has no
// copy in the new folder, and no other mail.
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

// xoauth2 is the sign-in with a token (Microsoft).
type xoauth2 struct {
	user, token string
	failed      string
}

func (x *xoauth2) Start() (string, []byte, error) {
	return "XOAUTH2", []byte("user=" + x.user + "\x01auth=Bearer " + x.token + "\x01\x01"), nil
}

// Next answers the error details with an empty line; the "no" follows.
func (x *xoauth2) Next(challenge []byte) ([]byte, error) {
	x.failed = string(challenge)
	return []byte{}, nil
}
