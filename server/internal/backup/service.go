package backup

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

// Kind is where a backup comes from.
type Kind string

const (
	KindManual   Kind = "manual"   // the user asked for it
	KindAuto     Kind = "auto"     // the schedule
	KindSafety   Kind = "safety"   // made right before a restore
	KindUploaded Kind = "uploaded" // brought from elsewhere
)

// KeepSafety is how many copies made before a restore are kept.
const KeepSafety = 2

const FileExt = ".acornbackup"

// Errors a person can do something about. The text is for people.
var (
	ErrBusy     = errors.New("a backup or restore is already running")
	ErrNotFound = errors.New("that backup does not exist")
)

// Problem is an error with a hint for the user.
type Problem struct {
	Code, Message, Hint string
}

func (p *Problem) Error() string { return p.Message }

// Backup is one stored backup.
type Backup struct {
	ID        string    `json:"id"`
	Kind      Kind      `json:"kind"`
	CreatedAt time.Time `json:"createdAt"`
	Size      int64     `json:"size"`
	// Locked: it needs its password before it can be read.
	Locked   bool      `json:"locked"`
	Manifest *Manifest `json:"manifest"`
	// Problem says why it cannot be restored here.
	Problem string `json:"problem,omitempty"`
}

// Outcome is how the last job ended.
type Outcome struct {
	Kind     JobKind   `json:"kind"`
	At       time.Time `json:"at"`
	OK       bool      `json:"ok"`
	BackupID string    `json:"backupId,omitempty"`
	Message  string    `json:"message"`
	// SafetyID is the copy made before a restore.
	SafetyID string `json:"safetyId,omitempty"`
	// Skipped are files that could not be read.
	Skipped []string `json:"skipped,omitempty"`
}

// Overview is everything the backup page shows.
type Overview struct {
	Backups  []Backup   `json:"backups"`
	Settings Settings   `json:"settings"`
	NextAt   *time.Time `json:"nextAt"`
	Disk     *Disk      `json:"disk"`
	// Used is what all backups take.
	Used int64 `json:"used"`
	Job  *Job  `json:"job"`
	// Last is the newest result, also from before a restart.
	Last *Outcome `json:"last"`
	// LastRestore is how the last restore ended.
	LastRestore *Outcome `json:"lastRestore"`
	// Offsite is about the copies in another place.
	Offsite OffsiteStatus `json:"offsite"`
}

const (
	settingsKey   = "backup:settings"
	attemptKey    = "backup:last_attempt" // of the schedule, unix ms
	lastKey       = "backup:last"
	lastBackupKey = "backup:last_backup" // like lastKey, but only of backups that nobody cancelled
	diskKey       = "server_disk:warned"
)

// Notifier sends an inbox note.
type Notifier interface {
	Notify(ctx context.Context, botID, title, body string, itemID *string) (domain.Notification, error)
}

// Options connect the service.
type Options struct {
	Store   *store.Store
	Bus     events.Publisher
	Notify  Notifier
	DataDir string
	Version string
	// ServerName is asked for every backup.
	ServerName func(ctx context.Context) string
	// WithAudio says whether recordings of calls go in too; nil: yes.
	WithAudio func(ctx context.Context) bool
	// Restart ends the server so that a prepared restore goes in; nil: a
	// restore is not possible.
	Restart func()
	Log     *slog.Logger
	// Disk and Now replace the system (tests).
	Disk func(dir string) (Disk, error)
	Now  func() time.Time
}

// Service makes, keeps and restores backups.
type Service struct {
	Options

	mu     sync.Mutex
	job    *Job
	cancel context.CancelCauseFunc
	told   time.Time // last progress event

	// What runs beside the request that began it ends with life.
	life    context.Context
	stop    context.CancelFunc
	running sync.WaitGroup

	offMu   sync.Mutex // the state of the copies in another place
	fetched *Outcome   // under mu
	// connect signs in at the other place (tests have their own).
	connect func(context.Context, offsiteTarget) (offsitePlace, string, error)

	useMu   sync.Mutex
	usage   []Part
	usageAt time.Time
}

// New returns a service. Run starts its schedule.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Disk == nil {
		o.Disk = ReadDisk
	}
	if o.Now == nil {
		o.Now = domain.Now
	}
	s := &Service{Options: o, connect: connectOffsite}
	s.life, s.stop = context.WithCancel(context.Background())
	return s
}

