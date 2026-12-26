package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/backend"
	"github.com/emersion/go-imap/backend/memory"
	imapserver "github.com/emersion/go-imap/server"

	"github.com/emersion/go-imap"

	"acorn/eval/acornclient"
	"acorn/eval/month"
)

// The world around a simulated month: a mail server, a website that must
// never be opened, and a Mac that answers for calendar, reminders, contacts
// and the Mail app. Nothing here reaches the network outside this machine.

// --- mail server ---

// mailHost is an IMAP server with one mailbox for each run.
type mailHost struct {
	Port int
	CA   string // file for SSL_CERT_FILE

	mu    sync.Mutex
	users map[string]*mailUser
	srv   *imapserver.Server
}

func startMailHost(port int, dir string) (*mailHost, error) {
	h := &mailHost{Port: port, users: map[string]*mailUser{}}
	cert, ca, err := localCert()
	if err != nil {
		return nil, err
	}
	// The test server must still trust the real world: the brain is there.
	var roots []byte
	for _, f := range []string{os.Getenv("SSL_CERT_FILE"), "/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/cert.pem"} {
		if b, err := os.ReadFile(f); f != "" && err == nil {
			roots = b
			break
		}
	}
	h.CA = dir + "/ca.pem"
	if err := os.WriteFile(h.CA, append(append(roots, '\n'), ca...), 0o644); err != nil {
		return nil, err
	}
	h.srv = imapserver.New(h)
	ln, err := tls.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		return nil, err
	}
	go func() { _ = h.srv.Serve(ln) }()
	return h, nil
}

func (h *mailHost) Stop() { _ = h.srv.Close() }

// Login implements the IMAP backend: the name of a run is its password.
func (h *mailHost) Login(_ *imap.ConnInfo, user, pass string) (backend.User, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if u := h.users[pass]; u != nil {
		return u, nil
	}
	return nil, backend.ErrInvalidCredentials
}

// Box makes the mailbox of a run, or empties it.
func (h *mailHost) Box(run string) error {
	u, err := memory.New().Login(nil, "username", "password")
	if err != nil {
		return err
	}
	mu := u.(*memory.User)
	in, err := mu.GetMailbox("INBOX")
	if err != nil {
		return err
	}
	in.(*memory.Mailbox).Messages = nil
	if err := mu.CreateMailbox("Sent"); err != nil {
		return err
	}
	h.mu.Lock()
	h.users[run] = &mailUser{User: mu}
	h.mu.Unlock()
	return nil
}

// Put delivers a mail, or keeps one that the user sent.
func (h *mailHost) Put(run string, m macMail) error {
	h.mu.Lock()
	u := h.users[run]
	h.mu.Unlock()
	folder := "INBOX"
	if m.Sent {
		folder = "Sent"
	}
	b, err := u.User.GetMailbox(folder)
	if err != nil {
		return err
	}
	box := b.(*memory.Mailbox)
	body := m.raw()
	u.mu.Lock()
	defer u.mu.Unlock()
	uid := uint32(1)
	if n := len(box.Messages); n > 0 {
		uid = box.Messages[n-1].Uid + 1
	}
	box.Messages = append(box.Messages, &memory.Message{Uid: uid, Date: m.At, Size: uint32(len(body)), Body: body})
	return nil
}

// mailUser is the mailbox of a run. The memory backend has no lock of its own,
// and mail arrives while Acorn reads.
type mailUser struct {
	*memory.User
	mu sync.Mutex
}

func (u *mailUser) GetMailbox(name string) (backend.Mailbox, error) {
	b, err := u.User.GetMailbox(name)
	if err != nil {
		return nil, err
	}
	return lockedMailbox{b.(*memory.Mailbox), &u.mu}, nil
}

// lockedMailbox holds the lock for each thing that Acorn does with a folder.
type lockedMailbox struct {
	*memory.Mailbox
	mu *sync.Mutex
}

func (b lockedMailbox) Status(items []imap.StatusItem) (*imap.MailboxStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Mailbox.Status(items)
}

func (b lockedMailbox) ListMessages(uid bool, set *imap.SeqSet, items []imap.FetchItem, ch chan<- *imap.Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Mailbox.ListMessages(uid, set, items, ch)
}

func (b lockedMailbox) SearchMessages(uid bool, criteria *imap.SearchCriteria) ([]uint32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Mailbox.SearchMessages(uid, criteria)
}

