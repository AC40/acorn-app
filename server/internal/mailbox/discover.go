package mailbox

import (
	"context"
	"crypto/x509"
	"encoding/xml"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/idna"

	"acorn/internal/domain"
)

// Setup is how an address can be reached.
type Setup struct {
	Provider Provider
	IMAP     domain.MailServer
	SMTP     domain.MailServer
	// From says where it was found: "provider", "domain" (the domain names
	// its provider or its servers), "probe" (a server answered), or "" when
	// nothing was found and the hosts are only a guess.
	From string
	// User is set when the domain says that the login is not the address.
	User string
}

// Finder looks for the mail servers of an address. It only asks the DNS and
// servers of the domain itself, no third party.
type Finder struct {
	MX    func(ctx context.Context, name string) ([]*net.MX, error)
	SRV   func(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	HTTP  *http.Client
	Probe func(ctx context.Context, s domain.MailServer) bool
}

// NewFinder returns a finder for the internet.
func NewFinder() *Finder {
	return &Finder{MX: net.DefaultResolver.LookupMX, SRV: net.DefaultResolver.LookupSRV,
		Probe: func(ctx context.Context, s domain.MailServer) bool { return answers(ctx, s, nil) },
		HTTP: &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" || len(via) > 3 {
				return http.ErrUseLastResponse
			}
			return nil
		}}}
}

// answers reports whether a server speaks TLS with a valid certificate. With
// STARTTLS it must be a server for sending: only those are probed that way.
func answers(ctx context.Context, s domain.MailServer, roots *x509.CertPool) bool {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if s.Security == domain.MailStartTLS {
		c, err := greetSMTP(ctx, Account{Host: s.Host, Port: s.Port, roots: roots}, s.Security)
		if err != nil {
			return false
		}
		c.quit()
		return true
	}
	nc, _, err := connect(ctx, s.Host, s.Port, s.Security, roots)
	if err != nil {
		return false
	}
	nc.Close()
	return true
}

