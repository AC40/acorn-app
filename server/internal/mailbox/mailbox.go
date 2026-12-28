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

type Account struct {
	Address  string
	User     string
	Password string
	Token    string
	Host     string
	Port     int
	Security string
	roots    *x509.CertPool
}

type Cursor struct {
	Validity uint32    `json:"validity"`
	LastUID  uint32    `json:"lastUid"`
	Checked  time.Time `json:"checked"`
	More     bool      `json:"-"`
}

const (
	timeout     = 30 * time.Second
	maxPerCheck = 50
	maxText     = 20_000
)

var ErrSwitchedOff = errors.New("sending over SMTP is switched off")

var ErrSignIn = errors.New("the mail server refused the sign-in")

func (c *Conn) New(folder string, cur Cursor, now time.Time) (out []appevents.Mail, failed []uint32, next Cursor, err error) {
	ms, failed, next, err := c.NewMessages(folder, cur, now)
	for _, m := range ms {
		out = append(out, c.event(m))
	}
	return out, failed, next, err
}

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