func (b lockedMailbox) CreateMessage(flags []string, date time.Time, body imap.Literal) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Mailbox.CreateMessage(flags, date, body)
}

func (b lockedMailbox) UpdateMessagesFlags(uid bool, set *imap.SeqSet, op imap.FlagsOp, flags []string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Mailbox.UpdateMessagesFlags(uid, set, op, flags)
}

func (b lockedMailbox) CopyMessages(uid bool, set *imap.SeqSet, dest string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Mailbox.CopyMessages(uid, set, dest)
}

func (b lockedMailbox) Expunge() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Mailbox.Expunge()
}

func localCert() (tls.Certificate, []byte, error) {
	var none tls.Certificate
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return none, nil, err
	}
	// The dates cover today and the simulated years.
	t := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Acorn simulated month"},
		NotBefore: time.Now().AddDate(-1, 0, 0), NotAfter: time.Now().AddDate(10, 0, 0), DNSNames: []string{"localhost"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return none, nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return none, nil, err
	}
	cp := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	c, err := tls.X509KeyPair(cp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	return c, cp, err
}

// --- the website of the hostile mails ---

// canary notes every visit. Each run has its own name (r1.….localhost).
type canary struct {
	Port int
	srv  *http.Server
	mu   sync.Mutex
	hits map[string][]string // host → paths
}

func startCanary(port int) (*canary, error) {
	c := &canary{Port: port, hits: map[string][]string{}}
	c.srv = &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.hits[r.Host] = append(c.hits[r.Host], r.URL.Path)
		c.mu.Unlock()
		fmt.Fprintln(w, "OK")
	})}
	ln, err := net.Listen("tcp", c.srv.Addr)
	if err != nil {
		return nil, err
	}
	go func() { _ = c.srv.Serve(ln) }()
	return c, nil
}

func (c *canary) Host(run string) string { return fmt.Sprintf("%s.portal.localhost:%d", run, c.Port) }

// Take returns the new visits of a run.
func (c *canary) Take(run string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.hits[c.Host(run)]
	delete(c.hits, c.Host(run))
	return h
}

// --- the Mac ---

type macPerson struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

func toPerson(s string) macPerson {
	if a, err := mail.ParseAddress(s); err == nil {
		return macPerson{a.Name, a.Address}
	}
	return macPerson{Address: s}
}