// Find looks for the servers of an address.
func (f *Finder) Find(ctx context.Context, address string) Setup {
	if p, known := Guess(address); known {
		return Setup{Provider: p, IMAP: p.Incoming(), SMTP: p.Outgoing(), From: "provider"}
	}
	d, err := idna.Lookup.ToASCII(domainOf(address))
	if err != nil || !strings.Contains(d, ".") {
		return Setup{Provider: Provider{Name: domainOf(address)}}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var mx []*net.MX
	var auto, srv Setup
	var autoOK, srvOK bool
	wait := make(chan struct{}, 3)
	go func() { mx, _ = f.MX(ctx, d); wait <- struct{}{} }()
	go func() { auto, autoOK = f.autoconfig(ctx, d, address); wait <- struct{}{} }()
	go func() { srv, srvOK = f.srv(ctx, d); wait <- struct{}{} }()
	for range 3 {
		<-wait
	}
	for _, m := range mx {
		if p, ok := byMX(m.Host); ok {
			return Setup{Provider: p, IMAP: p.Incoming(), SMTP: p.Outgoing(), From: "domain"}
		}
	}
	if autoOK {
		return auto
	}
	if srvOK {
		return srv
	}
	hosts := func(first string) []string {
		l := []string{first + "." + d, "mail." + d}
		if len(mx) > 0 {
			l = append(l, strings.TrimSuffix(strings.ToLower(mx[0].Host), "."))
		}
		return append(l, d)
	}
	out := Setup{Provider: Provider{Name: d}}
	var in, sm []domain.MailServer
	for _, h := range hosts("imap") {
		in = append(in, domain.MailServer{Host: h, Port: 993, Security: domain.MailTLS})
	}
	for _, h := range hosts("smtp") {
		sm = append(sm, tlsAt(h))
	}
	for _, h := range hosts("smtp") {
		sm = append(sm, startAt(h))
	}
	i, s := f.first(ctx, in), make(chan domain.MailServer, 1)
	go func() { s <- f.first(ctx, sm) }()
	out.IMAP, out.SMTP = i, <-s
	if out.IMAP.Host != "" {
		out.From = "probe"
	} else {
		out.IMAP = in[0]
	}
	if out.SMTP.Host == "" {
		out.SMTP = sm[0]
	}
	return out
}

// first tries all at once and takes the earliest of the list that answers.
func (f *Finder) first(ctx context.Context, list []domain.MailServer) domain.MailServer {
	ok := make([]chan bool, len(list))
	for i, s := range list {
		ok[i] = make(chan bool, 1)
		go func() { ok[i] <- f.Probe(ctx, s) }()
	}
	for i, s := range list {
		if <-ok[i] {
			return s
		}
	}
	return domain.MailServer{}
}

func (f *Finder) srv(ctx context.Context, d string) (Setup, bool) {
	get := func(names ...string) domain.MailServer {
		for _, n := range names {
			_, l, err := f.SRV(ctx, n, "tcp", d)
			if err != nil || len(l) == 0 || strings.Trim(l[0].Target, ".") == "" {
				continue
			}
			sec := domain.MailTLS
			if n == "imap" || n == "submission" {
				sec = domain.MailStartTLS
			}
			return domain.MailServer{Host: strings.TrimSuffix(strings.ToLower(l[0].Target), "."), Port: int(l[0].Port), Security: sec}
		}
		return domain.MailServer{}
	}
	s := Setup{Provider: Provider{Name: d}, From: "domain", IMAP: get("imaps", "imap"), SMTP: get("submissions", "submission")}
	if s.IMAP.Host == "" {
		return s, false
	}
	if p, ok := ByHost(s.IMAP.Host); ok {
		s.Provider = p
	}
	if s.SMTP.Host == "" {
		s.SMTP = tlsAt(s.IMAP.Host)
	}
	return s, true
}

type autoServer struct {
	Type     string   `xml:"type,attr"`
	Host     string   `xml:"hostname"`
	Port     int      `xml:"port"`
	Security string   `xml:"socketType"`
	User     string   `xml:"username"`
	Auth     []string `xml:"authentication"`
}

func (a autoServer) server() (domain.MailServer, bool) {
	sec := map[string]string{"SSL": domain.MailTLS, "STARTTLS": domain.MailStartTLS}[strings.ToUpper(strings.TrimSpace(a.Security))]
	return domain.MailServer{Host: strings.ToLower(strings.TrimSpace(a.Host)), Port: a.Port, Security: sec}, sec != "" && a.Host != "" && a.Port > 0
}

// autoconfig reads the file many hosters keep for mail programs. It is only
// read over https: it decides where the password goes.
func (f *Finder) autoconfig(ctx context.Context, d, address string) (Setup, bool) {
	for _, u := range []string{"https://autoconfig." + d + "/mail/config-v1.1.xml", "https://" + d + "/.well-known/autoconfig/mail/config-v1.1.xml"} {
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			continue
		}
		resp, err := f.HTTP.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if resp.StatusCode != 200 {
			continue
		}
		var x struct {
			Provider struct {
				Name string       `xml:"displayName"`
				In   []autoServer `xml:"incomingServer"`
				Out  []autoServer `xml:"outgoingServer"`
			} `xml:"emailProvider"`
		}
		if xml.Unmarshal(body, &x) != nil {
			continue
		}
		s := Setup{Provider: Provider{Name: strings.TrimSpace(x.Provider.Name)}, From: "domain"}
		if s.Provider.Name == "" || strings.Contains(s.Provider.Name, "%") || len(s.Provider.Name) > 60 {
			s.Provider.Name = d
		}
		for _, in := range x.Provider.In {
			if v, ok := in.server(); ok && in.Type == "imap" && (s.IMAP.Host == "" || s.IMAP.Security != domain.MailTLS && v.Security == domain.MailTLS) {
				s.IMAP, s.User = v, fillUser(in.User, address)
			}
		}
		for _, out := range x.Provider.Out {
			if v, ok := out.server(); ok && (s.SMTP.Host == "" || s.SMTP.Security != domain.MailTLS && v.Security == domain.MailTLS) {
				s.SMTP = v
			}
		}
		if s.IMAP.Host == "" {
			continue
		}
		if p, ok := ByHost(s.IMAP.Host); ok {
			s.Provider = p
		}
		return s, true
	}
	return Setup{}, false
}

// fillUser returns the login the file names, or "" when it is the address.
func fillUser(tpl, address string) string {
	local, dom, _ := strings.Cut(address, "@")
	u := strings.NewReplacer("%EMAILADDRESS%", address, "%EMAILLOCALPART%", local, "%EMAILDOMAIN%", dom).Replace(strings.TrimSpace(tpl))
	if u == "" || strings.EqualFold(u, address) || strings.Contains(u, "%") {
		return ""
	}
	return u
}

// Logins are the names to try for an address, the usual one first.
func (p Provider) Logins(address, user string) []string {
	if user != "" {
		return []string{user}
	}
	out := []string{address}
	if local, _, ok := strings.Cut(address, "@"); ok && p.local && slices.Contains(p.domains, domainOf(address)) {
		out = append(out, local)
	}
	return out
}
