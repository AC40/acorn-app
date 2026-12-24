package mailaccounts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
)

// States of an account.
const (
	StateConnecting = "connecting"
	StateSyncing    = "syncing" // the first copy is being made
	StateOK         = "ok"
	StateSignIn     = "sign_in" // the user has to do something
	StateOffline    = "offline" // the server cannot be reached; it goes on by itself
)

// Status is how an account does.
type Status struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// Code is "admin_approval" when only an administrator can help.
	Code string `json:"code,omitempty"`
	// Checked is when the inbox was last known to be up to date.
	Checked *time.Time `json:"checked,omitempty"`
	// Done and Total count the mails of the first copy.
	Done  int `json:"done,omitempty"`
	Total int `json:"total,omitempty"`
}

type op struct {
	ctx  context.Context
	f    func(box) error
	done chan error
}

// worker owns the connection of one account. Everything that talks to the
// server goes through it, so that there is one connection and no two things
// at once.
type worker struct {
	s      *Service
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	ended  chan struct{}
	ops    chan op
	poke   chan struct{} // look at all folders now

	mu     sync.Mutex
	status Status
	shown  time.Time // when the apps last heard about the progress

	batch  int
	looked bool
	inbox  uint32 // UIDNEXT of the inbox at the last look
	valid  uint32
}

func newWorker(s *Service, id string) *worker {
	ctx, cancel := context.WithCancel(s.base)
	return &worker{s: s, id: id, ctx: ctx, cancel: cancel, ended: make(chan struct{}), ops: make(chan op), poke: make(chan struct{}, 1),
		status: Status{State: StateConnecting}, batch: s.timing.batch}
}

func (w *worker) state() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

func (w *worker) set(f func(st *Status)) {
	w.mu.Lock()
	old := w.status
	f(&w.status)
	changed := old.State != w.status.State || old.Message != w.status.Message
	if (old.Done != w.status.Done || old.Total != w.status.Total) && time.Since(w.shown) > time.Second {
		changed, w.shown = true, time.Now()
	}
	w.mu.Unlock()
	if changed {
		w.s.publish(w.ctx)
	}
}

func (w *worker) look() {
	select {
	case w.poke <- struct{}{}:
	default:
	}
}

// do runs f in the worker. While the server cannot be reached it makes the
// worker try again at once.
func (w *worker) do(ctx context.Context, f func(box) error) error {
	o := op{ctx: ctx, f: f, done: make(chan error, 1)}
	select {
	case w.ops <- o:
	case <-ctx.Done():
		return ctx.Err()
	case <-w.ctx.Done():
		return errGone
	}
	select {
	case err := <-o.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-w.ended:
		return errGone
	}
}

func (w *worker) serve(c box, o op) error {
	if o.ctx.Err() != nil {
		o.done <- o.ctx.Err()
		return nil
	}
	err := o.f(c)
	o.done <- err
	if broken(err) {
		return err
	}
	return nil
}

func broken(err error) bool {
	return errors.Is(err, mailbox.ErrUnreachable) || errors.Is(err, mailbox.ErrBusy)
}

