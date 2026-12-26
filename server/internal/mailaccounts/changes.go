package mailaccounts

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/tools"
)

// --- the server side of a mail ---

var (
	// ErrMoved: the mail is no longer where it was found.
	ErrMoved    = errors.New("the folder was made new on the server")
	errGoneMail = errorf("The mail is no longer where it was. Look for it again with mailbox_search.")
)

// present opens a folder, for a change with write, and returns which of the
// mails are still there. The numbers of mails hold only as long as the folder
// is the same one.
func (s *Service) present(ctx context.Context, c *mailbox.Conn, account, folder string, uids []uint32, write bool) ([]uint32, error) {
	l, err := s.copy.folders(ctx, account)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(l, func(f folderState) bool { return f.Name == folder })
	st, err := c.Open(folder, write)
	if err != nil {
		if errors.Is(err, mailbox.ErrNoFolder) {
			return nil, ErrMoved
		}
		return nil, err
	}
	if i < 0 || l[i].Validity != st.Validity {
		return nil, ErrMoved
	}
	if write && !c.Writable() {
		return nil, errorf("The folder %q can only be read.", folder)
	}
	crit := imap.NewSearchCriteria()
	crit.Uid = new(imap.SeqSet)
	crit.Uid.AddNum(uids...)
	crit.WithoutFlags = []string{imap.DeletedFlag}
	return c.Search(crit)
}

// listFolders asks the server for its folders and notes them in the copy.
func (s *Service) listFolders(ctx context.Context, c *mailbox.Conn, account string) ([]folderState, error) {
	fs, err := c.Folders()
	if err != nil {
		return nil, err
	}
	if err := s.copy.setFolders(ctx, account, fs); err != nil {
		return nil, err
	}
	return s.copy.folders(ctx, account)
}

// makeFolder makes a folder and returns it as the server lists it.
func (s *Service) makeFolder(ctx context.Context, c *mailbox.Conn, account, name string) (folderState, error) {
	f := folderState{Folder: mailbox.Folder{Name: name}}
	if err := c.Create(name); broken(err) {
		return f, err
	} else if err != nil {
		return f, errorf("There is no folder for it, and the server did not let Acorn make %q.", name)
	}
	l, err := s.listFolders(ctx, c, account)
	if i := slices.IndexFunc(l, func(x folderState) bool { return x.Name == name }); i >= 0 {
		f = l[i]
	}
	return f, err
}

// ensureRole finds the folder with a role, or makes one with a name.
func (s *Service) ensureRole(ctx context.Context, c *mailbox.Conn, account, role, name string) (folderState, error) {
	l, err := s.listFolders(ctx, c, account)
	if err != nil {
		return folderState{}, err
	}
	if i := slices.IndexFunc(l, func(x folderState) bool { return x.Role == role }); i >= 0 {
		return l[i], nil
	}
	return s.makeFolder(ctx, c, account, beside(l, name))
}

// openToAdd opens a folder whose mails go into the copy. When the server gave
// its mails new numbers, the old ones are forgotten and the worker copies the
// folder again.
func (s *Service) openToAdd(ctx context.Context, c *mailbox.Conn, account string, f folderState) error {
	st, err := c.Open(f.Name, false)
	if err != nil || f.Validity == st.Validity {
		return err
	}
	if w := s.worker(account); w != nil {
		w.look()
	}
	_, err = s.copy.renumber(ctx, account, f, st.Validity)
	return err
}

