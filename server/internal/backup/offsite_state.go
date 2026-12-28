package backup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

type CopyState string

const (
	OffsiteOff     CopyState = "off"
	OffsiteWaiting CopyState = "waiting"
	OffsiteOK      CopyState = "ok"
	OffsiteFailed  CopyState = "failed"
	OffsiteLate    CopyState = "late"
)

type OffsiteStatus struct {
	Offsite
	HasPassword bool   `json:"hasPassword"`
	HasLogin    bool   `json:"hasLogin"`
	PublicKey   string `json:"publicKey,omitempty"`
	HostKey     string `json:"hostKey,omitempty"`

	State   CopyState  `json:"state"`
	Message string     `json:"message,omitempty"`
	Hint    string     `json:"hint,omitempty"`
	Code    string     `json:"code,omitempty"`
	LastOK  *time.Time `json:"lastOkAt"`
	LastTry *time.Time `json:"lastTryAt"`
	Fetched *Outcome   `json:"fetched,omitempty"`
}

const (
	offsiteStateKey = "backup:offsite_state"

	offsiteRetry = time.Hour
	offsiteLate  = 3 * 24 * time.Hour
)

type offsiteState struct {
	ID      string    `json:"id"`
	HostKey string    `json:"hostKey,omitempty"`
	Since   time.Time `json:"since"`
	Pending string    `json:"pending,omitempty"`
	LastOK  time.Time `json:"lastOk"`
	LastTry time.Time `json:"lastTry"`
	Warning string    `json:"warning,omitempty"`
	Problem
	Told     bool `json:"told,omitempty"`
	ToldLate bool `json:"toldLate,omitempty"`
}

func (st *offsiteState) forgetTries() {
	st.Pending, st.Warning, st.Problem, st.Told, st.ToldLate = "", "", Problem{}, false, false
}

func newCopyID() string {
	id := make([]byte, 4)
	_, _ = rand.Read(id)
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

func (s *Service) late(st offsiteState, every string) bool {
	from := st.Since
	if st.LastOK.After(from) {
		from = st.LastOK
	}
	if r := LastRestore(s.DataDir); r != nil && r.At.After(from) {
		from = r.At
	}
	wait := offsiteLate
	if every == EveryWeek {
		wait += 7 * 24 * time.Hour
	}
	return s.Now().After(from.Add(wait))
}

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
