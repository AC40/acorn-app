package mailbox

import (
	"strings"

	"acorn/internal/domain"
)

// Provider is a mail service whose settings Acorn knows.
type Provider struct {
	Name string `json:"name"`
	Host string `json:"host"`
	// PasswordURL is where the user makes an app password; empty when the
	// normal password works.
	PasswordURL string `json:"passwordUrl,omitempty"`
	// Note says what else the user has to do there.
	Note string `json:"note,omitempty"`
	// Steps lead to the app password, one short line each.
	Steps []string `json:"steps,omitempty"`
	// Unsupported says why this service cannot be read with a password.
	Unsupported string `json:"unsupported,omitempty"`
	// Auth is "microsoft" for a sign-in in the browser; empty = password.
	Auth string `json:"auth,omitempty"`

	imap, smtp domain.MailServer
	// local: the sign-in may want the name without the domain.
	local   bool
	domains []string
	mx      []string // ends of the mail exchangers of own domains
}

// Outgoing is the server for sending.
func (p Provider) Outgoing() domain.MailServer { return p.smtp }

// Incoming is the server for reading.
func (p Provider) Incoming() domain.MailServer {
	if p.imap.Host == "" && p.Host != "" {
		return domain.MailServer{Host: p.Host, Port: 993, Security: domain.MailTLS}
	}
	return p.imap
}

func tlsAt(host string) domain.MailServer {
	return domain.MailServer{Host: host, Port: 465, Security: domain.MailTLS}
}
func startAt(host string) domain.MailServer {
	return domain.MailServer{Host: host, Port: 587, Security: domain.MailStartTLS}
}

const outlookSettings = "In the settings of Outlook.com, under Mail > Forwarding and IMAP, let devices and apps use IMAP."

