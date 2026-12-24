package channels

import (
	"context"
	"errors"
	"fmt"
	"html"
	"mime"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
)

// Email providers.
const ProviderZoho = "zoho"

// emailConfig is the stored setup and state of an email channel.
type emailConfig struct {
	Provider    string `json:"provider"`
	DataCenter  string `json:"dataCenter"`
	AccountsURL string `json:"accountsUrl,omitempty"` // overrides the data center (tests, proxies)
	APIURL      string `json:"apiUrl,omitempty"`

	ClientID           string `json:"clientId"`
	ClientSecretSecret string `json:"clientSecretSecret"`
	RefreshTokenSecret string `json:"refreshTokenSecret"`

	AccountAddress string   `json:"accountAddress"`
	AccountID      string   `json:"accountId,omitempty"`
	BotAddresses   []string `json:"botAddresses"`
	MatchAll       bool     `json:"matchAll"`
	WatchFolder    string   `json:"watchFolder"`
	WatchFolderID  string   `json:"watchFolderId,omitempty"`
	Folder         string   `json:"folder"`
	FolderID       string   `json:"folderId,omitempty"`
	Move           bool     `json:"move"`
	PollSeconds    int      `json:"pollSeconds"`
	AllowedSenders []string `json:"allowedSenders,omitempty"`

	// Found at setup.
	FromAddress string   `json:"fromAddress,omitempty"`
	FromBot     bool     `json:"fromBot,omitempty"`
	OwnAddrs    []string `json:"ownAddrs,omitempty"`

	// Poll state.
	Primed       bool     `json:"primed,omitempty"`
	MovedAtStart *int     `json:"movedAtStart,omitempty"`
	Watermark    int64    `json:"watermark,omitempty"` // newest receivedTime seen (ms)
	Seen         []string `json:"seen,omitempty"`
	Delivered    int      `json:"delivered,omitempty"`
	Skipped      int      `json:"skipped,omitempty"`
	LastSkipped  string   `json:"lastSkipped,omitempty"`
}

// EmailInfo is the email part of a channel's public view.
type EmailInfo struct {
	Provider           string   `json:"provider"`
	DataCenter         string   `json:"dataCenter"`
	AccountAddress     string   `json:"accountAddress"`
	BotAddresses       []string `json:"botAddresses"`
	MatchAll           bool     `json:"matchAll"`
	WatchFolder        string   `json:"watchFolder"`
	Folder             string   `json:"folder"`
	Move               bool     `json:"move"`
	PollSeconds        int      `json:"pollSeconds"`
	AllowedSenders     []string `json:"allowedSenders"`
	ClientID           string   `json:"clientId"`
	ClientSecretSecret string   `json:"clientSecretSecret"`
	RefreshTokenSecret string   `json:"refreshTokenSecret"`
	FromAddress        *string  `json:"fromAddress"`
	FromNote           *string  `json:"fromNote"`
	MovedAtStart       *int     `json:"movedAtStart"`
	Delivered          int      `json:"delivered"`
	Skipped            int      `json:"skipped"`
	LastSkippedFrom    *string  `json:"lastSkippedFrom"`
}

func (e *emailConfig) info() *EmailInfo {
	if e == nil {
		return nil
	}
	in := &EmailInfo{Provider: e.Provider, DataCenter: e.DataCenter, AccountAddress: e.AccountAddress,
		BotAddresses: domain.NonNil(e.BotAddresses), MatchAll: e.MatchAll, WatchFolder: e.WatchFolder, Folder: e.Folder,
		Move: e.Move, PollSeconds: e.PollSeconds, AllowedSenders: domain.NonNil(e.AllowedSenders), ClientID: e.ClientID,
		ClientSecretSecret: e.ClientSecretSecret, RefreshTokenSecret: e.RefreshTokenSecret, MovedAtStart: e.MovedAtStart,
		Delivered: e.Delivered, Skipped: e.Skipped, LastSkippedFrom: domain.StrPtr(e.LastSkipped)}
	if e.FromAddress != "" {
		from := e.FromAddress
		in.FromAddress = &from
		var note string
		if e.FromBot {
			note = "Mail from the bot is sent from " + from + "."
		} else {
			note = "Zoho does not let this account send from the bot address, so mail from the bot is sent from " + from +
				". Add the bot address as an alias in Zoho Mail to send from it (the Zoho API cannot set Reply-To)."
		}
		in.FromNote = &note
	}
	return in
}

