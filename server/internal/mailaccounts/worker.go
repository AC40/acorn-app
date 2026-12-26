package mailaccounts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/store"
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
	Code ErrorCode `json:"code,omitempty"`
	// Checked is when the inbox was last known to be up to date.
	Checked *time.Time `json:"checked,omitempty"`
	// Done and Total count the mails of the first copy.
	Done  int `json:"done,omitempty"`
	Total int `json:"total,omitempty"`
}

// op is a call that wants the connection. The worker answers every op that it
// took out of the channel, also when it does not run it.
type op struct {
	f     func(*mailbox.Conn) error
	taken atomic.Bool
	done  chan error
}

// take decides who has the op: the worker that begins it, or the caller that
// gives up before.
func (o *op) take() bool { return o.taken.CompareAndSwap(false, true) }

// worker owns the connection of one account. Everything that talks to the
// server goes through it, so that there is one connection and no two things
// at once.
type worker struct {
	s      *Service
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	ended  chan struct{}
	ops    chan *op
	poke   chan struct{} // look at all folders now

	mu     sync.Mutex
	status Status
	shown  time.Time // when the apps last heard about the progress

	// Only run and what it calls use these.
	waiting []*op // they wait for the connection
	backoff backoff
	batch   int
	looked  bool
	inbox   uint32 // UIDNEXT of the inbox at the last look
	valid   uint32
}

