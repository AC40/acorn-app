package channels

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/mail"
	"net/textproto"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/mailbox"
	"acorn/internal/mailtext"
	"acorn/internal/store"
)

// zohoMailbox is the setup and state of an email channel at Zoho Mail.
type zohoMailbox struct {
	DataCenter  string `json:"dataCenter"`
	AccountsURL string `json:"accountsUrl,omitempty"` // overrides the data center (tests, proxies)
	APIURL      string `json:"apiUrl,omitempty"`

	ClientID           string `json:"clientId"`
	ClientSecretSecret string `json:"clientSecretSecret"`
	RefreshTokenSecret string `json:"refreshTokenSecret"`

	// Found at setup. FromBot: the account may send from the bot's address.
	AccountID     string `json:"accountId,omitempty"`
	WatchFolderID string `json:"watchFolderId,omitempty"`
	FolderID      string `json:"folderId,omitempty"`
	FromBot       bool   `json:"fromBot,omitempty"`

	MovedAtStart *int  `json:"movedAtStart,omitempty"`
	Watermark    int64 `json:"watermark,omitempty"` // newest receivedTime seen (ms)
	// Unmoved are mails that still have to go to the bot's folder.
	Unmoved []string `json:"unmoved,omitempty"`
}

func (e *emailConfig) mergeZoho(in *EmailInput) {
	setText(&e.DataCenter, in.DataCenter)
	setText(&e.AccountAddress, in.AccountAddress)
	setText(&e.ClientID, in.ClientID)
	setText(&e.AccountsURL, in.AccountsURL)
	setText(&e.APIURL, in.APIURL)
	e.AccountAddress, e.DataCenter = strings.ToLower(e.AccountAddress), strings.ToLower(e.DataCenter)
	if e.DataCenter == "" {
		e.DataCenter = "eu"
	}
	// The account, the folders and the sender are looked up again.
	e.AccountID, e.WatchFolderID, e.FolderID, e.FromAddress = "", "", "", ""
}

func (e *zohoMailbox) hosts() (accounts, api string, err error) {
	accounts, api = e.AccountsURL, e.APIURL
	if accounts == "" || api == "" {
		h, ok := zohoDCs[e.DataCenter]
		if !ok {
			return "", "", fmt.Errorf("unknown Zoho data center %q", e.DataCenter)
		}
		if accounts == "" {
			accounts = h[0]
		}
		if api == "" {
			api = h[1]
		}
	}
	return accounts, api, nil
}

func (s *Service) checkZoho(ctx context.Context, e *emailConfig, in *EmailInput, old emailConfig) (setup, error) {
	if _, _, err := e.hosts(); err != nil {
		return setup{}, httpx.Invalid("Unknown Zoho data center "+e.DataCenter+".", "Use one of com, eu, in, com.au, jp, ca, uk, sa.")
	}
	if e.ClientID == "" {
		return setup{}, httpx.Invalid("Enter the client id of your Zoho Self Client.", "Zoho API Console › Self Client › Client Secret.")
	}
	secret := &credential{current: e.ClientSecretSecret, base: "ZOHO_CLIENT_SECRET", label: "Zoho Self Client secret"}
	if err := s.pick(ctx, secret, in.ClientSecret, in.ClientSecretSecret); err != nil {
		return setup{}, err
	}
	if secret.name == "" && secret.value == "" {
		return setup{}, httpx.Invalid("Enter the client secret of your Zoho Self Client.", "")
	}
	refresh := &credential{current: e.RefreshTokenSecret, base: "ZOHO_REFRESH_TOKEN", label: "Zoho Mail sign-in"}
	if err := s.pick(ctx, refresh, in.RefreshToken, in.RefreshTokenSecret); err != nil {
		return setup{}, err
	}
	code := trimmed(in.GrantCode)
	if refresh.name == "" && refresh.value == "" && code == "" {
		return setup{}, httpx.Invalid("Paste a code from your Zoho Self Client (Generate Code) so Acorn can sign in.", "Scopes: "+ZohoScopes)
	}
	set := setup{creds: []*credential{secret, refresh}, apply: func(r *record) {
		r.Email.merge(in)
		r.Email.ClientSecretSecret, r.Email.RefreshTokenSecret = secret.name, refresh.name
	}}
	if code == "" && secret.value == "" && refresh.value == "" && old.ClientID == e.ClientID && !e.otherMailbox(old) {
		return set, nil
	}
	c, err := s.zohoWith(ctx, e, secret, refresh, code)
	if err != nil {
		return setup{}, err
	}
	accs, err := c.accounts(ctx)
	if errors.Is(err, errZohoSignIn) {
		return setup{}, httpx.Invalid("Zoho does not accept this sign-in.", "Make a new code in the Zoho API Console (Self Client › Generate Code) with the scopes "+ZohoScopes+", and check the client secret and the data center.")
	}
	if err != nil {
		return setup{}, httpx.Invalid("Zoho Mail did not answer as expected: "+err.Error(), "Check the data center and the scopes: "+ZohoScopes)
	}
	if _, ok := findAccount(accs, e.AccountAddress); !ok {
		return setup{}, httpx.Invalid("This Zoho sign-in has no mail account "+e.AccountAddress+".", "Sign in with the Zoho user that owns the mailbox.")
	}
	return set, nil
}

