package mailaccounts

import (
	"context"
	"errors"
	"maps"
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

const (
	StateConnecting = "connecting"
	StateSyncing    = "syncing"
	StateOK         = "ok"
	StateSignIn     = "sign_in"
	StateOffline    = "offline"
)

type Status struct {
	State   string     `json:"state"`
	Message string     `json:"message,omitempty"`
	Code    ErrorCode  `json:"code,omitempty"`
	Checked *time.Time `json:"checked,omitempty"`
	Done    int        `json:"done,omitempty"`
	Total   int        `json:"total,omitempty"`
}

type op struct {
	f     func(*mailbox.Conn) error
	taken atomic.Bool
	done  chan error
}

func (o *op) take() bool { return o.taken.CompareAndSwap(false, true) }

type worker struct {
	s      *Service
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	ended  chan struct{}
	ops    chan *op
	poke   chan struct{}

	mu     sync.Mutex
	status Status
	shown  time.Time

	loop loopState
}

type loopState struct {
	waiting []*op
	backoff backoff
	batch   int
	looked  bool
	inbox   uint32
	valid   uint32
}

func newWorker(s *Service, id string) *worker {
	ctx, cancel := context.WithCancel(s.base)
	return &worker{s: s, id: id, ctx: ctx, cancel: cancel, ended: make(chan struct{}), ops: make(chan *op), poke: make(chan struct{}, 1),
		status: Status{State: StateConnecting}, loop: loopState{backoff: backoff{timing: s.timing}, batch: s.timing.batch}}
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

func (w *worker) answer(err error) {
	for _, o := range w.loop.waiting {
		o.done <- err
	}
	w.loop.waiting = nil
}

func broken(err error) bool {
	return errors.Is(err, mailbox.ErrUnreachable) || errors.Is(err, mailbox.ErrBusy)
}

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
	start, wasOut := w.s.Now(), w.loop.backoff.out()
	w.loop.backoff.refused = 0
	w.s.clearTold(w.ctx, w.id)
	w.set(func(st *Status) { st.State, st.Message, st.Code = StateOK, "", "" })
	if wasOut {
		w.s.Arrived(w.id)
	}
	for len(w.loop.waiting) > 0 && err == nil {
		o := w.loop.waiting[0]
		w.loop.waiting = w.loop.waiting[1:]
		err = w.serve(c, o)
	}
	if err != nil {
		w.answer(err)
	} else {
		err = w.stay(c, acc)
	}
	if w.ctx.Err() == nil {
		w.s.Log.Info("mail: connection ended", "account", w.id, "err", kindForLog(err))
	}
	if w.s.Now().Sub(start) > time.Minute {
		w.loop.backoff.fails = 0
	}
	return err
}

type backoff struct {
	timing  timing
	fails   int
	refused int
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

func (w *worker) next(acc domain.MailAccount, err error) time.Duration {
	if errors.Is(err, mailbox.ErrSignIn) {
		w.answer(errSignIn)
		if acc.Auth == domain.MailAuthMicrosoft {
			w.s.ms.dropAccess(w.ctx, w.id)
		}
		var ue *UserError
		wait, again := w.loop.backoff.signInRefused(errors.As(err, &ue))
		w.s.Log.Info("mail: sign-in refused", "account", w.id, "times", w.loop.backoff.refused)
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
	first := w.loop.backoff.fails == 0
	if !first || !broken(err) {
		w.answer(err)
	}
	wait := w.loop.backoff.failed()
	if !first {
		w.set(func(st *Status) { st.State, st.Message = StateOffline, plainError(err) })
	}
	if len(w.loop.waiting) > 0 {
		return min(wait, time.Second)
	}
	return wait
}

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
			w.loop.backoff.refused = 0
			return true
		case o := <-w.ops:
			if w.loop.backoff.refused == 0 {
				w.loop.waiting = append(w.loop.waiting, o)
				return true
			}
			o.done <- errSignIn
		}
	}
}

func kindForLog(err error) string {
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

func (w *worker) signInHelp(a domain.MailAccount, err error) (text string, code ErrorCode) {
	if a.Auth == domain.MailAuthMicrosoft {
		var ue *UserError
		switch {
		case errors.As(err, &ue) && ue.Code == CodeAdminApproval:
			return ue.Msg + " " + ue.Hint, ue.Code
		case errors.As(err, &ue):
			return "Microsoft does not accept the sign-in any more. Sign in again.", ""
		}
		msg, hint := notOpened(a.Address)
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

func (w *worker) account() (domain.MailAccount, error) {
	a, err := w.s.Store.MailAccount(w.ctx, w.id)
	if errors.Is(err, store.ErrNotFound) {
		return a, errGone
	}
	return a, err
}

func (w *worker) lookInbox(c *mailbox.Conn) error {
	st, err := c.Open("INBOX", false)
	if err != nil {
		if errors.Is(err, mailbox.ErrNoFolder) {
			return nil
		}
		return err
	}
	fresh := !w.loop.looked || w.loop.valid != st.Validity || st.UIDNext > w.loop.inbox
	w.loop.looked, w.loop.valid, w.loop.inbox = true, st.Validity, st.UIDNext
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

func (w *worker) all(c *mailbox.Conn) error {
	a, err := w.account()
	if err != nil {
		return err
	}
	if !copied(a) {
		if st := w.s.copy.state(w.ctx, w.id); st.Mails > 0 || !st.Checked.IsZero() {
			return w.s.copy.forget(w.ctx, w.id)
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
			continue
		}
		var no *mailbox.StatusError
		if errors.As(err, &no) {
			refused++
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

const maxPerFolder = 20_000

func (w *worker) folder(c *mailbox.Conn, name string, since time.Time, progress func(n, of int)) error {
	st, err := c.Open(name, false)
	if err != nil {
		return err
	}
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
		return nil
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
		return nil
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

func (w *worker) fetch(c *mailbox.Conn, folder string, validity uint32, uids []uint32, progress func(n, of int)) (failed []uint32, err error) {
	if progress == nil {
		progress = func(int, int) {}
	}
	progress(0, len(uids))
	for len(uids) > 0 {
		part := uids[:min(w.loop.batch, len(uids))]
		uids = uids[len(part):]
		start := time.Now()
		ms, bad, err := c.Messages(part)
		if err != nil {
			if broken(err) {
				w.loop.batch = max(1, w.loop.batch/4)
			}
			return nil, err
		}
		switch d := time.Since(start); {
		case d > 5*time.Second:
			w.loop.batch = max(1, w.loop.batch/2)
		case d < time.Second:
			w.loop.batch = min(100, w.loop.batch*2)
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
		if c.Current() != folder {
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

func (w *worker) refreshFlags(c *mailbox.Conn, folder string, uids []uint32, have map[uint32]string) error {
	if len(uids) == 0 {
		return nil
	}
	change := map[uint32]string{}
	err := c.Flags(uids[0], func(u uint32, flags []string) {
		if _, ok := have[u]; ok {
			change[u] = flagText(flags)
		}
	})
	if err != nil {
		return err
	}
	maps.DeleteFunc(change, func(u uint32, now string) bool { return have[u] == now })
	return w.s.copy.setFlags(w.ctx, w.id, folder, change)
}