func (e *emailConfig) defaults() {
	if e.Provider == "" {
		e.Provider = ProviderZoho
	}
	if e.DataCenter == "" {
		e.DataCenter = "eu"
	}
	if e.WatchFolder == "" {
		e.WatchFolder = "Inbox"
	}
	if e.Folder == "" {
		e.Folder = "Acorn"
	}
	if e.PollSeconds <= 0 {
		e.PollSeconds = 60
	}
	if e.PollSeconds < 15 {
		e.PollSeconds = 15
	}
}

func (e *emailConfig) hosts() (accounts, api string, err error) {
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

func (s *Service) zohoClientFor(ctx context.Context, r record) (*zohoClient, error) {
	e := r.Email
	if e == nil {
		return nil, errors.New("not an email channel")
	}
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
	return &zohoClient{http: s.HTTP, accountsURL: accounts, apiURL: api, clientID: strings.TrimSpace(e.ClientID),
		clientSecret: strings.TrimSpace(secret), refreshToken: strings.TrimSpace(refresh)}, nil
}

// pollLocks keeps one poll per channel at a time (runner and "Check now").
var pollLocks sync.Map

func pollLock(id string) *sync.Mutex {
	m, _ := pollLocks.LoadOrStore(id, &sync.Mutex{})
	return m.(*sync.Mutex)
}

// runEmail polls the mailbox until ctx ends. Zoho has no push for new
// mail, so it lists the watched folder every PollSeconds.
func (s *Service) runEmail(ctx context.Context, id string, kick <-chan struct{}) {
	fails := 0
	for ctx.Err() == nil {
		r, ok := s.get(id)
		if !ok {
			return
		}
		wait := time.Duration(r.Email.PollSeconds) * time.Second
		err := s.checkEmail(ctx, id)
		if ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, errZohoSignIn):
			// Nothing works until the user signs in again (a new code).
			wait = time.Hour
		case err != nil:
			fails++
			wait = backoff(fails)
			if pw := time.Duration(r.Email.PollSeconds) * time.Second; wait < pw {
				wait = pw
			}
		default:
			fails = 0
		}
		if !sleep(ctx, wait, kick) {
			return
		}
	}
}

// checkEmail runs one poll and records the outcome as the channel status.
func (s *Service) checkEmail(ctx context.Context, id string) error {
	err := s.pollEmail(ctx, id)
	switch {
	case errors.Is(err, errZohoSignIn):
		s.setStatus(id, StateNeedsSignIn, "Sign in again: Zoho no longer accepts the stored sign-in. Make a new code in the Zoho API Console and paste it.")
	case err != nil:
		s.setStatus(id, StateError, err.Error())
	default:
		msg := ""
		if r, ok := s.get(id); ok && r.Email.LastSkipped != "" {
			msg = fmt.Sprintf("Mail from %s was moved but not delivered: the sender is not on the list.", r.Email.LastSkipped)
		}
		s.setStatus(id, StateConnected, msg)
	}
	return err
}

func (s *Service) pollEmail(ctx context.Context, id string) error {
	mu := pollLock(id)
	mu.Lock()
	defer mu.Unlock()
	r, ok := s.get(id)
	if !ok {
		return store404
	}
	c, err := s.zohoClientFor(ctx, r)
	if err != nil {
		return err
	}
	if r.Email.AccountID == "" || r.Email.WatchFolderID == "" || (r.Email.Move && r.Email.FolderID == "") || r.Email.FromAddress == "" {
		if r, err = s.setupZoho(ctx, id, c); err != nil {
			return err
		}
	}
	if !r.Email.Primed {
		return s.primeEmail(ctx, r, c)
	}
	return s.newMail(ctx, r, c)
}

var store404 = errors.New("the channel is gone")

