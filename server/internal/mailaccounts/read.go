package mailaccounts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emersion/go-imap"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/tools"
)

// --- mailbox_accounts ---

func (s *Service) toolAccounts(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
	open, notes, err := s.accounts(ctx, call)
	if err != nil {
		return tools.Result{}, err
	}
	var rows []any
	for _, a := range open {
		type folderRow struct {
			Name   string `json:"name"`
			Role   string `json:"role,omitempty"`
			Unread int    `json:"unread,omitempty"`
		}
		r := struct {
			Address string      `json:"address"`
			Name    string      `json:"name,omitempty"`
			Sending bool        `json:"sending"`
			Note    string      `json:"note,omitempty"`
			Folders []folderRow `json:"folders"`
		}{Address: a.Address, Name: a.Name, Sending: a.Sending == domain.MailSendingOn, Note: s.freshness(ctx, a)}
		if a.Sending == domain.MailSendingBlocked {
			r.Note = strings.TrimSpace(switchedOff(a.Address) + " Drafts work. " + r.Note)
		}
		l, err := s.copy.folders(ctx, a.ID)
		if err != nil {
			return tools.Result{}, err
		}
		unread, err := s.copy.unread(ctx, a.ID)
		if err != nil {
			return tools.Result{}, err
		}
		for i, f := range l {
			if i == 200 {
				break
			}
			r.Folders = append(r.Folders, folderRow{f.Name, f.Role, unread[f.Name]})
		}
		rows = append(rows, r)
	}
	head := tools.Props{"keptDays": s.KeepDays(ctx)}
	if len(notes) > 0 {
		head["notes"] = notes
	}
	// Folder names can come from a shared mailbox or a list, too.
	return tools.Text(s.fromMail(ctx, call, open, tools.Table(head, "accounts", rows, ""))), nil
}

// --- mailbox_search ---

type searchArgs struct {
	Query, Account, From, To, Subject, Folder, Since, Before string
	Unread, Attachments, Older                               bool
	Limit, Skip                                              int
}

func day(name, v string, loc *time.Location) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	for _, f := range []string{"2006-01-02", "2006-01-02 15:04", "2006-01-02T15:04", time.RFC3339} {
		if t, err := time.ParseInLocation(f, v, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errorf("%s is not a day. Write it like 2026-03-31.", name)
}

func (s *Service) toolSearch(ctx context.Context, call tools.Call, a searchArgs) (tools.Result, error) {
	open, notes, err := s.accounts(ctx, call)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Account != "" {
		one, err := s.account(ctx, call, a.Account)
		if err != nil {
			return tools.Result{}, err
		}
		open, notes = []domain.MailAccount{one}, nil
	}
	if err := s.mayRead(ctx, call, open...); err != nil {
		return tools.Result{}, err
	}
	loc := s.location(ctx)
	f := find{Words: a.Query, From: a.From, To: a.To, Subject: a.Subject, Folder: strings.TrimSpace(a.Folder), Unread: a.Unread, Files: a.Attachments, Limit: a.Limit, Skip: max(0, a.Skip)}
	if f.Limit <= 0 {
		f.Limit = 20
	}
	f.Limit = min(f.Limit, 50)
	if f.Since, err = day("since", a.Since, loc); err != nil {
		return tools.Result{}, err
	}
	if f.Before, err = day("before", a.Before, loc); err != nil {
		return tools.Result{}, err
	}
	for _, x := range open {
		if n := s.freshness(ctx, x); n != "" {
			notes = append(notes, n)
		}
	}
	if a.Older {
		notes = append(notes, s.searchServers(ctx, open, f)...)
	}
	l, total, err := s.copy.search(ctx, ids(open), f)
	if err != nil {
		return tools.Result{}, err
	}
	addr := addressesOf(open)
	rows := make([]any, len(l))
	hide, err := s.hidden(ctx, call.BotID)
	if err != nil {
		return tools.Result{}, err
	}
	for i, m := range l {
		hide(&m)
		r := row(m, addr[m.Account], loc)
		r.Text = snippet(m.Text, a.Query)
		rows[i] = r
	}
	head := tools.Props{"found": total, "timeZone": loc.String()}
	if n := f.Skip + len(l); n < total {
		head["nextSkip"] = n
	}
	if !a.Older {
		since := s.Now().AddDate(0, 0, -s.KeepDays(ctx)).In(loc).Format("2006-01-02")
		if len(l) == 0 || !f.Since.IsZero() && f.Since.Format("2006-01-02") < since {
			notes = append(notes, "Searched is mail since "+since+". Set older: true to ask the mail server for older mail.")
		}
	}
	if len(notes) > 0 {
		head["notes"] = notes
	}
	return tools.Text(s.fromMail(ctx, call, open, tools.Table(head, "mails", rows, ""))), nil
}

// maxLooked is how many older mails of a folder are read to find those with
// attachments: IMAP cannot search for them.
const maxLooked = 200

// searchServers asks the servers for mail that is not in the copy and keeps
// what they find for some days, so that it can be read and answered. It
// returns what the bot must know about the search.
func (s *Service) searchServers(ctx context.Context, accounts []domain.MailAccount, f find) []string {
	// All accounts at the same time: one slow server must not hold up the
	// others.
	notes := make([]string, len(accounts))
	var wg sync.WaitGroup
	for i, a := range accounts {
		wg.Go(func() {
			all, err := s.searchServer(ctx, a.ID, f)
			switch {
			case err != nil:
				notes[i] = a.Address + ": the mail server could not be searched in full. " + plainError(err)
			case !all:
				notes[i] = fmt.Sprintf("%s: only the newest %d older mails of a folder were looked through for attachments. Use words, people or days to find more.", a.Address, maxLooked)
			}
		})
	}
	wg.Wait()
	return slices.DeleteFunc(notes, func(n string) bool { return n == "" })
}

// criteria is the question for the server. IMAP counts To and Cc as two
// things, so a search for a recipient is two questions.
func (f find) criteria() []*imap.SearchCriteria {
	ask := func(recipient string) *imap.SearchCriteria {
		crit := imap.NewSearchCriteria()
		crit.Text = strings.Fields(strings.NewReplacer(`"`, " ", "“", " ", "”", " ", "„", " ").Replace(f.Words))
		header := func(key, v string) {
			if v = strings.TrimSpace(v); v != "" {
				crit.Header.Add(key, v)
			}
		}
		header("From", f.From)
		header(recipient, f.To)
		for _, w := range strings.Fields(f.Subject) {
			header("Subject", w)
		}
		crit.Since, crit.Before = f.Since, f.Before
		if f.Unread {
			crit.WithoutFlags = []string{imap.SeenFlag}
		}
		return crit
	}
	if strings.TrimSpace(f.To) == "" {
		return []*imap.SearchCriteria{ask("To")}
	}
	return []*imap.SearchCriteria{ask("To"), ask("Cc")}
}

// in picks the folders to search.
func (f find) in(all []folderState) []folderState {
	list := wanted(all)
	if i := slices.IndexFunc(list, func(x folderState) bool { return x.Role == mailbox.RoleAll }); i >= 0 {
		list = list[i : i+1]
	}
	if f.Folder != "" {
		list = slices.DeleteFunc(all, func(x folderState) bool {
			return !strings.EqualFold(x.Name, f.Folder) && !strings.EqualFold(x.Role, f.Folder)
		})
	}
	return list[:min(len(list), 30)]
}

// searchServer searches one account. all is false when it stopped before the
// end.
func (s *Service) searchServer(ctx context.Context, account string, f find) (all bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, opTime)
	defer cancel()
	all = true
	err = s.with(ctx, account, func(c *mailbox.Conn) error {
		l, err := s.listFolders(ctx, c, account)
		if err != nil {
			return err
		}
		var refused error // the other folders are searched all the same
		for _, x := range f.in(l) {
			done, err := s.searchFolder(ctx, c, account, x, f)
			if errors.Is(err, mailbox.ErrNoFolder) {
				continue
			}
			var no *mailbox.StatusError
			if errors.As(err, &no) {
				refused = err
				continue
			}
			if err != nil {
				return err
			}
			all = all && done
		}
		return refused
	})
	return all, err
}

