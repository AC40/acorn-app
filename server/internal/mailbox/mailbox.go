// Package mailbox talks to mail servers: it finds them, reads mail over IMAP,
// moves it, and sends over SMTP. Reading never marks a mail as read.
package mailbox

import (
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/appevents"
)

// Account says how to reach a mailbox.
type Account struct {
	Address  string // the user's address; also the login when User is empty
	User     string
	Password string
	Token    string // signs in with XOAUTH2 instead of the password
	Host     string // "" = guessed from the address
	Port     int    // 0 = 993
	Security string // "tls", "starttls" or "none"; "" = by the port
	// roots check the certificate of the server; nil = those of the system.
	roots *x509.CertPool
}

// Cursor is how far a folder was read. The zero value means "not yet": the
// first check then only takes the present end of the folder.
type Cursor struct {
	Validity uint32    `json:"validity"`
	LastUID  uint32    `json:"lastUid"`
	Checked  time.Time `json:"checked"`
	// More: the folder has newer mail that the check left for the next one.
	More bool `json:"-"`
}

const (
	timeout = 30 * time.Second
	// maxPerCheck bounds one check; the rest comes with the next one.
	maxPerCheck = 50
	maxText     = 20_000
)

// ErrSwitchedOff: Microsoft took the sign-in, but the organization does not
// allow sending over SMTP for this mailbox. It is an ErrSignIn as well.
var ErrSwitchedOff = errors.New("sending over SMTP is switched off")

// ErrSignIn: the server refused the name or the password.
var ErrSignIn = errors.New("the mail server refused the sign-in")

// New is NewMessages for triggers.
func (c *Conn) New(folder string, cur Cursor, now time.Time) (out []appevents.Mail, failed []uint32, next Cursor, err error) {
	ms, failed, next, err := c.NewMessages(folder, cur, now)
	for _, m := range ms {
		out = append(out, c.event(m))
	}
	return out, failed, next, err
}

// NewMessages returns the mail that came into folder after cur, oldest first,
// and the cursor for the next check. The cursor goes past the mails that the
// server cannot hand over; failed has their uids.
func (c *Conn) NewMessages(folder string, cur Cursor, now time.Time) (out []Message, failed []uint32, next Cursor, err error) {
	st, err := c.Open(folder, false)
	if err != nil {
		return nil, nil, cur, err
	}
	fresh := Cursor{Validity: st.Validity, Checked: now}
	if st.UIDNext > 0 {
		fresh.LastUID = st.UIDNext - 1
	}
	if cur.Checked.IsZero() {
		return nil, nil, fresh, nil
	}
	next = cur
	crit := imap.NewSearchCriteria()
	same := cur.Validity == st.Validity
	if same {
		if st.UIDNext > 0 && st.UIDNext <= cur.LastUID+1 {
			next.Checked, next.More = now, false
			return nil, nil, next, nil
		}
		crit.Uid = new(imap.SeqSet)
		crit.Uid.AddRange(cur.LastUID+1, 0)
	} else {
		// The server numbers the folder anew. What came since the last
		// check is found by its time.
		crit.Since = cur.Checked.Add(-24 * time.Hour)
	}
	uids, err := c.Search(crit)
	if err != nil {
		return nil, nil, cur, err
	}
	if same { // "n:*" always holds the last mail, also when it is older
		uids = slices.DeleteFunc(uids, func(u uint32) bool { return u <= cur.LastUID })
	}
	if next.More = len(uids) > maxPerCheck && same; next.More {
		uids = uids[:maxPerCheck]
	}
	ms, failed, err := c.Messages(uids)
	if err != nil {
		return nil, nil, cur, err
	}
	for _, m := range ms {
		// Mail servers keep whole seconds. A mail of that second can come
		// a second time; its ID tells.
		if same || !m.At.Before(cur.Checked.Truncate(time.Second)) {
			out = append(out, m)
		}
	}
	if next.More {
		next.LastUID, next.Checked = uids[len(uids)-1], now
		return out, failed, next, nil
	}
	if len(uids) > 0 {
		fresh.LastUID = max(fresh.LastUID, uids[len(uids)-1])
	}
	return out, failed, fresh, nil
}

func (c *Conn) event(m Message) appevents.Mail {
	e := m.Event(c.open)
	if e.ID == "" {
		e.ID = fmt.Sprintf("%s/%d", c.open, m.UID)
	}
	return e
}

// Recent returns the newest n mails of a folder, newest first, to show the
// user what a trigger would have met.
func (c *Conn) Recent(folder string, n int) ([]appevents.Mail, error) {
	st, err := c.Open(folder, false)
	if err != nil || st.Messages == 0 {
		return nil, err
	}
	crit := imap.NewSearchCriteria()
	crit.SeqNum = new(imap.SeqSet)
	crit.SeqNum.AddRange(max(st.Messages, uint32(n))-uint32(n)+1, st.Messages)
	uids, err := c.Search(crit)
	if err != nil {
		return nil, err
	}
	ms, _, err := c.Messages(uids)
	var out []appevents.Mail
	for _, m := range slices.Backward(ms) {
		out = append(out, c.event(m))
	}
	return out, err
}

// server returns how the mailbox is reached.
func (a Account) server() (host string, port int, security string) {
	host, port, security = a.Host, a.Port, a.Security
	if host == "" {
		p, _ := Guess(a.Address)
		host = p.Host
	}
	switch {
	case security == "" && port == 143:
		security = "starttls"
	case security == "":
		security = "tls"
	}
	if port == 0 {
		port = 993
	}
	return host, port, security
}

func clip(s string) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if r := []rune(s); len(r) > maxText {
		return string(r[:maxText]) + "\n\n[The rest of the mail was cut off.]"
	}
	return s
}
