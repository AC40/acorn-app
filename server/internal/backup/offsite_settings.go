package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/store"
)

type PlaceKind string

const PlaceSFTP PlaceKind = "sftp"

type SignIn string

const (
	SignInPassword SignIn = "password"
	SignInKey      SignIn = "key"
)

type Offsite struct {
	On     bool      `json:"on"`
	Kind   PlaceKind `json:"kind"`
	Folder string    `json:"folder"`
	Keep   int       `json:"keep"`

	Host   string `json:"host"`
	Port   int    `json:"port"`
	User   string `json:"user"`
	SignIn SignIn `json:"signIn"`
}

type OffsitePatch struct {
	On            *bool      `json:"on"`
	Kind          *PlaceKind `json:"kind"`
	Folder        *string    `json:"folder"`
	Keep          *int       `json:"keep"`
	Host          *string    `json:"host"`
	Port          *int       `json:"port"`
	User          *string    `json:"user"`
	SignIn        *SignIn    `json:"signIn"`
	Password      *string    `json:"password"`
	Login         *string    `json:"login"`
	ForgetHostKey bool       `json:"forgetHostKey"`
}

const (
	offsiteKey       = store.OwnBackupSettings + "offsite"
	offsiteSecretKey = store.OwnBackupSettings + "offsite_secrets"
)

type offsiteSecrets struct {
	Password string `json:"password,omitempty"`
	Login    string `json:"login,omitempty"`
	Key      string `json:"key,omitempty"`
}

func readJSON[T any](v string, err error, into *T) error {
	if err != nil || v == "" {
		return err
	}
	return json.Unmarshal([]byte(v), into)
}

func (s *Service) storedOffsite(ctx context.Context) (Offsite, error) {
	o := Offsite{Kind: PlaceSFTP, Folder: "acorn-backups", Keep: 14, Port: 22, SignIn: SignInPassword}
	v, err := s.Store.Setting(ctx, offsiteKey)
	if err := readJSON(v, err, &o); err != nil {
		return Offsite{}, fmt.Errorf("read where the copies go: %w", err)
	}
	return o, nil
}

func (s *Service) offsite(ctx context.Context) (Offsite, error) {
	o, err := s.storedOffsite(ctx)
	if err == nil && o.Kind != PlaceSFTP {
		o.Kind, o.On = PlaceSFTP, false
	}
	return o, err
}

func (s *Service) retireS3(ctx context.Context) error {
	s.offMu.Lock()
	defer s.offMu.Unlock()
	was, err := s.storedOffsite(ctx)
	if err != nil || was.Kind == PlaceSFTP {
		return err
	}
	now, err := s.offsite(ctx)
	if err != nil {
		return err
	}
	if err := s.Store.SetSetting(ctx, offsiteKey, toJSON(now)); err != nil || !was.On {
		return err
	}
	s.note(ctx, "Offsite backups are off", "Acorn does not copy backups to S3 storage any more. The copies there stay. Settings › Backups sets up an SFTP server.")
	return nil
}

func (s *Service) offsiteSecrets(ctx context.Context) (offsiteSecrets, error) {
	var sec offsiteSecrets
	v, err := s.Store.OpenSetting(ctx, offsiteSecretKey)
	if err := readJSON(v, err, &sec); err != nil {
		p := &Problem{"offsite_failed", "The password and the sign-in for the copies cannot be opened.", "Bring the key of the vault back from a backup."}
		return offsiteSecrets{}, fmt.Errorf("%w (%w)", p, err)
	}
	return sec, nil
}

func (o Offsite) sameSignIn(p Offsite) bool {
	return o.Kind == p.Kind && o.Host == p.Host && o.Port == p.Port && o.User == p.User
}

func (o Offsite) samePlace(p Offsite) bool {
	return o.sameSignIn(p) && o.Folder == p.Folder
}

func set[T any](to *T, v *T) {
	if v != nil {
		*to = *v
	}
}

func (o Offsite) with(in OffsitePatch) Offsite {
	set(&o.On, in.On)
	set(&o.Kind, in.Kind)
	set(&o.Folder, in.Folder)
	set(&o.Keep, in.Keep)
	set(&o.Host, in.Host)
	set(&o.Port, in.Port)
	set(&o.User, in.User)
	set(&o.SignIn, in.SignIn)
	for _, p := range []*string{&o.Folder, &o.Host, &o.User} {
		*p = strings.TrimSpace(*p)
	}
	return o
}

func (sec offsiteSecrets) with(in OffsitePatch, old, o Offsite) (offsiteSecrets, error) {
	if !o.sameSignIn(old) {
		sec.Login = ""
	}
	set(&sec.Login, in.Login)
	if in.Password != nil {
		if err := longEnough(*in.Password, "Choose a longer one, and keep it outside this server. Without it nobody can open the copies."); err != nil {
			return sec, err
		}
		sec.Password = *in.Password
	}
	if o.SignIn == SignInKey && sec.Key == "" {
		var err error
		if sec.Key, err = newSSHKey(); err != nil {
			return sec, err
		}
	}
	return sec, nil
}

