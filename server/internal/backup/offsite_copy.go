package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"slices"
	"sync/atomic"
	"time"
)

// offsiteStall ends a transfer that does not move.
const offsiteStall = 10 * time.Minute

// CopyNow copies the newest backup in the background.
func (s *Service) CopyNow(ctx context.Context) error {
	o, err := s.offsite(ctx)
	if err != nil {
		return err
	}
	if !o.On {
		return &Problem{"invalid_input", "Copies to another place are off.", "Turn them on first."}
	}
	bs, err := s.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(bs, func(b Backup) bool {
		return !b.Locked && b.Problem == "" && (b.Kind == KindAuto || b.Kind == KindManual)
	})
	if i < 0 {
		return &Problem{"nothing_to_copy", "There is no backup to copy yet.", "Make a backup first."}
	}
	jctx, err := s.beginCopy(s.life)
	if err != nil {
		return err
	}
	s.running.Go(func() {
		defer s.end()
		s.copyOut(jctx, bs[i].ID)
	})
	return nil
}

func (s *Service) beginCopy(parent context.Context) (context.Context, error) {
	ctx, err := s.begin(parent, JobCopy, "Reaching the other place")
	if err == nil {
		s.changed()
	}
	return ctx, err
}

// cancelCopy stops a copy that runs.
func (s *Service) cancelCopy() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.Kind == JobCopy {
		s.cancel(errCancelled)
	}
}

// wantCopy remembers that a new automatic backup has to be copied.
func (s *Service) wantCopy(ctx context.Context, id string) {
	o, err := s.offsite(ctx)
	if err == nil && o.On {
		err = s.setOffsiteState(ctx, o, func(st *offsiteState) { st.Pending, st.LastTry = id, time.Time{} })
	}
	if err != nil {
		s.Log.Error("backup: note that a copy is due", "id", id, "err", err)
	}
}

// copyDue copies the backup that still has no copy: at once after it was made,
// then every hour until it works.
func (s *Service) copyDue(ctx context.Context) {
	id, err := s.dueCopy(ctx)
	if err != nil {
		s.Log.Error("backup: look for a copy that is due", "err", err)
	}
	if id == "" {
		return
	}
	jctx, err := s.beginCopy(ctx)
	if err != nil {
		return // busy: the next minute tries again
	}
	defer s.end()
	s.copyOut(jctx, id)
}

// dueCopy is the backup to copy now ("" for none). It tells the user when
// there was no copy for days.
func (s *Service) dueCopy(ctx context.Context) (string, error) {
	o, st, err := s.offsiteNow(ctx)
	if err != nil || !o.On {
		return "", err
	}
	c, err := s.Settings(ctx)
	if err != nil {
		return "", err
	}
	if !st.ToldLate && s.late(st, c.Every) {
		// Without this note the user would hear of it every minute.
		if err := s.setOffsiteState(ctx, o, func(st *offsiteState) { st.ToldLate = true }); err != nil {
			return "", err
		}
		s.note(ctx, "No backup was copied to the other place for days", "Your backups are only on the server now. Settings › Backup & Storage shows why.")
		s.changed()
	}
	if st.Pending == "" || s.Now().Sub(st.LastTry) < offsiteRetry {
		return "", nil
	}
	if _, err := s.Path(st.Pending); err == nil {
		return st.Pending, nil
	}
	bs, err := s.List() // it was removed meanwhile: then the newest one
	if err != nil {
		return "", err
	}
	if i := slices.IndexFunc(bs, func(b Backup) bool { return b.Kind == KindAuto }); i >= 0 {
		return bs[i].ID, nil
	}
	return "", nil
}