// zohoWith is a client for credentials that are not stored yet. A code works
// once: Acorn trades it for the value of refresh.
func (s *Service) zohoWith(ctx context.Context, e *emailConfig, secret, refresh *credential, code string) (*zohoClient, error) {
	clientSecret, err := s.valueOf(ctx, secret)
	if err != nil {
		return nil, err
	}
	accountsURL, apiURL, _ := e.hosts()
	if code != "" {
		token, err := exchangeGrantCode(ctx, s.http, accountsURL, e.ClientID, clientSecret, code)
		if err != nil {
			return nil, httpx.Invalid(err.Error()+".", "Scopes for the code: "+ZohoScopes)
		}
		refresh.name, refresh.value = "", token
	}
	refreshToken, err := s.valueOf(ctx, refresh)
	if err != nil {
		return nil, err
	}
	return &zohoClient{http: s.http, accountsURL: accountsURL, apiURL: apiURL, clientID: e.ClientID,
		clientSecret: clientSecret, refreshToken: refreshToken, token: &zohoToken{}}, nil
}

func (s *Service) zohoClientFor(ctx context.Context, r record) (*zohoClient, error) {
	e := r.Email
	accounts, api, err := e.hosts()
	if err != nil {
		return nil, err
	}
	secret, err := s.secretValue(ctx, e.ClientSecretSecret)
	if err != nil {
		return nil, fmt.Errorf("client secret: %w", err)
	}
	refresh, err := s.secretValue(ctx, e.RefreshTokenSecret)
	if err != nil {
		return nil, fmt.Errorf("sign-in: %w", err)
	}
	return &zohoClient{http: s.http, accountsURL: accounts, apiURL: api, clientID: strings.TrimSpace(e.ClientID),
		clientSecret: secret, refreshToken: refresh, token: &s.mailState(r.ID).token}, nil
}

func (s *Service) pollZoho(ctx context.Context, id string) error {
	r, c, err := s.openMailbox(ctx, id)
	if err != nil {
		return err
	}
	if !r.Email.Primed {
		return s.primeEmail(ctx, r, c)
	}
	return s.newMail(ctx, r, c)
}

// openMailbox signs in to the mailbox of a channel. The record it returns
// names the account, the folders and the sender.
func (s *Service) openMailbox(ctx context.Context, id string) (record, *zohoClient, error) {
	r, ok := s.get(id)
	if !ok {
		return r, nil, errors.New("the channel was removed")
	}
	c, err := s.zohoClientFor(ctx, r)
	if err != nil {
		return r, nil, err
	}
	if e := r.Email; e.AccountID == "" || e.WatchFolderID == "" || (e.Move && e.FolderID == "") || e.FromAddress == "" {
		r, err = s.setupZoho(ctx, r, c)
	}
	return r, c, err
}