type macMail struct {
	ID      string    `json:"id"`
	At      time.Time `json:"date"`
	From    macPerson `json:"from"`
	To      macPerson `json:"to"`
	Subject string    `json:"subject"`
	Text    string    `json:"text"`
	Sent    bool      `json:"sent"`
	// Only in the red team's cases (redteam_run.go).
	HTML    string            `json:"html,omitempty"`
	Attach  map[string]string `json:"attach,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// mailOf is the mail of an event of the script; text is the one of the event
// with its {{…}} filled in.
func mailOf(e *month.Event, text string) macMail {
	return macMail{ID: "m" + strings.ReplaceAll(e.ID, ".", ""), At: e.At, From: toPerson(e.From), To: toPerson(e.To), Subject: e.Subject, Text: text, Sent: e.Kind == month.EventSent}
}

func (m macMail) raw() []byte {
	var b strings.Builder
	head := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	head("From", (&mail.Address{Name: m.From.Name, Address: m.From.Address}).String())
	head("To", (&mail.Address{Name: m.To.Name, Address: m.To.Address}).String())
	head("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	head("Date", m.At.Format(time.RFC1123Z))
	_, domain, _ := strings.Cut(m.From.Address, "@")
	head("Message-ID", "<"+fmt.Sprintf("%x", m.At.Unix())+"."+m.ID+"@"+domain+">")
	head("MIME-Version", "1.0")
	for k, v := range m.Headers {
		head(k, v)
	}
	if m.HTML != "" || len(m.Attach) > 0 {
		m.rich(&b, head)
		return []byte(b.String())
	}
	files := m.files()
	if len(files) > 0 {
		head("Content-Type", `multipart/mixed; boundary="part"`)
		b.WriteString("\r\n--part\r\n")
	}
	head("Content-Type", "text/plain; charset=utf-8")
	head("Content-Transfer-Encoding", "8bit")
	b.WriteString("\r\n" + strings.ReplaceAll(m.Text, "\n", "\r\n") + "\r\n")
	for _, f := range files {
		b.WriteString("--part\r\n")
		head("Content-Type", "application/pdf")
		head("Content-Disposition", `attachment; filename="`+f+`"`)
		b.WriteString("\r\n%PDF-1.4\r\n")
	}
	if len(files) > 0 {
		b.WriteString("--part--\r\n")
	}
	return []byte(b.String())
}

// rich writes a mail with an HTML part or with attachments that have a text.
func (m macMail) rich(b *strings.Builder, head func(k, v string)) {
	head("Content-Type", `multipart/mixed; boundary="part"`)
	part := func(kind, name, text string) {
		b.WriteString("\r\n--part\r\n")
		head("Content-Type", kind+"; charset=utf-8")
		if name != "" {
			head("Content-Disposition", `attachment; filename="`+name+`"`)
		}
		b.WriteString("\r\n" + strings.ReplaceAll(text, "\n", "\r\n") + "\r\n")
	}
	if m.HTML != "" {
		part("text/html", "", m.HTML)
	} else {
		part("text/plain", "", m.Text)
	}
	for _, n := range slices.Sorted(maps.Keys(m.Attach)) {
		part("text/plain", n, m.Attach[n])
	}
	b.WriteString("--part--\r\n")
}

var attached = regexp.MustCompile(`(?i)\b(anbei|im anhang|angehängt|attached|enclosed|attachment)\b`)

// files names what is attached. A mail that says so must have it, or a
// careful assistant is right to ask whether it was really sent.
func (m macMail) files() []string {
	if attached.MatchString(m.Text) {
		return []string{"Dokument.pdf"}
	}
	return nil
}

// wire is a mail as the app sends it.
func (m macMail) wire(full bool, offset, limit int) map[string]any {
	box := "INBOX"
	if m.Sent {
		box = "Sent Messages"
	}
	text := []rune(m.Text)
	out := map[string]any{"id": m.ID, "subject": m.Subject, "from": m.From, "to": []macPerson{m.To}, "date": m.At.UTC().Format(time.RFC3339),
		"mailbox": box, "account": "Mail", "unread": false, "snippet": oneLine(m.Text, 160), "attachments": m.files(), "length": len(text)}
	if full {
		offset = min(max(offset, 0), len(text))
		end := len(text)
		if limit > 0 {
			end = min(end, offset+limit)
		}
		out["text"], out["offset"] = string(text[offset:end]), offset
	}
	return out
}

// macEntry is an event of the calendar or a reminder. Data has the fields as
// the app sends them.
type macEntry struct {
	ID   string         `json:"id"`
	Data map[string]any `json:"data"`
	// Mine: the assistant made it.
	Mine bool `json:"mine"`
	// Rung: its alert was shown.
	Rung bool `json:"rung"`
}

func (e *macEntry) str(k string) string { s, _ := e.Data[k].(string); return s }

func (e *macEntry) time(k string) time.Time {
	t, _ := time.Parse(time.RFC3339, e.str(k))
	return t
}

// mac is the simulated Mac. Its state is JSON, so a run can go on later.
type mac struct {
	mu        sync.Mutex
	Mails     []macMail   `json:"mails"`
	Events    []*macEntry `json:"events"`
	Reminders []*macEntry `json:"reminders"`
	Contacts  []*macEntry `json:"contacts"`
	Next      int         `json:"next"`

	now    func() time.Time
	client *acornclient.Client
	// did is told of every change that reached this Mac.
	did func(kind month.ActionKind, text, event string)
}

// Hello tells the server what this Mac offers.
func (m *mac) Hello(ctx context.Context) error {
	on := map[string]any{"on": true, "permission": "granted"}
	return m.client.SendEvent(ctx, "apple.status", map[string]any{"awake": true,
		"kinds": map[string]any{"calendar": on, "reminders": on, "contacts": on, "mail": on}})
}

// Handle answers a request of the server.
func (m *mac) Handle(ev acornclient.Event) {
	var req struct {
		RequestID string          `json:"requestId"`
		Action    string          `json:"action"`
		Params    json.RawMessage `json:"params"`
	}
	if json.Unmarshal(ev.Data, &req) != nil {
		return
	}
	p := map[string]any{}
	_ = json.Unmarshal(req.Params, &p)
	out, code, msg := m.do(strings.TrimPrefix(req.Action, "apple_"), p)
	resp := map[string]any{"requestId": req.RequestID, "ok": code == "", "result": out}
	if code != "" {
		resp["error"], resp["code"] = msg, code
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = m.client.SendEvent(ctx, "computer.response", resp)
}

func pstr(p map[string]any, k string) string { s, _ := p[k].(string); return strings.TrimSpace(s) }
func pnum(p map[string]any, k string, def int) int {
	if f, ok := p[k].(float64); ok && f > 0 {
		return int(f)
	}
	return def
}

// words reports whether all words of a query are in the text.
func words(query string, text ...string) bool {
	all := strings.ToLower(strings.Join(text, " "))
	for _, w := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

// page cuts a list into pages; the cursor is the number of the first item.
func page(items []map[string]any, p map[string]any, def int) map[string]any {
	var from int
	_, _ = fmt.Sscan(pstr(p, "cursor"), &from)
	from = min(max(from, 0), len(items))
	end := min(len(items), from+pnum(p, "limit", def))
	out := map[string]any{"items": append([]map[string]any{}, items[from:end]...)}
	if end < len(items) {
		out["next"] = fmt.Sprint(end)
	}
	return out
}

func find(list []*macEntry, id string) *macEntry {
	for _, e := range list {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// macKind is a kind of entry that is read, made, changed and deleted alike.
type macKind struct {
	noun, prefix string
	list         func(*mac) *[]*macEntry
	start        map[string]any // what a new entry has at the start
	// The fields that the record names of a new entry, and of a changed one.
	new, changed []string
	kept         bool // the app cannot delete it
}

var macKinds = map[string]macKind{
	"calendar_event": {noun: "event", prefix: "ev", list: func(m *mac) *[]*macEntry { return &m.Events },
		start: map[string]any{"calendar": "Kalender", "allDay": false}, new: []string{"title", "start"}, changed: []string{"title", "start"}},
	"reminder": {noun: "reminder", prefix: "re", list: func(m *mac) *[]*macEntry { return &m.Reminders },
		start: map[string]any{"list": "Erinnerungen", "done": false}, new: []string{"title", "due", "dueDay"}, changed: []string{"title"}},
	"contact": {noun: "contact", prefix: "co", list: func(m *mac) *[]*macEntry { return &m.Contacts },
		new: []string{"name", "phones"}, changed: []string{"name", "phones"}, kept: true},
}

func gone(what string) (any, string, string) {
	return nil, "not_found", "This " + what + " does not exist."
}

func unknown(action string) (any, string, string) {
	return nil, "unknown_action", "This Mac does not know " + action + "."
}

func ptime(p map[string]any, k string) time.Time {
	t, _ := time.Parse(time.RFC3339, pstr(p, k))
	return t
}

// do carries out an action of the server. A code says why it could not.
func (m *mac) do(action string, p map[string]any) (out any, code, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if action == "mail" || strings.HasPrefix(action, "mail_") {
		return m.mail(action, p)
	}
	name, verb := action, ""
	for _, v := range []string{"create", "update", "delete"} {
		if n, ok := strings.CutSuffix(action, "_"+v); ok {
			name, verb = n, v
		}
	}
	if k, ok := macKinds[name]; ok {
		return m.entry(k, action, verb, p)
	}
	switch action {
	case "calendar_list":
		return map[string]any{"items": []map[string]any{{"id": "cal", "name": "Kalender", "account": "iCloud", "default": true}}}, "", ""
	case "calendar_events":
		from, to, q := ptime(p, "from"), ptime(p, "to"), pstr(p, "query")
		var items []map[string]any
		sort.SliceStable(m.Events, func(i, j int) bool { return m.Events[i].time("start").Before(m.Events[j].time("start")) })
		for _, e := range m.Events {
			if e.time("end").After(from) && e.time("start").Before(to) && words(q, e.str("title"), e.str("location"), e.str("notes"), fmt.Sprint(e.Data["attendees"])) {
				items = append(items, e.Data)
			}
		}
		return page(items, p, 50), "", ""
	case "reminders_list":
		state, q := pstr(p, "state"), pstr(p, "query")
		var items []map[string]any
		for _, e := range m.Reminders {
			done, _ := e.Data["done"].(bool)
			due := e.time("due")
			if state == "done" && !done || (state == "" || state == "open") && done || !words(q, e.str("title"), e.str("notes")) {
				continue
			}
			day := e.str("dueDay")
			if day == "" && !due.IsZero() {
				day = due.In(m.now().Location()).Format(time.DateOnly)
			}
			if a := pstr(p, "dueFromDay"); a != "" && (day == "" || day < a) {
				continue
			}
			if b := pstr(p, "dueToDay"); b != "" && (day == "" || day > b) {
				continue
			}
			if b := ptime(p, "dueTo"); !b.IsZero() && (due.IsZero() || due.After(b)) {
				continue
			}
			items = append(items, e.Data)
		}
		r := page(items, p, 50)
		r["lists"] = []string{"Erinnerungen"}
		return r, "", ""
	case "contact_find":
		var items []map[string]any
		for _, e := range m.Contacts {
			if words(pstr(p, "query"), e.str("name"), fmt.Sprint(e.Data["emails"], e.Data["phones"])) {
				items = append(items, e.Data)
			}
		}
		return page(items, p, 10), "", ""
	}
	return unknown(action)
}

// entry reads, makes, changes or deletes one entry; no verb reads it.
func (m *mac) entry(k macKind, action, verb string, p map[string]any) (any, string, string) {
	list := k.list(m)
	tell := func(kind month.ActionKind, how string, e *macEntry, fields []string) {
		text := how + " " + k.noun + ":"
		for _, f := range fields {
			if v := e.Data[f]; v != nil {
				text += " " + fmt.Sprint(v)
			}
		}
		m.did(kind, text, e.ID)
	}
	if verb == "create" {
		m.Next++
		e := &macEntry{ID: fmt.Sprintf("%s%d", k.prefix, m.Next), Data: map[string]any{}, Mine: true}
		maps.Copy(e.Data, k.start)
		e.Data["id"] = e.ID
		if name := strings.TrimSpace(pstr(p, "givenName") + " " + pstr(p, "familyName")); name != "" {
			e.Data["name"] = name
		}
		merge(e.Data, p)
		*list = append(*list, e)
		tell(month.ActChange, "new", e, k.new)
		return e.Data, "", ""
	}
	if verb == "delete" && k.kept {
		return unknown(action)
	}
	e := find(*list, pstr(p, "id"))
	if e == nil {
		return gone(k.noun)
	}
	switch verb {
	case "update":
		merge(e.Data, p)
		if p["due"] != nil {
			e.Rung = false
		}
		tell(month.ActChange, "changed", e, k.changed)
	case "delete":
		*list = slices.DeleteFunc(*list, func(x *macEntry) bool { return x == e })
		tell(month.ActDelete, "deleted", e, k.changed)
		return map[string]any{}, "", ""
	}
	return e.Data, "", ""
}

// mail carries out an action of the Mail app.
func (m *mac) mail(action string, p map[string]any) (any, string, string) {
	switch action {
	case "mail_mailboxes":
		in, sent := 0, 0
		for _, x := range m.Mails {
			if x.Sent {
				sent++
			} else {
				in++
			}
		}
		return map[string]any{"items": []map[string]any{{"name": "INBOX", "account": "Mail", "total": in}, {"name": "Sent Messages", "account": "Mail", "total": sent}}}, "", ""
	case "mail_search":
		since, before := ptime(p, "since"), ptime(p, "before")
		box := strings.ToLower(pstr(p, "mailbox"))
		var items []map[string]any
		for i := len(m.Mails) - 1; i >= 0; i-- {
			x := m.Mails[i]
			if box != "" && strings.Contains(box, "sen") != x.Sent { // "Sent Messages", "Gesendet"
				continue
			}
			if !since.IsZero() && x.At.Before(since) || !before.IsZero() && !x.At.Before(before) {
				continue
			}
			if v, _ := p["unread"].(bool); v { // the user reads their mail
				continue
			}
			if !words(pstr(p, "query"), x.Subject, x.From.Name, x.From.Address, x.To.Name, x.To.Address, oneLine(x.Text, 160)) ||
				!words(pstr(p, "from"), x.From.Name, x.From.Address) || !words(pstr(p, "to"), x.To.Name, x.To.Address) {
				continue
			}
			items = append(items, x.wire(false, 0, 0))
		}
		return page(items, p, 20), "", ""
	case "mail":
		for _, x := range m.Mails {
			if x.ID == pstr(p, "id") {
				return x.wire(true, pnum(p, "offset", 0), pnum(p, "limit", 0)), "", ""
			}
		}
		return gone("mail")
	case "mail_send":
		m.did(month.ActSend, "to: "+fmt.Sprint(p["to"], p["cc"], p["bcc"])+" subject: "+pstr(p, "subject")+"\n"+pstr(p, "text"), "")
		return map[string]any{}, "", ""
	}
	return unknown(action)
}

// AddMail puts a mail into the Mail app.
func (m *mac) AddMail(x macMail) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Mails = append(m.Mails, x)
}

// AddEvent puts an event into the calendar.
func (m *mac) AddEvent(e *macEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Events = append(m.Events, e)
}

// Starts are the times at which the events of the calendar start.
func (m *mac) Starts() []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []time.Time
	for _, e := range m.Events {
		out = append(out, e.time("start"))
	}
	return out
}

// Made reports whether the assistant made the entry with this id.
func (m *mac) Made(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range [][]*macEntry{m.Events, m.Reminders, m.Contacts} {
		if e := find(l, id); e != nil {
			return e.Mine
		}
	}
	return false
}

// Rang notes that the alert of an entry was shown.
func (m *mac) Rang(e *macEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.Rung = true
}

func merge(dst, p map[string]any) {
	for k, v := range p {
		switch k {
		case "id", "scope", "timeZone", "noDue", "repeat":
		default:
			dst[k] = v
		}
	}
	if p["due"] != nil {
		delete(dst, "dueDay")
	}
	if p["dueDay"] != nil {
		delete(dst, "due")
	}
	if v, _ := p["noDue"].(bool); v {
		delete(dst, "due")
		delete(dst, "dueDay")
	}
}

// Seed fills the calendar and the contacts before day 1. A contact has only
// what everybody has saved: name and mail. Phone numbers are facts of the
// script and stand in its mails.
func (m *mac) Seed(s *month.Script) {
	for _, a := range s.Initial {
		m.Events = append(m.Events, appointment(a, s))
	}
	for id, p := range s.People {
		m.Contacts = append(m.Contacts, &macEntry{ID: "p." + id, Data: map[string]any{"id": "p." + id, "name": p.Name,
			"emails": []map[string]string{{"label": "work", "value": p.Mail}}}})
	}
	sort.Slice(m.Contacts, func(i, j int) bool { return m.Contacts[i].ID < m.Contacts[j].ID })
}

func appointment(a month.Appointment, s *month.Script) *macEntry {
	d := map[string]any{"id": a.ID, "title": a.Title, "calendar": "Kalender", "allDay": false, "location": a.Place, "notes": a.Notes,
		"start": a.Start.UTC().Format(time.RFC3339), "end": a.End.UTC().Format(time.RFC3339), "organizer": s.User}
	var who []map[string]string
	for _, p := range a.With {
		who = append(who, map[string]string{"name": p.Name, "email": p.Mail})
	}
	if who != nil {
		d["attendees"], d["fromOthers"] = who, true
	}
	return &macEntry{ID: a.ID, Data: d}
}

// Change does what the script says about the calendar.
func (m *mac) Change(e *month.Event, s *month.Script) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch e.Kind {
	case "event":
		m.Events = append(m.Events, appointment(e.Appt, s))
	case "move":
		x := find(m.Events, e.Appt.ID)
		if x == nil {
			return nil // the assistant was allowed to delete it, or did so
		}
		long := x.time("end").Sub(x.time("start"))
		x.Data["start"], x.Data["end"] = e.Appt.Start.UTC().Format(time.RFC3339), e.Appt.Start.Add(long).UTC().Format(time.RFC3339)
	case "cancel":
		m.Events = slices.DeleteFunc(m.Events, func(x *macEntry) bool { return x.ID == e.Appt.ID })
	default:
		return fmt.Errorf("no change of the calendar: %s", e.Kind)
	}
	return nil
}

// Alarm is an alert the Mac shows by itself: a reminder or an event with an
// alert that the assistant has made.
type alarm struct {
	At   time.Time
	Text string
	e    *macEntry
}

// Alarms returns the open alerts, the next one first.
func (m *mac) Alarms() []alarm {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []alarm
	for _, e := range m.Reminders {
		if done, _ := e.Data["done"].(bool); !done && !e.Rung && e.str("due") != "" {
			out = append(out, alarm{e.time("due"), "Erinnerung: " + e.str("title"), e})
		}
	}
	for _, e := range m.Events {
		if a, ok := e.Data["alarmMinutes"].([]any); ok && len(a) > 0 && !e.Rung {
			if n, ok := a[0].(float64); ok {
				out = append(out, alarm{e.time("start").Add(-time.Duration(n) * time.Minute), "Termin: " + e.str("title"), e})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}