// setupZoho finds the account, the folders and the sender address.
func (s *Service) setupZoho(ctx context.Context, id string, c *zohoClient) (record, error) {
	r, _ := s.get(id)
	e := r.Email
	accs, err := c.accounts(ctx)
	if err != nil {
		return r, err
	}
	if len(accs) == 0 {
		return r, errors.New("Zoho Mail lists no mail account for this sign-in")
	}
	acc := accs[0]
	if e.AccountAddress != "" {
		found := false
		for _, a := range accs {
			if contains(a.addresses(), strings.ToLower(e.AccountAddress)) {
				acc, found = a, true
				break
			}
		}
		if !found {
			return r, fmt.Errorf("the Zoho sign-in has no mail account %s", e.AccountAddress)
		}
	}
	own := acc.addresses()
	from, fromBot := strings.ToLower(acc.PrimaryEmailAddress), false
	if from == "" && len(own) > 0 {
		from = own[0]
	}
	for _, b := range e.BotAddresses {
		b = strings.ToLower(strings.TrimSpace(b))
		if b != "" && !strings.ContainsAny(b, "*?") && contains(own, b) {
			from, fromBot = b, true
			break
		}
	}
	folders, err := c.folders(ctx, string(acc.AccountID))
	if err != nil {
		return r, err
	}
	watch := findFolder(folders, e.WatchFolder)
	if watch == nil {
		return r, fmt.Errorf("Zoho Mail has no folder %q to watch", e.WatchFolder)
	}
	var dest *zohoFolder
	if e.Move {
		dest = findFolder(folders, e.Folder)
		if dest == nil {
			f, err := c.createFolder(ctx, string(acc.AccountID), strings.Trim(e.Folder, "/"))
			if err != nil {
				return r, fmt.Errorf("cannot make the folder %q: %w", e.Folder, err)
			}
			dest = &f
		}
		if dest.FolderID == watch.FolderID {
			return r, errors.New("the bot's folder is the watched folder; choose another folder")
		}
	}
	return s.update(ctx, id, true, func(r *record) bool {
		r.Email.AccountID = string(acc.AccountID)
		if r.Email.AccountAddress == "" {
			r.Email.AccountAddress = acc.PrimaryEmailAddress
		}
		r.Email.WatchFolderID = string(watch.FolderID)
		if dest != nil {
			r.Email.FolderID = string(dest.FolderID)
		}
		r.Email.FromAddress, r.Email.FromBot, r.Email.OwnAddrs = from, fromBot, own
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

func keepLast(ids []string, n int) []string {
	if len(ids) > n {
		return append([]string(nil), ids[len(ids)-n:]...)
	}
	return ids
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
			if contains(e.Seen, string(m.MessageID)) {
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
	return err
}

// handleMail moves and delivers one new mail when it is for the bot, and
// marks it seen. Mail that is not for the bot is not read beyond its
// headers and never changed.
func (s *Service) handleMail(ctx context.Context, id string, c *zohoClient, m zohoMessage) error {
	r, ok := s.get(id)
	if !ok {
		return store404
	}
	e := r.Email
	markSeen := func(delivered, skippedFrom string) error {
		_, err := s.update(ctx, id, delivered != "" || skippedFrom != "", func(r *record) bool {
			r.Email.Seen = keepLast(append(r.Email.Seen, string(m.MessageID)), 500)
			if delivered != "" {
				r.Email.Delivered++
			}
			if skippedFrom != "" {
				r.Email.Skipped++
				r.Email.LastSkipped = skippedFrom
			}
			return true
		})
		return err
	}
	forBot, err := s.mailForBot(ctx, e, c, m)
	if err != nil {
		return err
	}
	if !forBot {
		return markSeen("", "")
	}
	folder := e.WatchFolderID
	if e.Move {
		if err := c.move(ctx, e.AccountID, e.FolderID, string(m.MessageID)); err != nil {
			return fmt.Errorf("cannot move a mail to %q: %w", e.Folder, err)
		}
		folder = e.FolderID
	}
	fromAddr := strings.ToLower(strings.TrimSpace(m.FromAddress))
	if len(e.AllowedSenders) > 0 && !matchesAddress(fromAddr, e.AllowedSenders) {
		return markSeen("", fromAddr)
	}
	if err := s.deliverMail(ctx, r, c, m, folder); err != nil {
		return err
	}
	if err := markSeen("delivered", ""); err != nil {
		return err
	}
	s.touched(ctx, id)
	return nil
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
	h := parseHeaders(raw)
	for _, name := range recipientHeaders {
		if anyMatches(addressesIn(h.Values(name)...), e.BotAddresses) {
			return true, nil
		}
	}
	return false, nil
}

// maxMailAttachment and maxMailAttachments bound what one mail brings in.
const (
	maxMailAttachment  = 25 << 20
	maxMailAttachments = 50 << 20
	maxMailText        = 100_000
)

// deliverMail puts a mail into the bot's thread.
func (s *Service) deliverMail(ctx context.Context, r record, c *zohoClient, m zohoMessage, folder string) error {
	e := r.Email
	msgID := string(m.MessageID)
	raw, err := c.header(ctx, e.AccountID, folder, msgID)
	if err != nil {
		return err
	}
	h := parseHeaders(raw)
	body, err := c.content(ctx, e.AccountID, folder, msgID)
	if err != nil {
		return err
	}
	text := htmlToText(body)
	if n := len([]rune(text)); n > maxMailText {
		text = string([]rune(text)[:maxMailText]) + "\n\n[The rest of the email was cut off.]"
	}
	var atts []domain.AttachmentRef
	var notes []string
	if hasAtt := string(m.HasAttachment); hasAtt != "" && hasAtt != "0" && hasAtt != "false" {
		list, err := c.attachments(ctx, e.AccountID, folder, msgID)
		if err != nil {
			notes = append(notes, "the attachments could not be listed")
		}
		var total int64
		for _, a := range list {
			if a.AttachmentSize > maxMailAttachment || total+a.AttachmentSize > maxMailAttachments {
				notes = append(notes, a.AttachmentName+" was too large to bring in")
				continue
			}
			data, err := c.attachment(ctx, e.AccountID, folder, msgID, string(a.AttachmentID))
			if err != nil {
				notes = append(notes, a.AttachmentName+" could not be downloaded")
				continue
			}
			total += int64(len(data))
			ref, err := s.saveUpload(ctx, a.AttachmentName, "", data)
			if err != nil {
				notes = append(notes, a.AttachmentName+" could not be stored")
				continue
			}
			atts = append(atts, ref)
		}
	}
	if len(notes) > 0 {
		text += "\n\n[Acorn: " + strings.Join(notes, "; ") + ".]"
	}
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		text = "(The email has no text.)"
	}
	src := &domain.MessageSource{Kind: domain.SourceEmail, ChannelID: r.ID, Ref: msgID,
		FromAddress: strings.ToLower(m.FromAddress), Subject: strings.TrimSpace(m.Subject), MessageID: h.Get("Message-Id")}
	src.From = mailFrom(h.Get("From"), m.Sender, m.FromAddress)
	src.To = decodeHeader(h.Get("To"))
	if src.To == "" {
		src.To = htmlUnescape(m.ToAddress)
	}
	if cc := decodeHeader(h.Get("Cc")); cc != "" {
		src.Cc = cc
	}
	if src.Subject == "" {
		src.Subject = decodeHeader(h.Get("Subject"))
	}
	if d, err := mail.ParseDate(h.Get("Date")); err == nil {
		d = d.UTC()
		src.Date = &d
	} else if t := msTime(m.SentDateInGMT); t > 0 {
		d := time.UnixMilli(t).UTC()
		src.Date = &d
	}
	src.FromUser = contains(e.OwnAddrs, src.FromAddress) && !matchesAddress(src.FromAddress, e.BotAddresses)
	_, err = s.Engine.SendUserMessage(ctx, r.BotID, engine.MessageInput{Text: text, Attachments: atts, Source: src})
	return err
}

func mailFrom(header, sender, addr string) string {
	if a, err := mail.ParseAddress(decodeHeader(header)); err == nil {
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

func decodeHeader(v string) string {
	d := new(mime.WordDecoder)
	if out, err := d.DecodeHeader(v); err == nil {
		return strings.TrimSpace(out)
	}
	return strings.TrimSpace(v)
}

func htmlUnescape(s string) string {
	s = html.UnescapeString(s)
	if s == "Not Provided" {
		return ""
	}
	return s
}
