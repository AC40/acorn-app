package backup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// CopyState is how the copies are.
type CopyState string

const (
	OffsiteOff     CopyState = "off"
	OffsiteWaiting CopyState = "waiting" // on, and nothing was copied yet
	OffsiteOK      CopyState = "ok"
	OffsiteFailed  CopyState = "failed" // the last try did not work
	OffsiteLate    CopyState = "late"   // no copy for days
)

// OffsiteStatus is what the backup page shows.
type OffsiteStatus struct {
	Offsite
	HasPassword bool `json:"hasPassword"`
	HasLogin    bool `json:"hasLogin"`
	// PublicKey is the line for ~/.ssh/authorized_keys.
	PublicKey string `json:"publicKey,omitempty"`
	// HostKey is the fingerprint of the SFTP server, once it is known.
	HostKey string `json:"hostKey,omitempty"`

	State   CopyState  `json:"state"`
	Message string     `json:"message,omitempty"`
	Hint    string     `json:"hint,omitempty"`
	Code    string     `json:"code,omitempty"`
	LastOK  *time.Time `json:"lastOkAt"`
	LastTry *time.Time `json:"lastTryAt"`
	// Fetched is how the last fetch from there ended.
	Fetched *Outcome `json:"fetched,omitempty"`
}

const (
	offsiteStateKey = "backup:offsite_state"

	offsiteRetry = time.Hour
	offsiteLate  = 3 * 24 * time.Hour
)

type offsiteState struct {
	// ID is in the names of this server's copies.
	ID string `json:"id"`
	// HostKey is the key of the SFTP server, as in authorized_keys.
	HostKey string    `json:"hostKey,omitempty"`
	Since   time.Time `json:"since"` // when it was turned on
	// Pending is an automatic backup that has no copy yet.
	Pending string    `json:"pending,omitempty"`
	LastOK  time.Time `json:"lastOk"`
	LastTry time.Time `json:"lastTry"`
	// Warning is about a copy that worked, but not all around it.
	Warning string `json:"warning,omitempty"`
	// Problem is why the last try did not work; without a message it did.
	Problem
	// Told: the user has a note about this row of failures. ToldLate: also
	// that it goes on for days.
	Told     bool `json:"told,omitempty"`
	ToldLate bool `json:"toldLate,omitempty"`
}

// forgetTries forgets what the tries to copy came to.
func (st *offsiteState) forgetTries() {
	st.Pending, st.Warning, st.Problem, st.Told, st.ToldLate = "", "", Problem{}, false, false
}

func newCopyID() string {
	id := make([]byte, 4)
	_, _ = rand.Read(id) // never fails
	return hex.EncodeToString(id)
}

func (s *Service) offsiteState(ctx context.Context) (offsiteState, error) {
	var st offsiteState
	v, err := s.Store.Setting(ctx, offsiteStateKey)
	if err := readJSON(v, err, &st); err != nil {
		return offsiteState{}, fmt.Errorf("read the state of the copies: %w", err)
	}
	return st, nil
}

// setOffsiteState changes the state of the copies to one place. When they go
// to another place by now, nothing changes: what came of the old place says
// nothing about the new one. It works also for a job that was cancelled.
func (s *Service) setOffsiteState(ctx context.Context, place Offsite, change func(*offsiteState)) error {
	ctx = context.WithoutCancel(ctx)
	s.offMu.Lock()
	defer s.offMu.Unlock()
	now, err := s.offsite(ctx)
	if err != nil || !now.samePlace(place) {
		return err
	}
	st, err := s.offsiteState(ctx)
	if err != nil {
		return err
	}
	change(&st)
	return s.Store.SetSetting(ctx, offsiteStateKey, toJSON(st))
}

// late says whether a missing copy is a problem by now. every is how often
// backups are made.
func (s *Service) late(st offsiteState, every string) bool {
	from := st.Since
	if st.LastOK.After(from) {
		from = st.LastOK
	}
	// The state of a backup that was put back is as old as the backup.
	if r := LastRestore(s.DataDir); r != nil && r.At.After(from) {
		from = r.At
	}
	wait := offsiteLate
	if every == EveryWeek {
		wait += 7 * 24 * time.Hour
	}
	return s.Now().After(from.Add(wait))
}

// OffsiteStatus is where the copies go and how that works.
func (s *Service) OffsiteStatus(ctx context.Context) (OffsiteStatus, error) {
	o, st, err := s.offsiteNow(ctx)
	if err != nil {
		return OffsiteStatus{}, err
	}
	c, err := s.Settings(ctx)
	if err != nil {
		return OffsiteStatus{}, err
	}
	out := OffsiteStatus{Offsite: o, HostKey: fingerprint(st.HostKey), State: OffsiteOff}
	// Secrets that do not open are no error of the page: with a lost key of the
	// vault it is the page where the user puts a backup back.
	sec, locked := s.offsiteSecrets(ctx)
	if locked == nil {
		out.HasPassword, out.HasLogin, out.PublicKey = sec.Password != "", sec.Login != "", publicLine(sec.Key)
	}
	if !st.LastOK.IsZero() {
		out.LastOK = &st.LastOK
	}
	if !st.LastTry.IsZero() {
		out.LastTry = &st.LastTry
	}
	s.mu.Lock()
	out.Fetched = s.fetched
	s.mu.Unlock()
	if !o.On {
		return out, nil
	}
	switch {
	case locked != nil:
		s.Log.Error("backup: open the sign-in for the copies", "err", locked)
		p := problemOf(locked)
		out.State, out.Code, out.Message, out.Hint = OffsiteFailed, p.Code, p.Message, p.Hint
	case st.Message != "":
		out.State, out.Code, out.Message, out.Hint = OffsiteFailed, st.Code, st.Message, st.Hint
	case s.late(st, c.Every):
		out.State = OffsiteLate
		out.Message, out.Hint = "No backup was copied for days.", "Copies are made after each automatic backup. See whether automatic backups are on."
	case st.LastOK.IsZero():
		out.State = OffsiteWaiting
	default:
		out.State, out.Message = OffsiteOK, st.Warning
	}
	return out, nil
}
