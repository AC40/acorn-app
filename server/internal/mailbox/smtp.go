package mailbox

import (
	"context"
	"errors"
	"fmt"
	"net/smtp"
	"net/textproto"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

// ErrMaybeSent: the line broke after the whole mail was handed over and
// before the server said yes. Nobody knows whether it went out.
var ErrMaybeSent = errors.New("the connection broke off after the mail was handed over, before the server confirmed it")

// RefusedError: the server does not take the mail. Nobody gets it.
type RefusedError struct {
	Recipient string // set when one recipient was refused
	Code      int
	Info      string
}

func (e *RefusedError) Error() string {
	if e.Recipient != "" {
		return fmt.Sprintf("the mail server does not accept the recipient %s: %s", e.Recipient, e.Info)
	}
	return "the mail server does not accept the mail: " + e.Info
}

// answerLimit is how long a server may take to confirm a mail it got.
const answerLimit = 5 * time.Minute

type smtpConn struct {
	c    *smtp.Client
	g    *guard
	stop func() bool
}

func (s *smtpConn) close() {
	s.stop()
	s.g.Conn.Close()
}

func (s *smtpConn) quit() {
	s.g.expect(5 * time.Second)
	_ = s.c.Quit()
	s.close()
}

// dialSMTP connects and signs in. a is the outgoing server.
func dialSMTP(ctx context.Context, a Account) (*smtpConn, error) {
	if a.Host == "" {
		return nil, errors.New("the server for sending is not known")
	}
	sec := a.Security
	if sec == "" {
		sec = "tls"
		if a.Port == 587 || a.Port == 25 {
			sec = "starttls"
		}
	}
	s, err := greetSMTP(ctx, a, sec)
	if err != nil {
		return nil, err
	}
	if err := s.signIn(a); err != nil {
		return nil, s.fail(ctx, err)
	}
	return s, nil
}

// fail closes the connection and says why; an ended ctx is the reason for
// every other error.
func (s *smtpConn) fail(ctx context.Context, err error) error {
	s.close()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// greetSMTP connects and turns encryption on.
func greetSMTP(ctx context.Context, a Account, security string) (*smtpConn, error) {
	nc, g, err := connect(ctx, a.Host, a.Port, security, a.roots)
	if err != nil {
		return nil, err
	}
	s := &smtpConn{g: g, stop: context.AfterFunc(ctx, func() { g.Conn.Close() })}
	if s.c, err = smtp.NewClient(nc, a.Host); err != nil {
		return nil, s.fail(ctx, smtpErr(err))
	}
	if err := s.c.Hello("localhost"); err != nil {
		return nil, s.fail(ctx, smtpErr(err))
	}
	if security == "starttls" {
		if ok, _ := s.c.Extension("STARTTLS"); !ok {
			return nil, s.fail(ctx, fmt.Errorf("%w: %s offers no encryption", ErrUnreachable, a.Host))
		}
		if err := s.c.StartTLS(tlsFor(a.Host, a.roots)); err != nil {
			return nil, s.fail(ctx, fmt.Errorf("%w: %s: no encryption with STARTTLS: %w", ErrUnreachable, a.Host, plainNet(err)))
		}
	}
	return s, nil
}

func (s *smtpConn) signIn(a Account) error {
	user := a.User
	if user == "" {
		user = a.Address
	}
	_, list := s.c.Extension("AUTH")
	mechs := strings.Fields(strings.ToUpper(list))
	var auth smtp.Auth
	switch {
	case a.Token != "":
		auth = &smtpAuth{mech: "XOAUTH2", first: "user=" + user + "\x01auth=Bearer " + a.Token + "\x01\x01", rest: []string{""}}
	case slices.Contains(mechs, "PLAIN"):
		auth = &smtpAuth{mech: "PLAIN", first: "\x00" + user + "\x00" + a.Password}
	case slices.Contains(mechs, "LOGIN"):
		auth = &smtpAuth{mech: "LOGIN", rest: []string{user, a.Password}}
	default:
		return fmt.Errorf("%w: %s takes no password for sending", ErrSignIn, a.Host)
	}
	if err := s.c.Auth(auth); err != nil {
		var te *textproto.Error
		if errors.As(err, &te) {
			info := clipLine(te.Msg)
			if te.Code/100 == 4 || te.Code == 421 {
				return fmt.Errorf("%w: %s", ErrBusy, info)
			}
			if a.Token != "" && (strings.Contains(info, "5.7.139") || strings.Contains(info, "SmtpClientAuthentication")) {
				return fmt.Errorf("%w: %w: %s", ErrSignIn, ErrSwitchedOff, info)
			}
			return fmt.Errorf("%w: %s", ErrSignIn, info)
		}
		return smtpErr(err)
	}
	return nil
}

func smtpErr(err error) error {
	var te *textproto.Error
	if errors.As(err, &te) {
		if te.Code/100 == 4 {
			return fmt.Errorf("%w: %s", ErrBusy, clipLine(te.Msg))
		}
		return &RefusedError{Code: te.Code, Info: clipLine(te.Msg)}
	}
	return fmt.Errorf("%w: the connection broke off", ErrUnreachable)
}

type smtpAuth struct {
	mech, first string
	rest        []string
}

func (a *smtpAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	if a.first == "" {
		return a.mech, nil, nil
	}
	return a.mech, []byte(a.first), nil
}

func (a *smtpAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if len(a.rest) == 0 {
		return nil, errors.New("the server asks for more than a name and a password")
	}
	v := a.rest[0]
	a.rest = a.rest[1:]
	return []byte(v), nil
}

// CheckSMTP signs in to the server for sending and sends nothing.
func CheckSMTP(ctx context.Context, a Account) error {
	s, err := dialSMTP(ctx, a)
	if err != nil {
		return err
	}
	s.quit()
	return nil
}

// Send hands a mail over. Every error but ErrMaybeSent means that nobody got
// the mail. When one recipient is refused nobody gets it.
func Send(ctx context.Context, a Account, from string, to []string, raw []byte) error {
	envelope := make([]string, 0, len(to))
	for _, r := range append([]string{from}, to...) {
		v, err := EnvelopeAddress(r)
		if err != nil {
			return err
		}
		envelope = append(envelope, v)
	}
	s, err := dialSMTP(ctx, a)
	if err != nil {
		return err
	}
	defer s.close()
	cmd := func(expect int, format string, args ...any) error {
		id, err := s.c.Text.Cmd(format, args...)
		if err != nil {
			return err
		}
		s.c.Text.StartResponse(id)
		defer s.c.Text.EndResponse(id)
		_, _, err = s.c.Text.ReadResponse(expect)
		return err
	}
	if err := cmd(250, "MAIL FROM:<%s>", envelope[0]); err != nil {
		return smtpErr(err)
	}
	for i, r := range envelope[1:] {
		if err := cmd(25, "RCPT TO:<%s>", r); err != nil {
			var te *textproto.Error
			if errors.As(err, &te) {
				s.quit() // before DATA: nothing goes to anybody
				return &RefusedError{Recipient: to[i], Code: te.Code, Info: clipLine(te.Msg)}
			}
			return smtpErr(err)
		}
	}
	w, err := s.c.Data()
	if err != nil {
		return smtpErr(err)
	}
	// What is written here stays incomplete until the final dot, so a break
	// means that the server drops it.
	if _, err := w.Write(raw); err != nil {
		return smtpErr(err)
	}
	s.g.expect(answerLimit)
	if err := w.Close(); err != nil {
		var te *textproto.Error
		if errors.As(err, &te) {
			s.quit()
			return smtpErr(err)
		}
		return ErrMaybeSent
	}
	s.quit()
	return nil
}

// EnvelopeAddress makes the form of an address that every server takes.
func EnvelopeAddress(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	i := strings.LastIndexByte(addr, '@')
	if i < 1 || i == len(addr)-1 || strings.ContainsAny(addr, "<> \t\r\n\x00\"") {
		return "", fmt.Errorf("%q is not a mail address", addr)
	}
	local, domain := addr[:i], addr[i+1:]
	if !isASCII(local) {
		return "", fmt.Errorf("%s: most mail servers do not know letters like these in front of the @", addr)
	}
	d, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return "", fmt.Errorf("%q is not a mail address", addr)
	}
	return local + "@" + d, nil
}