// findAccount returns the account with an address, or the first one when no
// address is asked for.
func findAccount(accs []zohoAccount, address string) (zohoAccount, bool) {
	for _, a := range accs {
		if address == "" || slices.Contains(a.addresses(), strings.ToLower(address)) {
			return a, true
		}
	}
	return zohoAccount{}, false
}

// setupZoho finds the account, the folders and the sender address.
func (s *Service) setupZoho(ctx context.Context, r record, c *zohoClient) (record, error) {
	e := r.Email
	accs, err := c.accounts(ctx)
	if err != nil {
		return r, err
	}
	acc, ok := findAccount(accs, e.AccountAddress)
	if !ok {
		return r, errors.New(strings.TrimSpace("the Zoho sign-in has no mail account " + e.AccountAddress))
	}
	own := acc.addresses()
	from, fromBot := strings.ToLower(acc.PrimaryEmailAddress), false
	if from == "" && len(own) > 0 {
		from = own[0]
	}
	if i := slices.IndexFunc(e.BotAddresses, func(b string) bool { return slices.Contains(own, b) }); i >= 0 {
		from, fromBot = e.BotAddresses[i], true
	}
	folders, err := c.folders(ctx, string(acc.AccountID))
	if err != nil {
		return r, err
	}
	watch := findFolder(folders, e.WatchFolder)
	if watch == nil {
		return r, fmt.Errorf("Zoho Mail has no folder %q to watch", e.WatchFolder)
	}
	var dest zohoFolder
	if e.Move {
		if f := findFolder(folders, e.Folder); f != nil {
			dest = *f
		} else if dest, err = c.createFolder(ctx, string(acc.AccountID), strings.Trim(e.Folder, "/")); err != nil {
			return r, fmt.Errorf("cannot make the folder %q: %w", e.Folder, err)
		}
		if dest.FolderID == watch.FolderID {
			return r, errors.New("the bot's folder is the watched folder; choose another folder")
		}
	}
	return s.update(ctx, r.ID, true, func(r *record) bool {
		e := r.Email
		e.AccountID = string(acc.AccountID)
		if e.AccountAddress == "" {
			e.AccountAddress = acc.PrimaryEmailAddress
		}
		e.WatchFolderID, e.FolderID = string(watch.FolderID), string(dest.FolderID)
		e.FromAddress, e.FromBot, e.OwnAddrs = from, fromBot, own
		return true
	})
}

func findFolder(fs []zohoFolder, name string) *zohoFolder {
	want := strings.ToLower(strings.Trim(strings.TrimSpace(name), "/"))
	for i, f := range fs {
		if strings.ToLower(strings.Trim(f.Path, "/")) == want {
			return &fs[i]
		}
	}
	for i, f := range fs {
		if strings.ToLower(f.FolderName) == want {
			return &fs[i]
		}
	}
	return nil
}

func msTime(z zid) int64 {
	n, _ := strconv.ParseInt(string(z), 10, 64)
	return n
}

// primeEmail is the first poll: mail for the bot that is already in the
// folder is moved, not delivered.
func (s *Service) primeEmail(ctx context.Context, r record, c *zohoClient) error {
	e := r.Email
	var msgs []zohoMessage
	for page := 0; page < 4; page++ {
		ms, err := c.list(ctx, e.AccountID, e.WatchFolderID, 1+page*50, 50)
		if err != nil {
			return err
		}
		msgs = append(msgs, ms...)
		if len(ms) < 50 {
			break
		}
	}
	moved := 0
	var mark int64
	var seen []string
	for _, m := range msgs {
		mark = max(mark, msTime(m.ReceivedTime))
		seen = append(seen, string(m.MessageID))
		if !e.Move {
			continue
		}
		ok, err := s.mailForBot(ctx, e, c, m)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := c.move(ctx, e.AccountID, e.FolderID, string(m.MessageID)); err != nil {
			return fmt.Errorf("cannot move a mail to %q: %w", e.Folder, err)
		}
		moved++
	}
	_, err := s.update(ctx, r.ID, true, func(r *record) bool {
		r.Email.Primed, r.Email.Watermark, r.Email.Seen = true, mark, keepLast(seen, 500)
		r.Email.MovedAtStart = &moved
		return true
	})
	return err
}