// copyOut copies one backup and keeps how it went. The caller has the job.
func (s *Service) copyOut(ctx context.Context, id string) {
	to, err := s.offsiteTarget(ctx)
	if err == nil {
		// Without this note the next minute would try again.
		err = s.setOffsiteState(ctx, to.Offsite, func(st *offsiteState) { st.LastTry = s.Now() })
	}
	warning := ""
	if err == nil {
		warning, err = s.copyTo(ctx, to, id)
	}
	var keep func(*offsiteState)
	var tell *Problem
	switch {
	case err == nil:
		s.Log.Info("backup: copied to the other place", "id", id)
		keep = func(st *offsiteState) {
			st.forgetTries()
			st.LastOK, st.Warning = s.Now(), warning
		}
	case errors.Is(context.Cause(ctx), errCancelled):
		keep = func(st *offsiteState) { st.Pending = "" }
	case ctx.Err() != nil: // the server stops: not the wish of the user
		keep = func(st *offsiteState) { st.Pending = id }
	default:
		p := problemOf(err)
		s.Log.Warn("backup: copy to the other place", "id", id, "code", p.Code)
		keep = func(st *offsiteState) {
			if !st.Told {
				tell = p
			}
			st.Pending, st.LastTry, st.Problem, st.Told = id, s.Now(), *p, true
		}
	}
	if err := s.setOffsiteState(ctx, to.Offsite, keep); err != nil {
		s.Log.Error("backup: keep how a copy went", "id", id, "err", err)
	} else if tell != nil {
		s.note(context.WithoutCancel(ctx), "A backup could not be copied", tell.Message+" "+tell.Hint+" Acorn tries again every hour.")
	}
}

// watch knows when a transfer moved last.
type watch struct{ last atomic.Int64 }

// watchTransfer returns a context that ends when nothing was read through the
// watch for offsiteStall.
func watchTransfer(ctx context.Context) (*watch, context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	w := &watch{}
	w.last.Store(time.Now().UnixNano())
	go func() {
		t := time.NewTicker(offsiteStall / 20)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if time.Since(time.Unix(0, w.last.Load())) > offsiteStall {
					cancel(context.DeadlineExceeded)
					return
				}
			}
		}
	}()
	return w, ctx, func() { cancel(nil) }
}

