package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Copies of the automatic backups in another place, so that they survive the
// server and its disk. A copy always is locked with a password (crypt.go): the
// place sees no chats and no secrets.

// PlaceKind is a kind of place.
type PlaceKind string

const (
	PlaceSFTP PlaceKind = "sftp"
	PlaceS3   PlaceKind = "s3"
)

// SignIn is a way to sign in over SFTP.
type SignIn string

const (
	SignInPassword SignIn = "password"
	SignInKey      SignIn = "key" // a key that Acorn makes; the user allows it there
)

// Offsite says where the copies go. Nothing in it is secret.
type Offsite struct {
	On   bool      `json:"on"`
	Kind PlaceKind `json:"kind"`
	// Folder on the SFTP server (from the home folder, or absolute), or the
	// folder in the bucket.
	Folder string `json:"folder"`
	// Keep is how many copies stay there.
	Keep int `json:"keep"`

	Host   string `json:"host"`
	Port   int    `json:"port"`
	User   string `json:"user"`
	SignIn SignIn `json:"signIn"`

	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"accessKey"`
}

// OffsitePatch changes some of it. Passwords only go in, never out.
type OffsitePatch struct {
	On        *bool      `json:"on"`
	Kind      *PlaceKind `json:"kind"`
	Folder    *string    `json:"folder"`
	Keep      *int       `json:"keep"`
	Host      *string    `json:"host"`
	Port      *int       `json:"port"`
	User      *string    `json:"user"`
	SignIn    *SignIn    `json:"signIn"`
	Endpoint  *string    `json:"endpoint"`
	Region    *string    `json:"region"`
	Bucket    *string    `json:"bucket"`
	AccessKey *string    `json:"accessKey"`
	// Password locks the copies.
	Password *string `json:"password"`
	// Login is the password of the SFTP user, or the secret key for S3.
	Login *string `json:"login"`
	// ForgetHostKey trusts the key that the SFTP server shows next.
	ForgetHostKey bool `json:"forgetHostKey"`
}

const (
	offsiteKey       = "backup:offsite"
	offsiteSecretKey = "backup:offsite_secrets"
)

type offsiteSecrets struct {
	Password string `json:"password,omitempty"`
	Login    string `json:"login,omitempty"`
	// Key is the private key for SFTP (PEM).
	Key string `json:"key,omitempty"`
}

func readJSON[T any](v string, err error, into *T) error {
	if err != nil || v == "" {
		return err
	}
	return json.Unmarshal([]byte(v), into)
}

// offsite reads where the copies go. When that cannot be read, it is an error
// and not the defaults: the next change would store those.
func (s *Service) offsite(ctx context.Context) (Offsite, error) {
	o := Offsite{Kind: PlaceSFTP, Folder: "acorn-backups", Keep: 14, Port: 22, SignIn: SignInPassword}
	v, err := s.Store.Setting(ctx, offsiteKey)
	if err := readJSON(v, err, &o); err != nil {
		return Offsite{}, fmt.Errorf("read where the copies go: %w", err)
	}
	return o, nil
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

// sameSignIn: a saved sign-in stays with the place it was typed in for.
func (o Offsite) sameSignIn(p Offsite) bool {
	return o.Kind == p.Kind && o.Host == p.Host && o.Port == p.Port && o.User == p.User && o.Endpoint == p.Endpoint && o.AccessKey == p.AccessKey
}

// samePlace: the copies of one are the copies of the other.
func (o Offsite) samePlace(p Offsite) bool {
	return o.sameSignIn(p) && o.Bucket == p.Bucket && o.Folder == p.Folder
}

func set[T any](to *T, v *T) {
	if v != nil {
		*to = *v
	}
}

// with is o after the change.
func (o Offsite) with(in OffsitePatch) Offsite {
	set(&o.On, in.On)
	set(&o.Kind, in.Kind)
	set(&o.Folder, in.Folder)
	set(&o.Keep, in.Keep)
	set(&o.Host, in.Host)
	set(&o.Port, in.Port)
	set(&o.User, in.User)
	set(&o.SignIn, in.SignIn)
	set(&o.Endpoint, in.Endpoint)
	set(&o.Region, in.Region)
	set(&o.Bucket, in.Bucket)
	set(&o.AccessKey, in.AccessKey)
	for _, p := range []*string{&o.Folder, &o.Host, &o.User, &o.Endpoint, &o.Region, &o.Bucket, &o.AccessKey} {
		*p = strings.TrimSpace(*p)
	}
	o.Endpoint = strings.TrimRight(o.Endpoint, "/")
	if o.Endpoint != "" && !strings.Contains(o.Endpoint, "://") {
		o.Endpoint = "https://" + o.Endpoint
	}
	return o
}

// with are the secrets after the change from old to o.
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
	if o.Kind == PlaceSFTP && o.SignIn == SignInKey && sec.Key == "" {
		var err error
		if sec.Key, err = newSSHKey(); err != nil {
			return sec, err
		}
	}
	return sec, nil
}

// SetOffsite changes where the copies go.
func (s *Service) SetOffsite(ctx context.Context, in OffsitePatch) error {
	moved, err := s.changeOffsite(ctx, in)
	if err != nil {
		return err
	}
	if moved {
		s.cancelCopy() // it goes to the place from before
	}
	s.changed()
	return nil
}

func (s *Service) changeOffsite(ctx context.Context, in OffsitePatch) (moved bool, err error) {
	s.offMu.Lock()
	defer s.offMu.Unlock()
	t, err := s.readTarget(ctx)
	if err != nil {
		return false, err
	}
	old, st := t.Offsite, t.state
	o := old.with(in)
	sec, err := t.secrets.with(in, old, o)
	if err != nil {
		return false, err
	}
	if err := o.check(sec); err != nil {
		return false, err
	}
	moved = !o.samePlace(old)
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
	return moved, s.Store.SetSettings(ctx, map[string]string{offsiteKey: toJSON(o), offsiteStateKey: toJSON(st), offsiteSecretKey: toJSON(sec)})
}

func toJSON(v any) string {
	b, _ := json.Marshal(v) // plain structs always marshal
	return string(b)
}

func (o Offsite) check(sec offsiteSecrets) error {
	bad := func(m string) error { return &Problem{"invalid_input", m, "Check the fields and try again."} }
	switch {
	case o.Kind != PlaceSFTP && o.Kind != PlaceS3:
		return bad("Choose SFTP or S3.")
	case o.Keep < 1 || o.Keep > 365:
		return bad("Keep from 1 to 365 copies.")
	case strings.ContainsAny(o.Folder+o.Host+o.User+o.Bucket+o.Region, "\x00\r\n") || slices.Contains(strings.Split(o.Folder, "/"), ".."):
		return bad("The folder is not valid.")
	case o.Port < 1 || o.Port > 65535:
		return bad("The port is not valid.")
	case o.Host != "" && strings.ContainsAny(o.Host, " /@"):
		return bad("Enter the server without a user or a folder, like nas.local.")
	case o.SignIn != SignInPassword && o.SignIn != SignInKey:
		return bad("Choose a password or a key.")
	case strings.Contains(o.Bucket, "/"):
		return bad("The name of the bucket has no slash. A folder has its own field.")
	}
	if o.Endpoint != "" {
		if u, err := url.Parse(o.Endpoint); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Path != "" {
			return bad("The address of the storage must look like https://s3.eu-central-1.amazonaws.com.")
		}
	}
	if !o.On {
		return nil
	}
	if sec.Password == "" {
		return &Problem{"weak_password", "Choose a password for the copies first.", "They hold your chats and secrets. Without a password, whoever can read that place could read them."}
	}
	return o.complete(sec)
}

// complete says what is missing to reach the place.
func (o Offsite) complete(sec offsiteSecrets) error {
	missing := func(what string) error {
		return &Problem{"invalid_input", "Enter " + what + ".", "Without it Acorn cannot reach the offsite storage."}
	}
	if o.Kind == PlaceSFTP {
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
	switch {
	case o.Endpoint == "":
		return missing("the address of the storage")
	case o.Bucket == "":
		return missing("the name of the bucket")
	case o.AccessKey == "" || sec.Login == "":
		return missing("the access key and the secret key")
	}
	return nil
}