func (s *Service) SetOffsite(ctx context.Context, in OffsitePatch) error {
	moved, err := s.changeOffsite(ctx, in)
	if err != nil {
		return err
	}
	if moved {
		s.cancelCopy()
	}
	s.changed()
	return nil
}

func (s *Service) changeOffsite(ctx context.Context, in OffsitePatch) (moved bool, err error) {
	s.offMu.Lock()
	defer s.offMu.Unlock()
	old, err := s.readTargetLocked(ctx)
	if err != nil {
		return false, err
	}
	next, err := s.patched(old, in)
	if err != nil {
		return false, err
	}
	return !next.samePlace(old.Offsite), s.saveTargetLocked(ctx, next)
}

func (s *Service) patched(old offsiteTarget, in OffsitePatch) (offsiteTarget, error) {
	o := old.with(in)
	sec, err := old.secrets.with(in, old.Offsite, o)
	if err != nil {
		return offsiteTarget{}, err
	}
	if err := o.check(sec); err != nil {
		return offsiteTarget{}, err
	}
	st, moved := old.state, !o.samePlace(old.Offsite)
	if st.ID == "" {
		st.ID = newCopyID()
	}
	if in.ForgetHostKey || o.Host != old.Host || o.Port != old.Port {
		st.HostKey = ""
	}
	if o.On && (!old.On || moved) {
		st.Since = s.Now()
	}
	if moved || !o.On || !old.On {
		st.forgetTries()
	}
	if moved {
		st.LastOK, st.LastTry = time.Time{}, time.Time{}
	}
	return offsiteTarget{Offsite: o, secrets: sec, state: st}, nil
}

func (s *Service) saveTargetLocked(ctx context.Context, t offsiteTarget) error {
	return s.Store.SetSettings(ctx, map[string]string{offsiteKey: toJSON(t.Offsite), offsiteStateKey: toJSON(t.state), offsiteSecretKey: toJSON(t.secrets)})
}

func (s *Service) keepTested(ctx context.Context, before, tested offsiteTarget, in OffsitePatch, hostKey string) (moved bool, err error) {
	s.offMu.Lock()
	defer s.offMu.Unlock()
	now, err := s.readTargetLocked(ctx)
	if err != nil {
		return false, err
	}
	if !now.samePlace(before.Offsite) || now.SignIn != before.SignIn || now.secrets != before.secrets {
		return false, &Problem{"conflict", "The offsite storage was changed during the test.", "Look at the settings and test again."}
	}
	next, err := s.patched(now, in)
	if err != nil {
		return false, err
	}
	next.secrets, next.state.ID = tested.secrets, tested.state.ID
	if next.state.HostKey == "" {
		next.state.HostKey = hostKey
	}
	return !next.samePlace(now.Offsite), s.saveTargetLocked(ctx, next)
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (o Offsite) check(sec offsiteSecrets) error {
	bad := func(m string) error { return &Problem{"invalid_input", m, "Check the fields and try again."} }
	switch {
	case o.Kind != PlaceSFTP:
		return bad("Acorn copies backups only to an SFTP server. Update the app to set one up.")
	case o.Keep < 1 || o.Keep > 365:
		return bad("Keep from 1 to 365 copies.")
	case strings.ContainsAny(o.Folder+o.Host+o.User, "\x00\r\n") || slices.Contains(strings.Split(o.Folder, "/"), ".."):
		return bad("The folder is not valid.")
	case o.Port < 1 || o.Port > 65535:
		return bad("The port is not valid.")
	case o.Host != "" && strings.ContainsAny(o.Host, " /@"):
		return bad("Enter the server without a user or a folder, like nas.local.")
	case o.SignIn != SignInPassword && o.SignIn != SignInKey:
		return bad("Choose a password or a key.")
	}
	if !o.On {
		return nil
	}
	if sec.Password == "" {
		return &Problem{"weak_password", "Choose a password for the copies first.", "They hold your chats and secrets. Without a password, whoever can read that place could read them."}
	}
	return o.complete(sec)
}

func (o Offsite) complete(sec offsiteSecrets) error {
	missing := func(what string) error {
		return &Problem{"invalid_input", "Enter " + what + ".", "Without it Acorn cannot reach the offsite storage."}
	}
	switch {
	case o.Host == "":
		return missing("the server")
	case o.User == "":
		return missing("the user name")
	case o.SignIn == SignInPassword && sec.Login == "":
		return missing("the password of the user")
	}
	return nil
}
