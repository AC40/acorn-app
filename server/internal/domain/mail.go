package domain

import "time"

const (
	MailAuthPassword  = "password"
	MailAuthMicrosoft = "microsoft"
)

const (
	MailTLS      = "tls"
	MailStartTLS = "starttls"
	MailPlain    = "none"
)

const (
	MailSendingUnknown = ""
	MailSendingOn      = "on"
	MailSendingOff     = "off"
	MailSendingBlocked = "blocked"
)

type MailServer struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
}

type MailAccount struct {
	ID        string     `json:"id"`
	Address   string     `json:"address"`
	Name      string     `json:"name,omitempty"`
	FromName  string     `json:"fromName,omitempty"`
	User      string     `json:"user,omitempty"`
	Auth      string     `json:"auth"`
	IMAP      MailServer `json:"imap"`
	SMTP      MailServer `json:"smtp"`
	Sending   string     `json:"sending"`
	BotIDs    []string   `json:"botIds"`
	Hint      string     `json:"hint,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

func (a MailAccount) Login() string {
	if a.User != "" {
		return a.User
	}
	return a.Address
}

func (a MailAccount) Label() string {
	if a.Name != "" && a.Name != a.Address {
		return a.Name + " (" + a.Address + ")"
	}
	return a.Address
}

const (
	MailSendingNow  = "sending"
	MailSent        = "sent"
	MailSendFailed  = "failed"
	MailSendUnknown = "unknown"
)

type OutgoingMail struct {
	ID         string
	AccountID  string
	BotID      string
	MessageID  string
	AskHash    string
	SentHash   string
	Recipients []string
	Subject    string
	State      string
	Detail     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