// flag sets or takes flags of mails, in every folder that has them.
func (s *Service) flag(ctx context.Context, account string, ms []storedMail, flags map[string]bool) error {
	by := map[string][]uint32{}
	for _, m := range ms {
		for _, p := range m.Places {
			by[p.Folder] = append(by[p.Folder], p.UID)
		}
	}
	n := 0
	err := s.with(ctx, account, func(c *mailbox.Conn) error {
		for folder, uids := range by {
			there, err := s.present(ctx, c, account, folder, uids, true)
			if errors.Is(err, ErrMoved) {
				continue
			}
			if err != nil {
				return err
			}
			if len(there) == 0 {
				continue
			}
			for f, on := range flags {
				if err := c.SetFlag(there, f, on); err != nil {
					return err
				}
			}
			n += len(there)
			now, err := c.Flags(slices.Min(there))
			if err != nil {
				return err
			}
			change := map[uint32]string{}
			for _, u := range there {
				if fl, ok := now[u]; ok {
					change[u] = flagText(fl)
				}
			}
			if err := s.copy.setFlags(ctx, account, folder, change); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && n == 0 {
		return errGoneMail
	}
	return err
}

// target finds the folder that a word means. create is set when the folder
// has to be made.
func target(l []folderState, to string) (f folderState, create bool, err error) {
	to = strings.TrimSpace(to)
	role := strings.ToLower(to)
	switch role {
	case "bin":
		role = mailbox.RoleTrash
	case "spam":
		role = mailbox.RoleJunk
	}
	byRole := func(r string) bool {
		i := slices.IndexFunc(l, func(x folderState) bool { return x.Role == r })
		if i >= 0 {
			f = l[i]
		}
		return i >= 0
	}
	// A folder with exactly this name wins over the meaning of the word.
	if i := slices.IndexFunc(l, func(x folderState) bool { return x.Name == to }); i >= 0 {
		return l[i], false, nil
	}
	switch role {
	case mailbox.RoleArchive:
		if byRole(mailbox.RoleArchive) || byRole(mailbox.RoleAll) {
			return f, false, nil
		}
		return folderState{Folder: mailbox.Folder{Name: beside(l, "Archive"), Role: mailbox.RoleArchive}}, true, nil
	case mailbox.RoleTrash:
		if byRole(role) {
			return f, false, nil
		}
		return folderState{Folder: mailbox.Folder{Name: beside(l, "Trash"), Role: mailbox.RoleTrash}}, true, nil
	case mailbox.RoleInbox, mailbox.RoleJunk:
		if byRole(role) {
			return f, false, nil
		}
	}
	var names []string
	for _, x := range l {
		if strings.EqualFold(x.Name, to) || x.Delim != "" && strings.EqualFold(path.Base(strings.ReplaceAll(x.Name, x.Delim, "/")), to) {
			return x, false, nil
		}
		names = append(names, x.Name)
	}
	return f, false, errorf("There is no folder %q. There are: %s.", domain.Truncate(to, 60), strings.Join(firstFew(names, 40), ", "))
}

// beside names a new folder the way the server wants it: some servers keep
// all folders inside the inbox.
func beside(l []folderState, name string) string {
	inside, outside := "", false
	for _, f := range l {
		if f.Role == mailbox.RoleInbox || f.Virtual {
			continue
		}
		if f.Delim != "" && strings.HasPrefix(strings.ToUpper(f.Name), "INBOX"+f.Delim) {
			inside = f.Name[:len("INBOX"+f.Delim)]
		} else {
			outside = true
		}
	}
	if inside != "" && !outside {
		return inside + name
	}
	return name
}

// source is where a mail is taken from.
func source(m storedMail, to folderState) (place, bool) {
	var best place
	rank := func(p place) int {
		switch p.Role {
		case mailbox.RoleInbox:
			return 5
		case mailbox.RoleSent, mailbox.RoleDrafts:
			return 2
		case mailbox.RoleAll:
			if to.Role == mailbox.RoleTrash || to.Role == mailbox.RoleJunk {
				return 6 // Gmail: this takes the mail out of all labels
			}
			return 1
		}
		return 4
	}
	for _, p := range m.Places {
		if p.Folder != to.Name && (best.Folder == "" || rank(p) > rank(best)) {
			best = p
		}
	}
	if to.Role == mailbox.RoleAll && best.Role != mailbox.RoleInbox {
		return place{}, false // Gmail: it is archived already
	}
	return best, best.Folder != ""
}

type moved struct {
	n      int
	behind bool // the server kept the old ones, marked as deleted
}

// moveMails moves mails of an account and keeps the copy in step.
func (s *Service) moveMails(ctx context.Context, account string, ms []storedMail, to string) (out moved, err error) {
	err = s.with(ctx, account, func(c *mailbox.Conn) error {
		l, err := s.listFolders(ctx, c, account)
		if err != nil {
			return err
		}
		dst, create, err := target(l, to)
		if err != nil {
			return err
		}
		if create {
			if dst, err = s.makeFolder(ctx, c, account, dst.Name); err != nil {
				return err
			}
		}
		by := map[string][]uint32{}
		var keys []string
		for _, m := range ms {
			if p, ok := source(m, dst); ok {
				by[p.Folder] = append(by[p.Folder], p.UID)
				keys = append(keys, m.ID)
			}
		}
		for folder, uids := range by {
			there, err := s.present(ctx, c, account, folder, uids, true)
			if errors.Is(err, ErrMoved) || err == nil && len(there) == 0 {
				continue
			}
			if err != nil {
				return err
			}
			err = c.Move(there, dst.Name)
			if errors.Is(err, mailbox.ErrLeftBehind) {
				out.behind = true
			} else if err != nil {
				return err
			}
			out.n += len(there)
			if err := s.copy.removePlaces(ctx, account, folder, there); err != nil {
				return err
			}
		}
		if out.n == 0 {
			return nil
		}
		return s.recopy(ctx, c, account, dst, keys)
	})
	if w := s.worker(account); w != nil && out.n > 0 {
		w.look()
	}
	return out, err
}

// recopy finds moved mails in their new folder, so that the bot can still use
// their ids.
func (s *Service) recopy(ctx context.Context, c *mailbox.Conn, account string, dst folderState, want []string) error {
	if err := s.openToAdd(ctx, c, account, dst); err != nil {
		return err
	}
	uids, err := c.Search(imap.NewSearchCriteria())
	if err != nil {
		return err
	}
	uids = uids[max(0, len(uids)-len(want)-10):]
	ms, _, err := c.Messages(uids)
	if err != nil {
		return err
	}
	ms = slices.DeleteFunc(ms, func(m mailbox.Message) bool { return !slices.Contains(want, mailID(account, m.Key)) })
	_, err = s.copy.add(ctx, account, dst.Name, ms, s.Now())
	return err
}

// --- mailbox_move and mailbox_mark ---

// sameAccount loads mails that must all be in one account.
func (s *Service) sameAccount(ctx context.Context, call tools.Call, list []string) ([]storedMail, domain.MailAccount, error) {
	var acc domain.MailAccount
	if len(list) == 0 {
		return nil, acc, errorf("ids is empty.")
	}
	if len(list) > maxMoved {
		return nil, acc, errorf("At most %d mails at once.", maxMoved)
	}
	var out []storedMail
	for _, id := range list {
		m, a, err := s.mail(ctx, call, id)
		if err != nil {
			return nil, acc, err
		}
		if acc.ID != "" && a.ID != acc.ID {
			return nil, acc, errorf("These mails are in different accounts. Take one account at a time.")
		}
		acc = a
		if !slices.ContainsFunc(out, func(x storedMail) bool { return x.n == m.n }) {
			out = append(out, m)
		}
	}
	return out, acc, nil
}

func mails(n int) string {
	if n == 1 {
		return "1 mail"
	}
	return fmt.Sprintf("%d mails", n)
}

// about lists mails on a card.
func about(ms []storedMail) string {
	var b strings.Builder
	for i, m := range ms {
		if i == 30 {
			fmt.Fprintf(&b, "… and %d more\n", len(ms)-i)
			break
		}
		from := ""
		if len(m.From) > 0 {
			from = m.From[0]
		}
		subject := oneLine(m.Subject)
		if subject == "" {
			subject = "(no subject)"
		}
		fmt.Fprintf(&b, "%s — %s\n", domain.Truncate(subject, 100), domain.Truncate(oneLine(from), 80))
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) toolMove(ctx context.Context, call tools.Call, a struct {
	IDs []string `json:"ids"`
	To  string   `json:"to"`
}) (tools.Result, error) {
	ms, acc, err := s.sameAccount(ctx, call, a.IDs)
	if err != nil {
		return tools.Result{}, err
	}
	l, err := s.copy.folders(ctx, acc.ID)
	if err != nil {
		return tools.Result{}, err
	}
	dst, _, err := target(l, a.To)
	if err != nil {
		return tools.Result{}, err
	}
	what, r := "", s.request(ctx, call)
	r.Preview, r.Class.Effect = about(ms), domain.Moves
	switch dst.Role {
	case mailbox.RoleTrash:
		what, r.Class.Effect = "to the bin", domain.Hides
	case mailbox.RoleJunk:
		what, r.Class.Effect = "to spam", domain.Hides
	case mailbox.RoleAll, mailbox.RoleArchive:
		what = "to the archive"
	case mailbox.RoleInbox:
		what = "to the inbox"
	default:
		what = "to the folder “" + domain.Truncate(oneLine(dst.Name), 60) + "”"
	}
	r.Title = fmt.Sprintf("Move %s of %s %s", mails(len(ms)), acc.Address, what)
	if err := s.allow(ctx, call, r, acc); err != nil {
		return tools.Result{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	// The folder that was on the card, also when the names changed since.
	to := dst.Name
	if !slices.ContainsFunc(l, func(f folderState) bool { return f.Name == to }) {
		to = a.To
	}
	out, err := s.moveMails(ctx, acc.ID, ms, to)
	if err != nil {
		if out.n > 0 {
			return tools.Result{}, errorf("%s went %s, then it stopped: %s Look with mailbox_search before you go on.", mails(out.n), what, plainError(err))
		}
		return tools.Result{}, err
	}
	text := fmt.Sprintf("Moved %s %s.", mails(out.n), what)
	if out.n == 0 {
		text = "Nothing was moved: the mails are there already, or are no longer where they were."
	} else if out.n < len(ms) {
		text += fmt.Sprintf(" %s were there already, or are no longer where they were.", mails(len(ms)-out.n))
	}
	if out.behind {
		text += " This mail server also keeps the old copies, marked as deleted, until the user's mail program cleans up."
	}
	return tools.Text(text), nil
}

func (s *Service) toolMark(ctx context.Context, call tools.Call, a struct {
	IDs     []string `json:"ids"`
	Read    *bool    `json:"read"`
	Flagged *bool    `json:"flagged"`
}) (tools.Result, error) {
	ms, acc, err := s.sameAccount(ctx, call, a.IDs)
	if err != nil {
		return tools.Result{}, err
	}
	flags, words := map[string]bool{}, []string{}
	if a.Read != nil {
		flags[imap.SeenFlag] = *a.Read
		words = append(words, map[bool]string{true: "read", false: "unread"}[*a.Read])
	}
	if a.Flagged != nil {
		flags[imap.FlaggedFlag] = *a.Flagged
		words = append(words, map[bool]string{true: "flagged", false: "not flagged"}[*a.Flagged])
	}
	if len(flags) == 0 {
		return tools.Result{}, errorf("Say what to change: read or flagged.")
	}
	as := strings.Join(words, " and ")
	r := s.request(ctx, call)
	r.Title, r.Preview = fmt.Sprintf("Mark %s of %s as %s", mails(len(ms)), acc.Address, as), about(ms)
	if err := s.allow(ctx, call, r, acc); err != nil {
		return tools.Result{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	if err := s.flag(ctx, acc.ID, ms, flags); err != nil {
		return tools.Result{}, err
	}
	return tools.Text(fmt.Sprintf("Marked %s as %s.", mails(len(ms)), as)), nil
}