func newWorker(s *Service, id string) *worker {
	ctx, cancel := context.WithCancel(s.base)
	return &worker{s: s, id: id, ctx: ctx, cancel: cancel, ended: make(chan struct{}), ops: make(chan *op), poke: make(chan struct{}, 1),
		status: Status{State: StateConnecting}, backoff: backoff{timing: s.timing}, batch: s.timing.batch}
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
// worker try again at once. f writes to variables of the caller, so do does
// not return while f runs; what has not begun when ctx ends never begins.
func (w *worker) do(ctx context.Context, f func(*mailbox.Conn) error) error {
	o := &op{f: f, done: make(chan error, 1)}
	select {
	case w.ops <- o:
	case <-ctx.Done():
		return ctx.Err()
	case <-w.ended:
		return errGone
	}
	select {
	case err := <-o.done:
		return err
	case <-ctx.Done():
		if o.take() {
			return ctx.Err()
		}
	}
	return <-o.done
}

// serve runs an op. It returns an error only when the connection is broken.
func (w *worker) serve(c *mailbox.Conn, o *op) error {
	if !o.take() {
		return nil
	}
	err := o.f(c)
	o.done <- err
	if broken(err) {
		return err
	}
	return nil
}

// answer gives an error to all who wait for the connection.
func (w *worker) answer(err error) {
	for _, o := range w.waiting {
		o.done <- err
	}
	w.waiting = nil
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

// run keeps the account connected until the worker is stopped or the account
// is gone.
func (w *worker) run() {
	defer close(w.ended)
	defer func() { w.answer(errGone) }()
	for w.ctx.Err() == nil {
		acc, err := w.account()
		if errors.Is(err, errGone) {
			return
		}
		if err == nil {
			err = w.session(acc)
		}
		if w.ctx.Err() != nil || errors.Is(err, errGone) || !w.pause(w.next(acc, err)) {
			return
		}
	}
}

// session connects and stays connected. It returns why it ended.
func (w *worker) session(acc domain.MailAccount) error {
	in, _, err := w.s.credentials(w.ctx, acc)
	if err != nil {
		return err
	}
	c, err := mailbox.Dial(w.ctx, in)
	if err != nil {
		return err
	}
	defer c.Close()
	start, wasOut := w.s.Now(), w.backoff.out()
	w.backoff.refused = 0
	w.s.clearTold(w.ctx, w.id)
	w.set(func(st *Status) { st.State, st.Message, st.Code = StateOK, "", "" })
	if wasOut {
		w.s.Arrived(w.id)
	}
	for len(w.waiting) > 0 && err == nil {
		o := w.waiting[0]
		w.waiting = w.waiting[1:]
		err = w.serve(c, o)
	}
	if err != nil {
		w.answer(err)
	} else {
		err = w.stay(c, acc)
	}
	if w.ctx.Err() == nil {
		w.s.Log.Info("mail: connection ended", "account", w.id, "err", kindOf(err))
	}
	if w.s.Now().Sub(start) > time.Minute {
		w.backoff.fails = 0
	}
	return err
}

// backoff counts what went wrong and says how long to wait.
type backoff struct {
	timing  timing
	fails   int // connections that ended since the last one that lasted
	refused int // sign-ins that the server did not take, one after the other
}

func (b *backoff) out() bool { return b.fails > 0 || b.refused > 0 }

func (b *backoff) failed() time.Duration {
	wait := b.timing.retry[min(b.fails, len(b.timing.retry)-1)]
	b.fails++
	return wait
}

// signInRefused reports whether to try again soon. Some servers say no for a
// moment, so Acorn asks again, but few times and slowly, so that no server
// locks the account. final: the server gave a reason that asking does not
// change.
func (b *backoff) signInRefused(final bool) (wait time.Duration, again bool) {
	b.refused++
	if final {
		b.refused = max(b.refused, len(b.timing.signIn)+1)
	}
	if b.refused <= len(b.timing.signIn) {
		return b.timing.signIn[b.refused-1], true
	}
	return b.timing.slow, false
}

// next takes in why the connection ended: it tells those who wait, the apps
// and the user, and says how long to wait before the next try.
func (w *worker) next(acc domain.MailAccount, err error) time.Duration {
	if errors.Is(err, mailbox.ErrSignIn) {
		w.answer(errSignIn)
		if acc.Auth == domain.MailAuthMicrosoft {
			w.s.ms.dropAccess(w.ctx, w.id)
		}
		var ue *UserError // Microsoft gave its reason
		wait, again := w.backoff.signInRefused(errors.As(err, &ue))
		w.s.Log.Info("mail: sign-in refused", "account", w.id, "times", w.backoff.refused)
		if again {
			w.set(func(st *Status) {
				st.State, st.Message = StateOffline, "The mail server refused the sign-in. Acorn tries once more."
			})
			return wait
		}
		help, code := w.signInHelp(acc, err)
		w.set(func(st *Status) { st.State, st.Message, st.Code = StateSignIn, help, code })
		w.tell(acc, help, code)
		return wait
	}
	first := w.backoff.fails == 0
	if !first || !broken(err) {
		w.answer(err)
	}
	wait := w.backoff.failed()
	if !first { // a line that breaks once is nothing to show
		w.set(func(st *Status) { st.State, st.Message = StateOffline, plainError(err) })
	}
	if len(w.waiting) > 0 {
		return min(wait, time.Second)
	}
	return wait
}

// pause waits before the next try. A call or the user ends it early. It
// returns false when the worker is stopped.
func (w *worker) pause(wait time.Duration) bool {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return false
		case <-t.C:
			return true
		case <-w.poke:
			w.backoff.refused = 0 // the user asked for it
			return true
		case o := <-w.ops:
			if w.backoff.refused == 0 {
				w.waiting = append(w.waiting, o)
				return true
			}
			o.done <- errSignIn // another try would only lock the account
		}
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
func (w *worker) signInHelp(a domain.MailAccount, err error) (text string, code ErrorCode) {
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

func (w *worker) tell(a domain.MailAccount, help string, code ErrorCode) {
	if !w.s.markTold(w.ctx, w.id) {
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
func (w *worker) stay(c *mailbox.Conn, acc domain.MailAccount) error {
	if acc.Sending == domain.MailSendingUnknown || acc.Sending == domain.MailSendingBlocked {
		w.s.setUpSending(w.ctx, acc)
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
func (w *worker) drain(c *mailbox.Conn) error {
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
func (w *worker) account() (domain.MailAccount, error) {
	a, err := w.s.Store.MailAccount(w.ctx, w.id)
	if errors.Is(err, store.ErrNotFound) {
		return a, errGone
	}
	return a, err
}

// lookInbox checks the inbox after news.
func (w *worker) lookInbox(c *mailbox.Conn) error {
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
	a, err := w.account()
	if err != nil {
		return err
	}
	if copied(a) {
		if err := w.one(c, func(f folderState) bool { return f.Role == mailbox.RoleInbox }); err != nil {
			return err
		}
	}
	w.set(func(st *Status) { st.State, st.Message, st.Checked = StateOK, "", &now })
	if fresh {
		w.s.Arrived(w.id)
	}
	return nil
}

// catchUp copies what is new in one folder now. The inbox is copied when
// something comes, the other folders only every few minutes. Before the first
// copy is complete it does nothing: that one takes the new mail first.
func (w *worker) catchUp(c *mailbox.Conn, folder string) error {
	a, err := w.account()
	if err != nil {
		return err
	}
	if !copied(a) || !w.s.copy.state(w.ctx, w.id).Complete {
		return nil
	}
	return w.one(c, func(f folderState) bool { return f.Name == folder })
}

// one copies what is new in the first folder that is meant, if there is one.
func (w *worker) one(c *mailbox.Conn, meant func(folderState) bool) error {
	l, err := w.s.copy.folders(w.ctx, w.id)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(l, meant); i >= 0 {
		if err := w.folder(c, l[i].Name, w.since(), nil); !errors.Is(err, mailbox.ErrNoFolder) {
			return err
		}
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
func (w *worker) all(c *mailbox.Conn) error {
	a, err := w.account()
	if err != nil {
		return err
	}
	if !copied(a) {
		if st := w.s.copy.state(w.ctx, w.id); st.Mails > 0 || !st.Checked.IsZero() {
			return w.s.copy.forget(w.ctx, w.id) // no bot reads it any more
		}
		return nil
	}
	l, err := w.s.listFolders(w.ctx, c, w.id)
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
	refused := 0
	for _, f := range wanted(l) {
		err := w.folder(c, f.Name, since, progress)
		if errors.Is(err, mailbox.ErrNoFolder) {
			continue // it went away in the meantime
		}
		var no *mailbox.StatusError
		if errors.As(err, &no) {
			refused++ // the next look asks again; the other folders do not wait for it
			continue
		}
		if err != nil {
			return err
		}
	}
	if err := w.s.copy.clean(w.ctx, w.id, w.s.Now()); err != nil {
		return err
	}
	if refused > 0 {
		w.s.Log.Warn("mail: the server does not open some folders", "account", w.id, "folders", refused)
	}
	err = w.s.copy.setState(w.ctx, w.id, copyState{Complete: !first || refused == 0, Checked: w.s.Now(), Since: since})
	w.set(func(st *Status) { st.State, st.Message, st.Done, st.Total = StateOK, "", 0, 0 })
	return err
}

// maxPerFolder bounds the copy of one folder.
const maxPerFolder = 20_000

// folder brings the copy of one folder up to date, the newest mail first.
func (w *worker) folder(c *mailbox.Conn, name string, since time.Time, progress func(n, of int)) error {
	st, err := c.Open(name, false)
	if err != nil {
		return err
	}
	// The state as it is at this moment: a call that ran while the folder
	// before was copied can have put mails into this one.
	l, err := w.s.copy.folders(w.ctx, w.id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(l, func(f folderState) bool { return f.Name == name })
	if i < 0 {
		return mailbox.ErrNoFolder
	}
	f := l[i]
	if f.Validity != st.Validity {
		if f, err = w.s.copy.renumber(w.ctx, w.id, f, st.Validity); err != nil {
			return err
		}
	}
	now := w.s.Now()
	flagsDue := now.Sub(f.FlagsAt) >= w.s.timing.flags
	if st.UIDNext != 0 && f.UIDNext == st.UIDNext && f.Messages == st.Messages && f.Since.Equal(since) && !flagsDue {
		return nil // nothing came and nothing went
	}
	crit := imap.NewSearchCriteria()
	crit.Since = since
	uids, err := c.Search(crit)
	if err != nil {
		return err
	}
	uids = uids[max(0, len(uids)-maxPerFolder):]
	have, held, err := w.s.copy.places(w.ctx, w.id, f.Name)
	if err != nil {
		return err
	}
	there := make(map[uint32]bool, len(uids))
	var missing, gone []uint32
	for _, u := range slices.Backward(uids) {
		there[u] = true
		if _, ok := have[u]; (!ok || held[u]) && !slices.Contains(f.Skipped, u) {
			missing = append(missing, u)
		}
	}
	for u := range have {
		if !there[u] && !held[u] {
			gone = append(gone, u)
		}
	}
	if err := w.s.copy.removePlaces(w.ctx, w.id, f.Name, gone); err != nil {
		return err
	}
	failed, err := w.fetch(c, f.Name, st.Validity, missing, progress)
	if errors.Is(err, ErrMoved) {
		return nil // the next look starts anew
	}
	if err != nil {
		return err
	}
	f.Skipped = append(f.Skipped, failed...)
	if flagsDue {
		if err := w.refreshFlags(c, f.Name, uids, have); err != nil {
			return err
		}
		f.FlagsAt = now
	}
	f.Status, f.Since = st, since
	return w.s.copy.saveFolder(w.ctx, w.id, f)
}

// fetch copies mails of the open folder in steps, and runs what waits between
// two of them. failed names those that the server does not hand over.
func (w *worker) fetch(c *mailbox.Conn, folder string, validity uint32, uids []uint32, progress func(n, of int)) (failed []uint32, err error) {
	if progress == nil {
		progress = func(int, int) {}
	}
	progress(0, len(uids))
	for len(uids) > 0 {
		part := uids[:min(w.batch, len(uids))]
		uids = uids[len(part):]
		start := time.Now()
		ms, bad, err := c.Messages(part)
		if err != nil {
			if broken(err) {
				w.batch = max(1, w.batch/4) // the next try takes smaller steps
			}
			return nil, err
		}
		switch d := time.Since(start); {
		case d > 5*time.Second:
			w.batch = max(1, w.batch/2)
		case d < time.Second:
			w.batch = min(100, w.batch*2)
		}
		if _, err := w.s.copy.add(w.ctx, w.id, folder, ms, time.Time{}); err != nil {
			return nil, err
		}
		failed = append(failed, bad...)
		progress(len(part), 0)
		if len(uids) == 0 {
			break
		}
		if err := w.drain(c); err != nil {
			return nil, err
		}
		if c.Current() != folder { // someone used the connection
			again, err := c.Open(folder, false)
			if err != nil {
				return nil, err
			}
			if again.Validity != validity {
				return nil, ErrMoved
			}
		}
	}
	return failed, nil
}

// refreshFlags takes over what other mail programs marked. have holds the
// flags of the copy.
func (w *worker) refreshFlags(c *mailbox.Conn, folder string, uids []uint32, have map[uint32]string) error {
	if len(uids) == 0 {
		return nil
	}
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
	return w.s.copy.setFlags(w.ctx, w.id, folder, change)
}