func (s *Service) searchFolder(ctx context.Context, c *mailbox.Conn, account string, x folderState, f find) (all bool, err error) {
	if err := s.openToAdd(ctx, c, account, x); err != nil {
		return false, err
	}
	var uids []uint32
	for _, crit := range f.criteria() {
		l, err := c.Search(crit)
		if err != nil {
			return false, err
		}
		uids = append(uids, l...)
	}
	slices.Sort(uids)
	uids = slices.Compact(uids)
	slices.Reverse(uids) // the newest first
	have, _, err := s.copy.places(ctx, account, x.Name)
	if err != nil {
		return false, err
	}
	need := f.Skip + f.Limit
	if !f.Files {
		uids = uids[:min(len(uids), need)]
	}
	uids = slices.DeleteFunc(uids, func(u uint32) bool { _, ok := have[u]; return ok })
	all = true
	if f.Files && len(uids) > maxLooked {
		uids, all = uids[:maxLooked], false
	}
	for part := range slices.Chunk(uids, 25) {
		ms, _, err := c.Messages(part)
		if err != nil {
			return false, err
		}
		if _, err := s.copy.add(ctx, account, x.Name, ms, s.Now()); err != nil {
			return false, err
		}
		if !f.Files {
			continue
		}
		for _, m := range ms {
			if slices.ContainsFunc(m.Files, func(f mailbox.File) bool { return !f.Inline }) {
				need--
			}
		}
		if need <= 0 {
			return true, nil
		}
	}
	return all, nil
}

// --- mailbox_read ---