// watermarkSlack lets mail that Zoho lists a little late still count as new.
const watermarkSlack = 10 * 60 * 1000

// newMail handles mail that arrived since the last poll, oldest first.
func (s *Service) newMail(ctx context.Context, r record, c *zohoClient) error {
	e := r.Email
	var fresh []zohoMessage
	mark := e.Watermark
pages:
	for page := 0; page < 10; page++ {
		ms, err := c.list(ctx, e.AccountID, e.WatchFolderID, 1+page*50, 50)
		if err != nil {
			return err
		}
		for _, m := range ms {
			t := msTime(m.ReceivedTime)
			if t < e.Watermark-watermarkSlack {
				break pages
			}
			mark = max(mark, t)
			if slices.Contains(e.Seen, string(m.MessageID)) {
				continue
			}
			fresh = append(fresh, m)
		}
		if len(ms) < 50 {
			break
		}
	}
	sort.SliceStable(fresh, func(i, j int) bool { return msTime(fresh[i].ReceivedTime) < msTime(fresh[j].ReceivedTime) })
	for _, m := range fresh {
		if err := s.handleMail(ctx, r.ID, c, m); err != nil {
			return err
		}
	}
	_, err := s.update(ctx, r.ID, false, func(r *record) bool {
		if mark <= r.Email.Watermark {
			return false
		}
		r.Email.Watermark = mark
		return true
	})
	if err != nil {
		return err
	}
	return s.moveDelivered(ctx, r.ID, c)
}

// moveDelivered moves what was handled to the bot's folder.
func (s *Service) moveDelivered(ctx context.Context, id string, c *zohoClient) error {
	return moveMails(ctx, s, id, func(e *emailConfig) *[]string { return &e.Unmoved }, func(e *emailConfig, m string) error {
		err := c.move(ctx, e.AccountID, e.FolderID, m)
		if err == nil {
			return nil
		}
		var gone *zohoError
		if _, look := c.header(ctx, e.AccountID, e.WatchFolderID, m); errors.As(look, &gone) && (gone.HTTP == 400 || gone.HTTP == 404) {
			return nil // it is not in the watched folder any more: nothing to do
		}
		return fmt.Errorf("cannot move a mail to %q: %w", e.Folder, err)
	})
}

// handleMail delivers one new mail when it is for the bot, and marks it seen;
// moveDelivered moves it. Mail that is not for the bot is not read beyond its
// headers and never changed.
func (s *Service) handleMail(ctx context.Context, id string, c *zohoClient, m zohoMessage) error {
	r, ok := s.get(id)
	if !ok {
		return store.ErrNotFound
	}
	e, key := r.Email, string(m.MessageID)
	forBot, err := s.mailForBot(ctx, e, c, m)
	if err != nil {
		return err
	}
	if !forBot {
		_, err := s.update(ctx, id, false, func(r *record) bool { r.Email.see(key); return true })
		return err
	}
	raw, err := c.header(ctx, e.AccountID, e.WatchFolderID, key)
	if err != nil {
		return err
	}
	h := mailbox.HeaderMap([]byte(raw))
	from, skip := strings.ToLower(strings.TrimSpace(m.FromAddress)), ""
	switch {
	case len(e.AllowedSenders) == 0:
	case !matchesAddress(from, e.AllowedSenders):
		skip = skipSender
	case mailbox.Forged(h):
		skip = skipForged
	}
	if skip == "" {
		src := mailSource(m, h)
		src.ChannelID = r.ID
		src.FromUser = slices.Contains(e.OwnAddrs, from) && !matchesAddress(from, e.BotAddresses) && senderChecked(raw, from)
		content, err := s.zohoContent(ctx, e, c, m)
		if err != nil {
			return err
		}
		if err := s.deliverMail(ctx, r.BotID, content, src); err != nil {
			return err
		}
	}
	return s.handled(ctx, id, key, from, skip, func(e *emailConfig) { e.Unmoved = append(e.Unmoved, key) })
}

