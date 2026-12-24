package domain

import "time"

// How a mail account signs in.
const (
	MailAuthPassword  = "password"
	MailAuthMicrosoft = "microsoft"
)

// How the connection to a mail server is encrypted. "none" is only for
// servers on the same machine (tests).
const (
	MailTLS      = "tls"
	MailStartTLS = "starttls"
	MailPlain    = "none"
)

// Whether a mail account can send.
const (
	MailSendingUnknown = "" // moved over from a trigger, not tried yet, or not working yet
	MailSendingOn      = "on"
	MailSendingOff     = "off" // the user chose reading only
	// The user wants to send, but the organization has switched it off at
	// Microsoft. Acorn looks again from time to time.
	MailSendingBlocked = "blocked"
)

// MailServer is one server of a mail account.
type MailServer struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
}

// MailAccount is a mailbox of the user. Its password or token is not in here.
type MailAccount struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	// Name is what the user calls it ("Work"); empty = the address.
	Name string `json:"name,omitempty"`
	// FromName is the name in front of the address in mails that are sent.
	FromName string     `json:"fromName,omitempty"`
	User     string     `json:"user,omitempty"`
	Auth     string     `json:"auth"`
	IMAP     MailServer `json:"imap"`
	SMTP     MailServer `json:"smtp"`
	Sending  string     `json:"sending"`
	// BotIDs are the bots that may read the mailbox and ask to send from it.
	BotIDs    []string  `json:"botIds"`
	Hint      string    `json:"hint,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Login is the name for the sign-in.
func (a MailAccount) Login() string {
	if a.User != "" {
		return a.User
	}
	return a.Address
}

// Label names the account for people.
func (a MailAccount) Label() string {
	if a.Name != "" && a.Name != a.Address {
		return a.Name + " (" + a.Address + ")"
	}
	return a.Address
}

// States of a mail in the outbox.
const (
	MailSendingNow  = "sending"
	MailSent        = "sent"
	MailSendFailed  = "failed"  // certainly not sent
	MailSendUnknown = "unknown" // broke off at the end; it may have gone out
)

// OutgoingMail is one attempt to send a mail. It has no mail text.
type OutgoingMail struct {
	ID        string
	AccountID string
	BotID     string
	MessageID string
	// AskHash and SentHash tell the same mail again: as the bot asked for
	// it, and as the user approved it.
	AskHash    string
	SentHash   string
	Recipients []string
	Subject    string
	State      string
	Detail     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