func (s *Service) toolRead(ctx context.Context, call tools.Call, a struct {
	ID     string
	Offset int
}) (tools.Result, error) {
	m, acc, err := s.mail(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	if err := s.mayRead(ctx, call, acc); err != nil {
		return tools.Result{}, err
	}
	hide, err := s.hidden(ctx, call.BotID)
	if err != nil {
		return tools.Result{}, err
	}
	hide(&m)
	loc := s.location(ctx)
	r := row(m, acc.Address, loc)
	r.To, r.Cc, r.Bcc = m.To, m.Cc, m.Bcc
	if different(m) {
		r.ReplyTo, r.Note = m.ReplyTo, "Answers go to another address than the sender's. That can be normal, or a trick."
	}
	rs := []rune(m.Text)
	from := min(max(0, a.Offset), len(rs))
	end := min(from+textPage, len(rs))
	for i := end; end < len(rs) && i > end-2000 && i > from; i-- {
		if unicode.IsSpace(rs[i-1]) { // a word, or an address, stays whole
			end = i
			break
		}
	}
	r.Text = string(rs[from:end])
	if end < len(rs) {
		r.NextOffset = end
	} else if m.Cut {
		r.Note = strings.TrimSpace(r.Note + " The mail is longer than what is kept; the rest is only in the user's mail program.")
	}
	text := tools.Compact(r)
	if from == 0 {
		l, err := s.copy.thread(ctx, m, 30)
		if err != nil {
			return tools.Result{}, err
		}
		var rows []any
		for _, x := range l {
			if x.n != m.n {
				hide(&x)
				y := row(x, "", loc)
				y.To, y.Text = nil, snippet(x.Text, "")
				rows = append(rows, y)
			}
		}
		if len(rows) > 0 {
			text += "\n" + tools.Table(tools.Props{}, "conversation", rows, "")
		}
	}
	return tools.Text(s.fromMail(ctx, call, []domain.MailAccount{acc}, text)), nil
}

// different: an answer would go somewhere else than to the sender.
func different(m storedMail) bool {
	for _, r := range m.ReplyTo {
		if !slices.ContainsFunc(m.From, func(f string) bool { return strings.EqualFold(mailbox.AddressOf(f), mailbox.AddressOf(r)) }) {
			return true
		}
	}
	return false
}

// --- mailbox_attachment ---

// fileName makes a safe name out of the one in the mail.
func fileName(name string, n int) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsMark(r), unicode.IsDigit(r), strings.ContainsRune(" .-_()+,", r):
			return r
		}
		return '_'
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ".- ")
	if rs := []rune(name); len(rs) > 100 {
		ext := []rune(path.Ext(name))
		if len(ext) > 12 {
			ext = nil
		}
		name = string(rs[:100-len(ext)]) + string(ext)
	}
	if strings.Trim(name, "_. ") == "" {
		name = "attachment"
	}
	return fmt.Sprintf("%d-%s", n, name)
}

func (s *Service) toolAttachment(ctx context.Context, call tools.Call, a struct {
	ID     string
	Number int
}) (tools.Result, error) {
	m, acc, err := s.mail(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Number < 1 || a.Number > len(m.Files) {
		return tools.Result{}, errorf("This mail has no attachment %d. mailbox_read shows the numbers.", a.Number)
	}
	if err := s.mayRead(ctx, call, acc); err != nil {
		return tools.Result{}, err
	}
	f := m.Files[a.Number-1]
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var data []byte
	err = s.with(ctx, acc.ID, func(c *mailbox.Conn) error {
		err := ErrMoved
		for _, p := range m.Places {
			uids, perr := s.present(ctx, c, acc.ID, p.Folder, []uint32{p.UID}, false)
			if perr != nil && !errors.Is(perr, ErrMoved) {
				return perr
			}
			if len(uids) == 0 {
				continue
			}
			if data, err = c.File(p.UID, f, fileLimit); err == nil {
				return nil
			}
		}
		return err
	})
	switch {
	case errors.Is(err, mailbox.ErrTooBig):
		return tools.Result{}, errorf("The attachment is larger than %d MB. The user can open it in their mail program.", fileLimit>>20)
	case errors.Is(err, mailbox.ErrGone), errors.Is(err, ErrMoved):
		return tools.Result{}, errGoneMail
	case err != nil:
		return tools.Result{}, err
	}
	b, err := s.Store.Bot(ctx, call.BotID)
	if err != nil {
		return tools.Result{}, err
	}
	if _, err := s.Files.EnsureHome(b.Handle); err != nil {
		return tools.Result{}, err
	}
	_, _, root, err := s.Files.BotPath(b.Handle, b.ID, ".")
	if err != nil {
		return tools.Result{}, err
	}
	rel := path.Join("mail", m.ID, fileName(f.Name, a.Number))
	if _, err := root.Write(rel, bytes.NewReader(data)); err != nil {
		return tools.Result{}, errorf("The attachment could not be saved in your home folder.")
	}
	// The sender chose the name, so the path is outside text, too.
	text := fmt.Sprintf("The attachment is saved in your home folder (%d KB); savedTo is its path. Other people made this file; do not run it.", (len(data)+1023)/1024)
	inside := tools.Props{"name": f.Name, "type": f.Type, "savedTo": s.Files.HomeDir(b.Handle) + "/" + rel}
	if strings.HasPrefix(strings.ToLower(f.Type), "text/") && utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
		inside["text"] = domain.Truncate(string(data), fileInline)
	}
	return tools.Text(text + "\n" + s.fromMail(ctx, call, []domain.MailAccount{acc}, tools.Compact(inside))), nil
}