// reader is r under the watch. tell hears how much was read; nil: nobody.
func (w *watch) reader(r io.Reader, tell func(n int64)) io.Reader {
	n := int64(0)
	return readerFunc(func(p []byte) (int, error) {
		k, err := r.Read(p)
		w.last.Store(time.Now().UnixNano())
		if n += int64(k); tell != nil {
			tell(n)
		}
		return k, err
	})
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// copyTo brings a backup there, unless a good copy of it is there already.
// Every copy is read back, opened with the password and compared. Then the
// oldest copies of this server go.
func (s *Service) copyTo(ctx context.Context, to offsiteTarget, id string) (warning string, err error) {
	path, err := s.Path(id)
	if err != nil {
		return "", err
	}
	b, err := describe(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path) // once: it may be deleted meanwhile
	if err != nil {
		return "", err
	}
	defer f.Close()
	w, ctx, stop := watchTransfer(ctx)
	defer stop()
	defer func() { err = because(ctx, err) }()
	place, err := s.openOffsite(ctx, to)
	if err != nil {
		return "", err
	}
	defer place.Close()

	want := sha256.New()
	if _, err := io.Copy(want, w.reader(f, nil)); err != nil {
		return "", err
	}
	name, total := nameOfCopy(to.state.ID, b.CreatedAt), float64(max(b.Size, 1))
	same := func(from, share float64) (bool, error) {
		return isCopy(ctx, place, name, to.secrets.Password, want.Sum(nil), func(r io.Reader) io.Reader {
			return w.reader(r, func(n int64) { s.step("Reading the copy back", from+share*float64(n)/total) })
		})
	}
	// Without the list, the copy is sent again: that is only slower.
	cs, _ := copies(ctx, place, to.state.ID)
	good := false
	if slices.ContainsFunc(cs, func(c Copy) bool { return c.Name == name }) {
		if good, err = same(0, 1); err != nil {
			return "", err
		}
	}
	if !good {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if err := send(ctx, place, name, to.secrets.Password, w.reader(f, func(n int64) { s.step("Copying to the other place", 0.5*float64(n)/total) })); err != nil {
			return "", err
		}
		if good, err = same(0.5, 0.5); err != nil {
			return "", err
		}
	}
	if !good {
		s.Log.Warn("backup: a copy did not come back as it was sent", "id", id)
		if err := place.Delete(ctx, name); err != nil { // it must not look like a good one
			s.Log.Warn("backup: remove a damaged copy", "id", id, "err", err)
		}
		return "", &Problem{"damaged", "The copy did not come back as it was sent.", "Check the storage there for errors and room."}
	}
	if err := removeOld(ctx, place, to, name); err != nil && ctx.Err() == nil {
		return "Old copies could not be removed there: " + offsiteProblem(err).Error(), nil
	}
	return "", nil
}

// send locks a backup on its way out.
func send(ctx context.Context, place offsitePlace, name, password string, r io.Reader) error {
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { pw.CloseWithError(Encrypt(pw, r, password)) }()
	return place.Put(ctx, name, pr)
}

// isCopy reads a copy back and says whether it is the backup with the checksum
// want. An error means that the copy could not be read, which says nothing
// about the copy.
func isCopy(ctx context.Context, place offsitePlace, name, password string, want []byte, watched func(io.Reader) io.Reader) (bool, error) {
	r, err := place.Get(ctx, name)
	if err != nil {
		return false, err
	}
	defer r.Close()
	var broken error // of the way here, not of the file
	in := watched(readerFunc(func(p []byte) (int, error) {
		n, err := r.Read(p)
		if err != nil && err != io.EOF {
			broken = err
		}
		return n, err
	}))
	sum := sha256.New()
	plain, err := Decrypt(in, password)
	if err == nil {
		_, err = io.Copy(sum, plain)
	}
	if broken != nil {
		return false, broken
	}
	return err == nil && bytes.Equal(sum.Sum(nil), want), nil
}

// removeOld removes the oldest copies of this server, but never name.
func removeOld(ctx context.Context, place offsitePlace, to offsiteTarget, name string) error {
	cs, err := copies(ctx, place, to.state.ID)
	if err != nil {
		return err
	}
	cs = slices.DeleteFunc(cs, func(c Copy) bool { return !c.Own })
	var errs []error
	for _, c := range cs[min(to.Keep, len(cs)):] {
		if c.Name != name {
			errs = append(errs, place.Delete(ctx, c.Name))
		}
	}
	return errors.Join(errs...)
}

// Fetch brings a copy back into the list of backups, in the background.
func (s *Service) Fetch(ctx context.Context, name string) error {
	if !copyName.MatchString(name) {
		return ErrNotFound
	}
	c, err := s.roomFor(ctx)
	if err != nil {
		return err
	}
	jctx, err := s.begin(s.life, JobFetch, "Getting the backup from the other place")
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.fetched = nil
	s.mu.Unlock()
	s.changed()
	s.running.Go(func() {
		defer s.end()
		b, err := s.fetch(jctx, c, name)
		if errors.Is(err, context.Canceled) {
			return
		}
		o := &Outcome{Kind: JobFetch, At: s.Now(), OK: err == nil, BackupID: b.ID, Message: "The backup is in the list. Choose Restore in its menu to put it back."}
		if err != nil {
			o.Message = offsiteProblem(err).Error()
			// The message can name the server, and this goes into the diagnostics.
			s.Log.Warn("backup: fetch a copy", "code", problemOf(err).Code)
		} else if b.Locked {
			o.Message = "The backup is in the list. It needs the password of the server that made it."
		}
		s.mu.Lock()
		s.fetched = o
		s.mu.Unlock()
	})
	return nil
}

func (s *Service) fetch(ctx context.Context, c Settings, name string) (_ Backup, err error) {
	from, err := s.offsiteTarget(ctx)
	if err != nil {
		return Backup{}, err
	}
	w, ctx, stop := watchTransfer(ctx)
	defer stop()
	defer func() { err = because(ctx, err) }()
	there, err := s.openOffsite(ctx, from)
	if err != nil {
		return Backup{}, err
	}
	defer there.Close()
	size := 1.0
	cs, _ := copies(ctx, there, from.state.ID) // only for the progress
	for _, c := range cs {
		if c.Name == name {
			size = float64(max(c.Size, 1))
		}
	}
	get := func(open bool) (Backup, error) {
		r, err := there.Get(ctx, name)
		if err != nil {
			return Backup{}, err
		}
		defer r.Close()
		in := w.reader(r, func(n int64) { s.step("Getting the backup from the other place", float64(n)/size) })
		if open {
			if in, err = Decrypt(in, from.secrets.Password); err != nil {
				return Backup{}, err
			}
		}
		b, err := s.receive(ctx, in, c.MaxBytes, 0, func(part string) (string, error) {
			return place(s.dir(), part, newID(KindUploaded, s.Now()))
		})
		if err == nil {
			s.prune(c, b.ID)
		}
		return b, err
	}
	if from.secrets.Password != "" {
		// A copy of another server has another password: then it stays locked.
		if b, err := get(true); !errors.Is(err, ErrPassword) {
			return b, err
		}
	}
	return get(false)
}