var providers = []Provider{
	{Name: "Gmail", Host: "imap.gmail.com", smtp: tlsAt("smtp.gmail.com"), PasswordURL: "https://myaccount.google.com/apppasswords",
		Note:    "Google asks for 2-step verification first.",
		Steps:   []string{"Turn on 2-Step Verification in your Google account, if it is off.", "Open the page for app passwords, enter “Acorn” and choose Create.", "Copy the 16 letters and paste them here."},
		domains: []string{"gmail.com", "googlemail.com"}, mx: []string{"google.com", "googlemail.com"}},
	{Name: "iCloud Mail", Host: "imap.mail.me.com", smtp: startAt("smtp.mail.me.com"), PasswordURL: "https://account.apple.com/account/manage",
		Note:  "Choose App-Specific Passwords.",
		Steps: []string{"Open your Apple Account page and sign in.", "Choose App-Specific Passwords, then add one with the name “Acorn”.", "Copy the password and paste it here."},
		local: true, domains: []string{"icloud.com", "me.com", "mac.com"}, mx: []string{"mail.icloud.com"}},
	{Name: "Yahoo Mail", Host: "imap.mail.yahoo.com", smtp: tlsAt("smtp.mail.yahoo.com"), PasswordURL: "https://login.yahoo.com/account/security",
		Note: "Choose Generate app password.", domains: []string{"yahoo.com", "yahoo.de", "yahoo.co.uk", "yahoo.fr", "yahoo.it", "yahoo.es", "ymail.com", "rocketmail.com"}, mx: []string{"yahoodns.net"}},
	{Name: "AOL Mail", Host: "imap.aol.com", smtp: tlsAt("smtp.aol.com"), PasswordURL: "https://login.aol.com/account/security",
		Note: "Choose Generate app password.", domains: []string{"aol.com", "aol.de"}},
	{Name: "Fastmail", Host: "imap.fastmail.com", smtp: tlsAt("smtp.fastmail.com"), PasswordURL: "https://app.fastmail.com/settings/security/apppasswords",
		domains: []string{"fastmail.com", "fastmail.fm"}, mx: []string{"messagingengine.com"}},
	{Name: "GMX", Host: "imap.gmx.net", smtp: tlsAt("mail.gmx.net"), Note: "Allow POP3 and IMAP in the settings of GMX first.",
		domains: []string{"gmx.de", "gmx.net", "gmx.at", "gmx.ch"}},
	{Name: "GMX", Host: "imap.gmx.com", smtp: tlsAt("mail.gmx.com"), Note: "Allow POP3 and IMAP in the settings of GMX first.",
		domains: []string{"gmx.com", "gmx.us", "gmx.co.uk"}},
	{Name: "WEB.DE", Host: "imap.web.de", smtp: startAt("smtp.web.de"), Note: "Allow POP3 and IMAP in the settings of WEB.DE first.", domains: []string{"web.de"}},
	{Name: "T-Online", Host: "secureimap.t-online.de", smtp: tlsAt("securesmtp.t-online.de"), Note: "Use the password for email programs, not the one of your login.",
		domains: []string{"t-online.de", "magenta.de"}},
	{Name: "Zoho Mail", Host: "imap.zoho.com", smtp: tlsAt("smtp.zoho.com"), Note: "Turn on IMAP in the settings of Zoho Mail first.", domains: []string{"zoho.com", "zohomail.com"}, mx: []string{"zoho.com"}},
	{Name: "Zoho Mail", Host: "imap.zoho.eu", smtp: tlsAt("smtp.zoho.eu"), Note: "Turn on IMAP in the settings of Zoho Mail first.", domains: []string{"zoho.eu", "zohomail.eu"}, mx: []string{"zoho.eu"}},
	{Name: "mailbox.org", Host: "imap.mailbox.org", smtp: tlsAt("smtp.mailbox.org"), domains: []string{"mailbox.org"}, mx: []string{"mailbox.org"}},
	{Name: "Posteo", Host: "posteo.de", smtp: tlsAt("posteo.de"), domains: []string{"posteo.de", "posteo.net"}, mx: []string{"posteo.de"}},
	{Name: "IONOS", Host: "imap.ionos.de", smtp: tlsAt("smtp.ionos.de"), Note: "Use the password of the mailbox, not the one of your IONOS login.", mx: []string{"kundenserver.de", "ionos.de"}},
	{Name: "STRATO", Host: "imap.strato.de", smtp: tlsAt("smtp.strato.de"), Note: "Use the password of the mailbox, not the one of your STRATO login.", mx: []string{"rzone.de"}},
	{Name: "Outlook.com", Host: "outlook.office365.com", smtp: startAt("smtp-mail.outlook.com"), Auth: domain.MailAuthMicrosoft, Note: outlookSettings,
		domains: []string{"outlook.com", "outlook.de", "hotmail.com", "hotmail.de", "live.com", "live.de", "msn.com", "hotmail.co.uk", "hotmail.fr", "outlook.fr"}},
	{Name: "Microsoft 365", Host: "outlook.office365.com", smtp: startAt("smtp.office365.com"), Auth: domain.MailAuthMicrosoft,
		mx: []string{"mail.protection.outlook.com", "mx.microsoft"}},
	{Name: "Proton Mail", Unsupported: "Proton encrypts this mailbox so that only its own programs can read it. Forward the mail to another mailbox and use that one.",
		domains: []string{"proton.me", "protonmail.com", "pm.me"}, mx: []string{"protonmail.ch"}},
}

func domainOf(address string) string {
	s := strings.ToLower(strings.TrimSpace(address))
	return s[strings.LastIndexByte(s, '@')+1:]
}

// Guess returns the settings for an address. known is false when the host is
// only a guess from the domain.
func Guess(address string) (p Provider, known bool) {
	d := domainOf(address)
	for _, p := range providers {
		for _, x := range p.domains {
			if x == d {
				return p, true
			}
		}
	}
	if d == "" || !strings.Contains(address, "@") {
		return Provider{}, false
	}
	return Provider{Name: d, Host: "imap." + d}, false
}

// byMX finds the provider behind the mail exchanger of an own domain.
func byMX(host string) (Provider, bool) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, p := range providers {
		for _, x := range p.mx {
			if host == x || strings.HasSuffix(host, "."+x) {
				return p, true
			}
		}
	}
	return Provider{}, false
}

// LocalLogin reports that a provider may want the name without the domain.
func (p Provider) LocalLogin() bool { return p.local }

// ByHost finds the provider of an IMAP server.
func ByHost(host string) (Provider, bool) {
	for _, p := range providers {
		if p.Host != "" && strings.EqualFold(p.Host, host) {
			return p, true
		}
	}
	return Provider{}, false
}