// plainError is an error in words for people and bots.
func plainError(err error) string {
	switch {
	case errors.Is(err, mailbox.ErrSignIn):
		return "The mail server does not accept the sign-in any more."
	case err == nil:
		return ""
	}
	s := err.Error()
	if s != "" {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return strings.TrimRight(s, ".") + "."
}

func (w *worker) run() {
	defer close(w.ended)
	fails, refused := 0, 0
	var waiting []op // they wait for the connection
	answer := func(err error) {
		for _, o := range waiting {
			o.done <- err
		}
		waiting = nil
	}
	defer func() { answer(errGone) }()
	for w.ctx.Err() == nil {
		acc, err := w.s.Store.MailAccount(w.ctx, w.id)
		if err != nil {
			return
		}
		var c box
		in, _, err := w.s.credentials(w.ctx, acc)
		if err == nil {
			c, err = transportOf(acc).Open(w.ctx, in)
		}
		if err == nil {
			wasOut := refused > 0 || fails > 0
			refused = 0
			f := false
			w.s.told(w.ctx, w.id, &f)
			w.set(func(st *Status) { st.State, st.Message, st.Code = StateOK, "", "" })
			if wasOut && w.s.Arrived != nil {
				w.s.Arrived(w.id)
			}
			l := waiting
			waiting = nil
			start := w.s.Now()
			for i, o := range l {
				if err = w.serve(c, o); err != nil {
					for _, o := range l[i+1:] {
						o.done <- err
					}
					break
				}
			}
			if err == nil {
				err = w.stay(c, acc)
			}
			c.Close()
			if w.ctx.Err() != nil {
				return
			}
			if err != nil {
				w.s.Log.Info("mail: connection ended", "account", w.id, "err", kindOf(err))
			}
			if w.s.Now().Sub(start) > time.Minute {
				fails = 0
			}
		}
		if w.ctx.Err() != nil {
			return
		}
		var wait time.Duration
		if errors.Is(err, mailbox.ErrSignIn) {
			refused++
			answer(errSignIn)
			var ue *UserError
			if errors.As(err, &ue) { // Microsoft gave its reason; asking again changes nothing
				refused = max(refused, len(w.s.timing.signIn)+1)
			}
			if acc.Auth == domain.MailAuthMicrosoft {
				w.s.ms.dropAccess(w.ctx, w.id)
			}
			if refused <= len(w.s.timing.signIn) {
				// Some servers say no for a moment. Ask twice more, slowly,
				// so that no server locks the account.
				wait = w.s.timing.signIn[refused-1]
				w.set(func(st *Status) {
					st.State, st.Message = StateOffline, "The mail server refused the sign-in. Acorn tries once more."
				})
			} else {
				wait = w.s.timing.slow
				help, code := w.signInHelp(acc, err)
				w.set(func(st *Status) { st.State, st.Message, st.Code = StateSignIn, help, code })
				w.tell(acc, help, code)
			}
			w.s.Log.Info("mail: sign-in refused", "account", w.id, "times", refused)
		} else {
			if fails > 0 || !broken(err) {
				answer(err)
			}
			wait = w.s.timing.retry[min(fails, len(w.s.timing.retry)-1)]
			fails++
			if fails > 1 { // a line that breaks once is nothing to show
				w.set(func(st *Status) { st.State, st.Message = StateOffline, plainError(err) })
			}
			if len(waiting) > 0 {
				wait = min(wait, time.Second)
			}
		}
		t := time.NewTimer(wait)
	pause:
		for {
			select {
			case <-w.ctx.Done():
				t.Stop()
				return
			case <-t.C:
				break pause
			case <-w.poke:
				refused = 0 // the user asked for it
				break pause
			case o := <-w.ops:
				if refused > 0 { // another try would only lock the account
					o.done <- errSignIn
					continue
				}
				waiting = append(waiting, o)
				break pause
			}
		}
		t.Stop()
	}
}

// kindOf describes an error for the log, without words of the server, which
// may repeat parts of a mail.
func kindOf(err error) string {
	switch {
	case errors.Is(err, mailbox.ErrBusy):
		return "busy"
	case errors.Is(err, mailbox.ErrUnreachable):
		return "unreachable"
	case errors.Is(err, mailbox.ErrSignIn):
		return "sign-in"
	case errors.Is(err, mailbox.ErrNoFolder):
		return "no folder"
	case errors.Is(err, context.Canceled):
		return "stopped"
	}
	return "other"
}

// signInHelp says what the user has to do, and its code for the apps.
func (w *worker) signInHelp(a domain.MailAccount, err error) (text, code string) {
	if a.Auth == domain.MailAuthMicrosoft {
		var ue *UserError
		switch {
		case errors.As(err, &ue) && ue.Code == CodeAdminApproval:
			return ue.Msg + " " + ue.Hint, ue.Code
		case errors.As(err, &ue):
			return "Microsoft does not accept the sign-in any more. Sign in again.", ""
		}
		msg, hint := notOpened(a.Address) // the sign-in works, the mailbox does not
		return msg + " " + hint, ""
	}
	if p, ok := mailbox.ByHost(a.IMAP.Host); ok && p.PasswordURL != "" {
		return p.Name + " does not accept the app password any more. Make a new one and enter it.", ""
	}
	return "The mail server does not accept the password any more. Enter the new one.", ""
}

func (w *worker) tell(a domain.MailAccount, help, code string) {
	yes := true
	if w.s.told(w.ctx, w.id, &yes) || w.s.Notify == nil {
		return
	}
	title := "Mail: sign in again"
	if code == CodeAdminApproval {
		title = "Mail: an administrator must approve Acorn"
	}
	_, _ = w.s.Notify.Notify(w.ctx, "", title, a.Address+": "+help+" You find it in Settings › Connections.", nil)
}

// stay keeps the connection: it copies what is new, waits for news and runs
// what others ask for. It returns when the connection is broken.
func (w *worker) stay(c box, acc domain.MailAccount) error {
	if acc.Sending == domain.MailSendingUnknown || acc.Sending == domain.MailSendingBlocked {
		w.s.setUpSending(w.ctx, acc.ID)
	}
	if err := w.all(c); err != nil {
		return err
	}
	next := time.Now().Add(w.s.timing.folders)
	for {
		if err := w.lookInbox(c); err != nil {
			return err
		}
		if c.Current() != "INBOX" {
			if _, err := c.Open("INBOX", false); err != nil {
				return err
			}
		}
		stop, idle := make(chan struct{}), make(chan error, 1)
		go func() { idle <- c.Idle(stop) }()
		t := time.NewTimer(time.Until(next))
		var err error
		select {
		case <-w.ctx.Done():
			close(stop)
			<-idle
			t.Stop()
			return w.ctx.Err()
		case o := <-w.ops:
			close(stop)
			if err = <-idle; err == nil {
				err = w.serve(c, o)
			} else {
				o.done <- err
			}
		case <-w.poke:
			close(stop)
			if err = <-idle; err == nil {
				err = w.all(c)
			}
		case <-t.C:
			close(stop)
			if err = <-idle; err == nil {
				err = w.all(c)
			}
			next = time.Now().Add(w.s.timing.folders)
		case err = <-idle:
		}
		t.Stop()
		if err != nil {
			return err
		}
	}
}

// drain runs what waits, between two steps of the copy.
func (w *worker) drain(c box) error {
	for {
		select {
		case o := <-w.ops:
			if err := w.serve(c, o); err != nil {
				return err
			}
		case <-w.ctx.Done():
			return w.ctx.Err()
		default:
			return nil
		}
	}
}

// account reads the settings again; the user may have changed them.
func (w *worker) account() (domain.MailAccount, bool) {
	a, err := w.s.Store.MailAccount(w.ctx, w.id)
	return a, err == nil
}

// lookInbox checks the inbox after news.
func (w *worker) lookInbox(c box) error {
	st, err := c.Open("INBOX", false)
	if err != nil {
		if errors.Is(err, mailbox.ErrNoFolder) {
			return nil
		}
		return err
	}
	// The first look counts as news: mail can have come before it.
	fresh := !w.looked || w.valid != st.Validity || st.UIDNext > w.inbox
	w.looked, w.valid, w.inbox = true, st.Validity, st.UIDNext
	now := w.s.Now()
	if a, ok := w.account(); ok && copied(a) {
		if l, err := w.s.copy.folders(w.ctx, w.id); err == nil {
			if i := slices.IndexFunc(l, func(f folderState) bool { return f.Role == mailbox.RoleInbox }); i >= 0 {
				if err := w.folder(c, l[i], w.since(), nil); err != nil && !errors.Is(err, mailbox.ErrNoFolder) {
					return err
				}
			}
		}
	}
	w.set(func(st *Status) { st.State, st.Message, st.Checked = StateOK, "", &now })
	if fresh && w.s.Arrived != nil {
		w.s.Arrived(w.id)
	}
	return nil
}

// catchUp copies what is new in one folder now. The inbox is copied when
// something comes, the other folders only every few minutes. Before the first
// copy is complete it does nothing: that one takes the new mail first.
func (w *worker) catchUp(c box, folder string) error {
	if a, ok := w.account(); !ok || !copied(a) || !w.s.copy.state(w.ctx, w.id).Complete {
		return nil
	}
	l, err := w.s.copy.folders(w.ctx, w.id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(l, func(f folderState) bool { return f.Name == folder })
	if i < 0 {
		return nil
	}
	if err := w.folder(c, l[i], w.since(), nil); err != nil && !errors.Is(err, mailbox.ErrNoFolder) {
		return err
	}
	return nil
}

func (w *worker) since() time.Time {
	d := w.s.Now().AddDate(0, 0, -w.s.KeepDays(w.ctx))
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
}

// wanted picks the folders that are copied. Gmail shows every mail in "All
// Mail"; its other folders are labels on the same mails.
func wanted(list []folderState) []folderState {
	all := slices.ContainsFunc(list, func(f folderState) bool { return f.Role == mailbox.RoleAll })
	var out []folderState
	for _, f := range list {
		switch f.Role {
		case mailbox.RoleTrash, mailbox.RoleJunk:
			continue
		case mailbox.RoleInbox, mailbox.RoleSent, mailbox.RoleDrafts, mailbox.RoleAll:
		default:
			if all || f.Virtual {
				continue
			}
		}
		out = append(out, f)
	}
	rank := map[string]int{mailbox.RoleInbox: 0, mailbox.RoleSent: 1, mailbox.RoleArchive: 2, mailbox.RoleDrafts: 3, "": 4, mailbox.RoleAll: 5}
	slices.SortStableFunc(out, func(a, b folderState) int { return rank[a.Role] - rank[b.Role] })
	return out
}

// all looks at every folder and copies what is new.
func (w *worker) all(c box) error {
	a, ok := w.account()
	if !ok || !copied(a) {
		if st := w.s.copy.state(w.ctx, w.id); st.Mails > 0 || !st.Checked.IsZero() {
			return w.s.copy.forget(w.ctx, w.id) // no bot reads it any more
		}
		return nil
	}
	fs, err := c.Folders()
	if err != nil {
		return err
	}
	if err := w.s.copy.setFolders(w.ctx, w.id, fs); err != nil {
		return err
	}
	l, err := w.s.copy.folders(w.ctx, w.id)
	if err != nil {
		return err
	}
	since := w.since()
	was := w.s.copy.state(w.ctx, w.id)
	first := !was.Complete || since.Before(was.Since)
	if first {
		w.set(func(st *Status) { st.State, st.Message = StateSyncing, "" })
	}
	done, total := 0, 0
	progress := func(n, of int) {
		if first {
			done, total = done+n, total+of
			w.set(func(st *Status) { st.Done, st.Total = done, total })
		}
	}
	for _, f := range wanted(l) {
		err := w.folder(c, f, since, progress)
		if errors.Is(err, mailbox.ErrNoFolder) {
			continue // it went away in the meantime
		}
		if err != nil {
			return err
		}
	}
	if err := w.s.copy.clean(w.ctx, w.id, w.s.Now().Add(-7*24*time.Hour)); err != nil {
		return err
	}
	err = w.s.copy.setState(w.ctx, w.id, copyState{Complete: true, Checked: w.s.Now(), Since: since})
	w.set(func(st *Status) { st.State, st.Message, st.Done, st.Total = StateOK, "", 0, 0 })
	return err
}

// maxPerFolder bounds the copy of one folder.
const maxPerFolder = 20_000

// folder brings the copy of one folder up to date, the newest mail first.
func (w *worker) folder(c box, f folderState, since time.Time, progress func(n, of int)) error {
	st, err := c.Open(f.Name, false)
	if err != nil {
		return err
	}
	now := w.s.Now()
	flagsDue := now.Sub(f.FlagsAt) >= w.s.timing.flags
	if f.Validity != 0 && f.Validity != st.Validity {
		if err := w.s.copy.emptyFolder(w.ctx, w.id, f.Name); err != nil {
			return err
		}
		f.Skipped = nil
		flagsDue = true
	}
	if st.UIDNext != 0 && f.Validity == st.Validity && f.UIDNext == st.UIDNext && f.Messages == st.Messages && f.Since.Equal(since) && !flagsDue {
		return nil // nothing came and nothing went
	}
	crit := imap.NewSearchCriteria()
	crit.Since = since
	uids, err := c.Search(crit)
	if err != nil {
		return err
	}
	if len(uids) > maxPerFolder {
		uids = uids[len(uids)-maxPerFolder:]
	}
	have, held, err := w.s.copy.places(w.ctx, w.id, f.Name)
	if err != nil {
		return err
	}
	there := make(map[uint32]bool, len(uids))
	var missing []uint32
	for _, u := range slices.Backward(uids) {
		there[u] = true
		if _, ok := have[u]; (!ok || held[u]) && !slices.Contains(f.Skipped, u) {
			missing = append(missing, u)
		}
	}
	var gone []uint32
	for u := range have {
		if !there[u] && !held[u] {
			gone = append(gone, u)
		}
	}
	if err := w.s.copy.removePlaces(w.ctx, w.id, f.Name, gone); err != nil {
		return err
	}
	if progress != nil && len(missing) > 0 {
		progress(0, len(missing))
	}
	for len(missing) > 0 {
		n := min(w.batch, len(missing))
		part := missing[:n]
		start := time.Now()
		ms, failed, err := c.Messages(part)
		if err != nil {
			if broken(err) {
				w.batch = max(1, w.batch/4) // the next try takes smaller steps
			}
			return err
		}
		switch d := time.Since(start); {
		case d > 5*time.Second:
			w.batch = max(1, w.batch/2)
		case d < time.Second:
			w.batch = min(100, w.batch*2)
		}
		if _, err := w.s.copy.add(w.ctx, w.id, f.Name, ms, time.Time{}); err != nil {
			return err
		}
		f.Skipped = append(f.Skipped, failed...)
		missing = missing[n:]
		if progress != nil {
			progress(n, 0)
		}
		if len(missing) > 0 {
			if err := w.drain(c); err != nil {
				return err
			}
			if c.Current() != f.Name { // someone used the connection
				again, err := c.Open(f.Name, false)
				if err != nil {
					return err
				}
				if again.Validity != st.Validity {
					return nil // the next look starts anew
				}
			}
		}
	}
	if flagsDue && len(uids) > 0 {
		flags, err := c.Flags(uids[0])
		if err != nil {
			return err
		}
		change := map[uint32]string{}
		for u, fl := range flags {
			if old, ok := have[u]; ok && old != flagText(fl) {
				change[u] = flagText(fl)
			}
		}
		if err := w.s.copy.setFlags(w.ctx, w.id, f.Name, change); err != nil {
			return err
		}
	}
	if flagsDue {
		f.FlagsAt = now
	}
	f.Status, f.Since = st, since
	return w.s.copy.saveFolder(w.ctx, w.id, f)
}