func (s *Service) dir() string { return filepath.Join(s.DataDir, Folder) }

func (s *Service) changed() { s.Bus.Publish(events.TypeBackups, struct{}{}) }

var validID = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,120}$`)

// Path is where a backup lies on the server.
func (s *Service) Path(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", ErrNotFound
	}
	p := filepath.Join(s.dir(), id+FileExt)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return p, nil
}

func newID(kind Kind, at time.Time) string {
	return at.UTC().Format("20060102-150405") + "-" + string(kind)
}

func kindOf(id string) Kind {
	for _, k := range []Kind{KindAuto, KindSafety, KindUploaded} {
		if strings.Contains(id, "-"+string(k)) {
			return k
		}
	}
	return KindManual
}

func describe(p string) (Backup, error) {
	f, err := os.Open(p)
	if err != nil {
		return Backup{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Backup{}, err
	}
	id := strings.TrimSuffix(filepath.Base(p), FileExt)
	b := Backup{ID: id, Kind: kindOf(id), CreatedAt: fi.ModTime().UTC(), Size: fi.Size()}
	head := make([]byte, len(cryptMagic))
	if _, err := io.ReadFull(f, head); err == nil && Locked(head) {
		b.Locked = true
		return b, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return b, err
	}
	m, err := ReadManifest(f)
	if err != nil {
		b.Problem = "The file is damaged."
		return b, nil
	}
	b.Manifest, b.CreatedAt = &m, m.CreatedAt
	if err := checkManifest(m); err != nil {
		b.Problem = sentence(err)
	}
	return b, nil
}

func sentence(err error) string {
	t := strings.TrimSpace(err.Error())
	if t == "" {
		return ""
	}
	t = strings.ToUpper(t[:1]) + t[1:]
	if !strings.HasSuffix(t, ".") {
		t += "."
	}
	return t
}

// List returns the backups, newest first.
func (s *Service) List() ([]Backup, error) { return list(s.dir()) }

func list(dir string) ([]Backup, error) {
	des, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Backup{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Backup{}
	for _, de := range des {
		if !strings.HasSuffix(de.Name(), FileExt) || strings.HasPrefix(de.Name(), ".") || !de.Type().IsRegular() {
			continue
		}
		if b, err := describe(filepath.Join(dir, de.Name())); err == nil {
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// Overview returns everything the backup page shows.
func (s *Service) Overview(ctx context.Context) (o Overview, err error) {
	// First what goes on, then the files: a job that has ended here has its
	// backup in the list.
	s.mu.Lock()
	if s.job != nil {
		j := *s.job
		o.Job = &j
	}
	s.mu.Unlock()
	if o.Last, err = s.outcome(ctx, lastKey); err != nil {
		return Overview{}, err
	}
	o.LastRestore = LastRestore(s.DataDir)
	if o.Offsite, err = s.OffsiteStatus(ctx); err != nil {
		return Overview{}, err
	}
	if o.Backups, err = s.List(); err != nil {
		return Overview{}, err
	}
	for _, b := range o.Backups {
		o.Used += b.Size
	}
	if o.Settings, err = s.Settings(ctx); err != nil {
		return Overview{}, err
	}
	if o.Settings.Every != EveryOff {
		t := o.Settings.slot(s.Now(), usertz.Location(ctx, s.Store), false)
		o.NextAt = &t
	}
	if d, err := s.Disk(s.DataDir); err == nil {
		o.Disk = &d
	}
	return o, nil
}

// Delete removes a backup.
func (s *Service) Delete(id string) error {
	p, err := s.Path(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	busy := s.job != nil && s.job.Kind == JobRestore
	s.mu.Unlock()
	if busy {
		return ErrBusy
	}
	if err := os.Remove(p); err != nil {
		return err
	}
	s.changed()
	return nil
}

// Send writes a backup to w: as it is, or locked with a password.
func (s *Service) Send(w io.Writer, id, password string) error {
	p, err := s.Path(id)
	if err != nil {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	if password == "" {
		_, err = io.Copy(w, f)
		return err
	}
	return Encrypt(w, f, password)
}