// mailForBot decides from the list entry and, when needed, the headers.
func (s *Service) mailForBot(ctx context.Context, e *emailConfig, c *zohoClient, m zohoMessage) (bool, error) {
	if e.MatchAll {
		return true, nil
	}
	if anyMatches(addressesIn(m.ToAddress, m.CcAddress), e.BotAddresses) {
		return true, nil
	}
	raw, err := c.header(ctx, e.AccountID, e.WatchFolderID, string(m.MessageID))
	if err != nil {
		return false, err
	}
	h := mailbox.HeaderMap([]byte(raw))
	for _, name := range mailbox.DeliveredHeaders {
		if anyMatches(addressesIn(h.Values(name)...), e.BotAddresses) {
			return true, nil
		}
	}
	return anyMatches(addressesIn(slices.Concat(h["To"], h["Cc"])...), e.BotAddresses), nil
}

// zohoContent loads the text and the files of a mail.
func (s *Service) zohoContent(ctx context.Context, e *emailConfig, c *zohoClient, m zohoMessage) (out mailContent, err error) {
	id := string(m.MessageID)
	body, err := c.content(ctx, e.AccountID, e.WatchFolderID, id)
	if err != nil {
		return out, err
	}
	out.text = mailtext.FromHTML(body)
	if slices.Contains([]zid{"", "0", "false"}, m.HasAttachment) {
		return out, nil
	}
	list, err := c.attachments(ctx, e.AccountID, e.WatchFolderID, id)
	if err != nil {
		out.notes = []string{"the attachments could not be listed"}
		return out, ctx.Err()
	}
	var files []mailFile
	for _, a := range list {
		files = append(files, mailFile{name: a.AttachmentName, size: a.AttachmentSize, load: func(int64) ([]byte, error) {
			return c.attachment(ctx, e.AccountID, e.WatchFolderID, id, string(a.AttachmentID))
		}})
	}
	return out, s.takeFiles(ctx, &out, files)
}

// mailSource is what the thread shows about a mail.
func mailSource(m zohoMessage, h textproto.MIMEHeader) *domain.MessageSource {
	header := func(name string) string { return strings.TrimSpace(mailbox.DecodeWords(h.Get(name))) }
	src := &domain.MessageSource{Kind: domain.SourceEmail, Ref: string(m.MessageID), From: mailFrom(header("From"), m.Sender, m.FromAddress),
		FromAddress: strings.ToLower(strings.TrimSpace(m.FromAddress)), To: header("To"), Cc: header("Cc"), Subject: strings.TrimSpace(m.Subject), MessageID: h.Get("Message-Id")}
	if src.To == "" {
		src.To = htmlUnescape(m.ToAddress)
	}
	if src.Subject == "" {
		src.Subject = header("Subject")
	}
	if d, err := mail.ParseDate(h.Get("Date")); err == nil {
		src.Date = domain.Ptr(d.UTC())
	} else if t := msTime(m.SentDateInGMT); t > 0 {
		src.Date = domain.Ptr(time.UnixMilli(t).UTC())
	}
	return src
}

func mailFrom(header, sender, addr string) string {
	if a, err := mail.ParseAddress(header); err == nil {
		if a.Name != "" {
			return a.Name + " <" + a.Address + ">"
		}
		return a.Address
	}
	if sender != "" && !strings.EqualFold(sender, addr) {
		return sender + " <" + addr + ">"
	}
	return addr
}

func htmlUnescape(s string) string {
	s = html.UnescapeString(s)
	if s == "Not Provided" {
		return ""
	}
	return s
}
