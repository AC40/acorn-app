package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"acorn/internal/vault"
)

// Kinds of backups.
const (
	KindManual   = "manual"   // the user asked for it
	KindAuto     = "auto"     // the schedule
	KindSafety   = "safety"   // made right before a restore
	KindUploaded = "uploaded" // brought from elsewhere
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
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"createdAt"`
	Size      int64     `json:"size"`
	// Locked: it needs its password before it can be read.
	Locked   bool      `json:"locked"`
	Manifest *Manifest `json:"manifest"`
	// Problem says why it cannot be restored here.
	Problem string `json:"problem,omitempty"`
}

// Schedules.
const (
	EveryOff  = "off"
	EveryDay  = "daily"
	EveryWeek = "weekly"
)

// Settings are the user's choices.
type Settings struct {
	Every string `json:"every"`
	// Time is the clock time in the user's time zone, "03:30".
	Time string `json:"time"`
	// Weekday is 0 (Sunday) to 6 for weekly backups.
	Weekday int `json:"weekday"`
	// Keep is how many automatic backups stay.
	Keep int `json:"keep"`
	// MaxBytes is what all backups together may take.
	MaxBytes int64 `json:"maxBytes"`
}

// DefaultSettings are used until the user chose something. Automatic
// backups are off: they hold secrets and take room, so the user decides.
func DefaultSettings() Settings {
	return Settings{Every: EveryOff, Time: "03:30", Weekday: 0, Keep: 7, MaxBytes: 10 * gb}
}

var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (s Settings) check() error {
	bad := func(m string) error { return &Problem{"invalid_input", m, "Check the fields and try again."} }
	switch {
	case s.Every != EveryOff && s.Every != EveryDay && s.Every != EveryWeek:
		return bad("Choose off, daily or weekly.")
	case !clockTime.MatchString(s.Time):
		return bad("The time must be like 03:30.")
	case s.Weekday < 0 || s.Weekday > 6:
		return bad("The weekday must be from 0 to 6.")
	case s.Keep < 1 || s.Keep > 60:
		return bad("Keep from 1 to 60 automatic backups.")
	case s.MaxBytes < 100*mb:
		return bad("The limit for all backups must be at least 100 MB.")
	}
	return nil
}

// Job is what runs now.
type Job struct {
	// Kind is backup, restore or upload.
	Kind string `json:"kind"`
	// Step is what happens now, in words.
	Step string `json:"step"`
	// Progress is 0 to 1; 0 while the amount is not known.
	Progress  float64   `json:"progress"`
	StartedAt time.Time `json:"startedAt"`
	// CanCancel is false once the server changes over.
	CanCancel bool `json:"canCancel"`
}

// Outcome is how the last job ended.
type Outcome struct {
	Kind     string    `json:"kind"` // backup | auto | restore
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
}

const (
	settingsKey = "backup:settings"
	attemptKey  = "backup:last_attempt" // of the schedule, unix ms
	lastKey     = "backup:last"
	diskKey     = "server_disk:warned"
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
	cancel context.CancelFunc
	told   time.Time // last progress event

	useMu    sync.Mutex
	usage    []Part
	usageAt  time.Time
	disk     Disk
	diskRead bool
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
	return &Service{Options: o}
}

func (s *Service) dir() string { return filepath.Join(s.DataDir, Folder) }

func (s *Service) changed() { s.Bus.Publish(events.TypeBackups, struct{}{}) }

// --- reading ---

var validID = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,120}$`)

func (s *Service) path(id string) (string, error) {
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

// Path is where a backup lies on the server.
func (s *Service) Path(id string) (string, error) { return s.path(id) }

func newID(kind string, at time.Time) string { return at.UTC().Format("20060102-150405") + "-" + kind }

func kindOf(id string) string {
	for _, k := range []string{KindAuto, KindSafety, KindUploaded} {
		if strings.Contains(id, "-"+k) {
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

// Settings returns the user's choices.
func (s *Service) Settings(ctx context.Context) Settings {
	out := DefaultSettings()
	if v, err := s.Store.Setting(ctx, settingsKey); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}

// SetSettings stores the user's choices.
func (s *Service) SetSettings(ctx context.Context, in Settings) error {
	if err := in.check(); err != nil {
		return err
	}
	old := s.Settings(ctx)
	b, _ := json.Marshal(in)
	if err := s.Store.SetSetting(ctx, settingsKey, string(b)); err != nil {
		return err
	}
	if in.Every != EveryOff && (old.Every != in.Every || old.Time != in.Time || old.Weekday != in.Weekday) {
		// A new schedule starts with its next time, not with a past one.
		s.setAttempt(ctx, s.Now())
	}
	s.prune(ctx, "")
	s.changed()
	return nil
}

func (s *Service) attempt(ctx context.Context) time.Time {
	var ms int64
	if v, err := s.Store.Setting(ctx, attemptKey); err == nil {
		_, _ = fmt.Sscan(v, &ms)
	}
	return time.UnixMilli(ms).UTC()
}

func (s *Service) setAttempt(ctx context.Context, at time.Time) {
	_ = s.Store.SetSetting(ctx, attemptKey, fmt.Sprint(at.UnixMilli()))
}

// slot returns the schedule's newest time at or before now (back) or its
// next time after now.
func (c Settings) slot(now time.Time, loc *time.Location, back bool) time.Time {
	var h, m int
	_, _ = fmt.Sscanf(c.Time, "%d:%d", &h, &m)
	l := now.In(loc)
	for i := 0; i <= 8; i++ {
		d := i
		if back {
			d = -i
		}
		t := time.Date(l.Year(), l.Month(), l.Day()+d, h, m, 0, 0, loc)
		if c.Every == EveryWeek && int(t.Weekday()) != c.Weekday {
			continue
		}
		if back && !t.After(now) || !back && t.After(now) {
			return t.UTC()
		}
	}
	return time.Time{}
}

// Overview returns everything the backup page shows.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	bs, err := s.List()
	if err != nil {
		return Overview{}, err
	}
	o := Overview{Backups: bs, Settings: s.Settings(ctx)}
	for _, b := range bs {
		o.Used += b.Size
	}
	if o.Settings.Every != EveryOff {
		t := o.Settings.slot(s.Now(), usertz.Location(ctx, s.Store), false)
		o.NextAt = &t
	}
	if d, err := s.Disk(s.DataDir); err == nil {
		o.Disk = &d
	}
	s.mu.Lock()
	if s.job != nil {
		j := *s.job
		o.Job = &j
	}
	s.mu.Unlock()
	if v, err := s.Store.Setting(ctx, lastKey); err == nil && v != "" {
		var last Outcome
		if json.Unmarshal([]byte(v), &last) == nil {
			o.Last = &last
		}
	}
	o.LastRestore = readOutcome(s.DataDir)
	return o, nil
}

func (s *Service) finish(ctx context.Context, o Outcome) {
	b, _ := json.Marshal(o)
	_ = s.Store.SetSetting(context.WithoutCancel(ctx), lastKey, string(b))
}

// --- jobs ---

// begin claims the one job slot.
func (s *Service) begin(kind, step string) (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil {
		return nil, ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.job, s.cancel = &Job{Kind: kind, Step: step, StartedAt: s.Now(), CanCancel: true}, cancel
	return ctx, nil
}

func (s *Service) end() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.job, s.cancel = nil, nil
	s.mu.Unlock()
	s.changed()
}

func (s *Service) step(text string, progress float64) {
	s.mu.Lock()
	if s.job == nil {
		s.mu.Unlock()
		return
	}
	fresh := s.job.Step != text
	s.job.Step, s.job.Progress = text, min(1, max(0, progress))
	now := time.Now()
	tell := fresh || now.Sub(s.told) > 400*time.Millisecond
	if tell {
		s.told = now
	}
	s.mu.Unlock()
	if tell {
		s.changed()
	}
}

// Cancel stops the running job. Nothing half-made stays.
func (s *Service) Cancel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil || !s.job.CanCancel {
		return false
	}
	s.cancel()
	return true
}

// Start makes a backup in the background.
func (s *Service) Start(ctx context.Context) error {
	if err := s.roomFor(ctx); err != nil {
		return err
	}
	jctx, err := s.begin("backup", "Copying the database")
	if err != nil {
		return err
	}
	s.changed()
	go func() {
		defer s.end()
		s.record(jctx, KindManual)
	}()
	return nil
}

// record makes a backup and stores how it went.
func (s *Service) record(ctx context.Context, kind string) (Backup, error) {
	b, skipped, err := s.make(ctx, kind)
	o := Outcome{Kind: "backup", At: s.Now(), OK: err == nil, BackupID: b.ID, Skipped: skipped}
	if kind == KindAuto {
		o.Kind = "auto"
	}
	switch {
	case errors.Is(err, context.Canceled):
		o.Message = "The backup was cancelled."
	case err != nil:
		o.Message = sentence(err)
		s.Log.Error("backup: failed", "kind", kind, "err", err)
	default:
		o.Message = "Everything is in the backup."
		if n := len(skipped); n > 0 {
			o.Message = fmt.Sprintf("%d files could not be read and are not in the backup.", n)
			if n == 1 {
				o.Message = "One file could not be read and is not in the backup."
			}
		}
		s.Log.Info("backup: made", "id", b.ID, "kind", kind, "bytes", b.Size)
	}
	if len(o.Skipped) > 50 {
		o.Skipped = o.Skipped[:50]
	}
	s.finish(ctx, o)
	return b, err
}

// taken is what all backups take, and the part that only the user or a
// restore can remove.
func (s *Service) taken() (all, fixed int64) {
	bs, _ := s.List()
	for _, b := range bs {
		all += b.Size
		if b.Kind != KindAuto {
			fixed += b.Size
		}
	}
	return all, fixed
}

// roomFor refuses a new backup when the limit is used up by backups that
// are not removed by themselves.
func (s *Service) roomFor(ctx context.Context) error {
	max := s.Settings(ctx).MaxBytes
	_, fixed := s.taken()
	if fixed >= max {
		return &Problem{"backup_limit", fmt.Sprintf("Your backups already take %s, and the limit is %s.", size(fixed), size(max)),
			"Delete an old backup, or raise the limit."}
	}
	return nil
}

// size is an amount for people. Decimal, as the apps and macOS count.
func size(n int64) string {
	const kb, mb, gb = 1000, 1000 * 1000, 1000 * 1000 * 1000
	switch {
	case n >= 10*gb:
		return fmt.Sprintf("%d GB", n/gb)
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/gb)
	case n >= mb:
		return fmt.Sprintf("%d MB", n/mb)
	}
	return fmt.Sprintf("%d KB", max(1, n/kb))
}

// guard writes a file and stops before the disk or the limit is full.
type guard struct {
	f       *os.File
	left    int64 // of the limit; <0: none
	limit   int64
	check   int64 // bytes until the disk is asked again
	disk    func() (Disk, error)
	written int64
}

const guardEvery = 16 * mb

func (g *guard) Write(p []byte) (int, error) {
	n := int64(len(p))
	if g.limit > 0 && g.written+n > g.left {
		return 0, &Problem{"backup_limit", fmt.Sprintf("The backup would not fit into the limit of %s for all backups.", size(g.limit)),
			"Delete an old backup, or raise the limit."}
	}
	if g.check -= n; g.check <= 0 {
		g.check = guardEvery
		if d, err := g.disk(); err == nil && d.Free < d.Reserve()+guardEvery {
			return 0, diskFull(d)
		}
	}
	k, err := g.f.Write(p)
	g.written += int64(k)
	return k, err
}

func diskFull(d Disk) error {
	return &Problem{"disk_low", fmt.Sprintf("There is not enough room on the server's disk (%s free).", size(d.Free)),
		"Free some space on the server and try again. Acorn always leaves a little room for itself."}
}

// make writes one backup into the backup folder.
func (s *Service) make(ctx context.Context, kind string) (Backup, []string, error) {
	c := s.Settings(ctx)
	limit := c.MaxBytes
	left := int64(0)
	if kind == KindSafety {
		limit = 0 // a restore must be possible; only the newest few stay
	} else {
		_, fixed := s.taken()
		left = max(limit-fixed, 0)
	}
	name := ""
	if s.ServerName != nil {
		name = s.ServerName(ctx)
	}
	b, skipped, err := write(ctx, writeOptions{noAudio: s.WithAudio != nil && !s.WithAudio(ctx), dataDir: s.DataDir, kind: kind, version: s.Version, serverName: name,
		now: s.Now(), limit: limit, left: left, disk: s.Disk, step: s.step})
	if err == nil {
		s.prune(ctx, b.ID)
	}
	return b, skipped, err
}

type writeOptions struct {
	dataDir, kind, version, serverName string
	now                                time.Time
	limit, left                        int64
	noAudio                            bool
	disk                               func(string) (Disk, error)
	step                               func(string, float64)
}

// write makes a backup of a data folder. The server may be running or not.
func write(ctx context.Context, o writeOptions) (Backup, []string, error) {
	dir := filepath.Join(o.dataDir, Folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Backup{}, nil, fmt.Errorf("make the backup folder: %w", err)
	}
	_ = os.Chmod(dir, 0o700)
	sweepTemp(dir)
	disk := func() (Disk, error) { return o.disk(o.dataDir) }
	db := filepath.Join(o.dataDir, dbName)
	dfi, err := os.Stat(db)
	if err != nil {
		return Backup{}, nil, fmt.Errorf("read the database: %w", err)
	}
	if d, err := disk(); err == nil && d.Free < d.Reserve()+dfi.Size()+guardEvery {
		return Backup{}, nil, diskFull(d)
	}
	tmp, err := os.MkdirTemp(dir, ".tmp-")
	if err != nil {
		return Backup{}, nil, err
	}
	defer os.RemoveAll(tmp)

	// The database first: every file it names exists already then.
	o.step("Copying the database", 0)
	snap := filepath.Join(tmp, dbName)
	if err := store.Snapshot(ctx, db, snap); err != nil {
		return Backup{}, nil, err
	}
	totals, schema, err := store.CountFile(ctx, snap)
	if err != nil {
		return Backup{}, nil, fmt.Errorf("read the copy of the database: %w", err)
	}
	sfi, err := os.Stat(snap)
	if err != nil {
		return Backup{}, nil, err
	}
	key, fromEnv, err := vault.CurrentKey(o.dataDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Backup{}, nil, fmt.Errorf("read the master key: %w", err)
	}

	o.step("Looking through the files", 0)
	var leaveOut []string
	if o.noAudio {
		leaveOut = []string{AudioFolder}
	}
	files, bytes, err := collect(ctx, o.dataDir, leaveOut...)
	if err != nil {
		return Backup{}, nil, err
	}
	bytes += sfi.Size()
	count := 0
	for _, f := range files {
		if !f.info.IsDir() {
			count++
		}
	}
	host, _ := os.Hostname()
	m := Manifest{Format: formatVersion, CreatedAt: o.now, Kind: o.kind, ServerName: o.serverName, Hostname: host, Version: o.version,
		SchemaVersion: schema, DataDir: o.dataDir, Totals: totals, Files: count, Bytes: bytes,
		HasKey: len(key) > 0 && !fromEnv, KeyID: keyID(key)}
	in := writeInput{manifest: m, db: snap, files: files, progress: func(done int64) {
		o.step("Saving files", float64(done)/float64(max(bytes, 1)))
	}}
	if m.HasKey {
		in.key = key
	}
	part := filepath.Join(tmp, "part")
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Backup{}, nil, err
	}
	skipped, err := writeArchive(ctx, &guard{f: f, limit: o.limit, left: o.left, disk: disk, check: guardEvery}, in)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Backup{}, nil, err
	}
	o.step("Checking the backup", 1)
	if err := verify(ctx, part); err != nil {
		if ctx.Err() != nil {
			return Backup{}, nil, ctx.Err()
		}
		return Backup{}, nil, fmt.Errorf("the new backup could not be read back: %w", err)
	}
	dst, err := place(dir, part, newID(o.kind, o.now))
	if err != nil {
		return Backup{}, nil, err
	}
	b, err := describe(dst)
	return b, skipped, err
}

// place moves a finished file to its name; a taken name gets a number.
func place(dir, part, id string) (string, error) {
	for i := 1; ; i++ {
		name := id
		if i > 1 {
			name = fmt.Sprintf("%s-%d", id, i)
		}
		dst := filepath.Join(dir, name+FileExt)
		if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
			return dst, os.Rename(part, dst)
		}
	}
}

// sweepTemp removes what an interrupted backup left behind. What was
// written to in the last hour may belong to "acorn backup", which runs
// beside the server.
func sweepTemp(dir string) {
	des, _ := os.ReadDir(dir)
	for _, de := range des {
		if !strings.HasPrefix(de.Name(), ".tmp-") {
			continue
		}
		var last time.Time
		p := filepath.Join(dir, de.Name())
		_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
			if err == nil {
				if fi, err := d.Info(); err == nil && fi.ModTime().After(last) {
					last = fi.ModTime()
				}
			}
			return nil
		})
		if time.Since(last) > time.Hour {
			_ = os.RemoveAll(p)
		}
	}
}

// prune keeps the number and the size of backups inside their limits. Only
// automatic ones and old safety copies go; keep is never removed.
func (s *Service) prune(ctx context.Context, keep string) {
	c := s.Settings(ctx)
	bs, err := s.List()
	if err != nil {
		return
	}
	var total int64
	var autos []Backup
	safety := 0
	drop := func(b Backup) {
		if p, err := s.path(b.ID); err == nil && os.Remove(p) == nil {
			total -= b.Size
			s.Log.Info("backup: removed an old one", "id", b.ID)
		}
	}
	for _, b := range bs {
		total += b.Size
	}
	for _, b := range bs { // newest first
		switch b.Kind {
		case KindAuto:
			autos = append(autos, b)
		case KindSafety:
			if safety++; safety > KeepSafety && b.ID != keep {
				drop(b)
			}
		}
	}
	for i := len(autos) - 1; i >= 0; i-- {
		if autos[i].ID != keep && (i >= c.Keep || total > c.MaxBytes) {
			drop(autos[i])
		}
	}
}

// Delete removes a backup.
func (s *Service) Delete(id string) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	busy := s.job != nil && s.job.Kind == "restore"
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
	p, err := s.path(id)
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

// CheckPassword says whether a password may lock a backup.
func CheckPassword(p string) error {
	if p != "" && len([]rune(p)) < MinPassword {
		return &Problem{"weak_password", fmt.Sprintf("The password needs at least %d characters.", MinPassword), "Choose a longer one, or send the backup without a password."}
	}
	return nil
}

// Upload stores a backup that comes from elsewhere. It counts against the
// limit like the others.
func (s *Service) Upload(ctx context.Context, r io.Reader) (Backup, error) {
	if err := s.roomFor(ctx); err != nil {
		return Backup{}, err
	}
	if _, err := s.begin("upload", "Receiving the backup"); err != nil {
		return Backup{}, err
	}
	defer s.end()
	return s.receive(ctx, func(w io.Writer) error { _, err := io.Copy(w, r); return err }, "")
}

// receive writes a file, checks that it is a backup and puts it in place.
// replaces is the backup it was made from ("" for a new one).
func (s *Service) receive(ctx context.Context, fill func(w io.Writer) error, replaces string) (Backup, error) {
	dir := s.dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Backup{}, err
	}
	sweepTemp(dir)
	tmp, err := os.MkdirTemp(dir, ".tmp-")
	if err != nil {
		return Backup{}, err
	}
	defer os.RemoveAll(tmp)
	part := filepath.Join(tmp, "part"+FileExt)
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Backup{}, err
	}
	c := s.Settings(ctx)
	_, fixed := s.taken()
	if replaces != "" {
		if p, err := s.path(replaces); err == nil {
			if fi, err := os.Stat(p); err == nil {
				fixed -= fi.Size()
			}
		}
	}
	err = fill(&guard{f: f, limit: c.MaxBytes, left: max(c.MaxBytes-fixed, 0), check: guardEvery, disk: func() (Disk, error) { return s.Disk(s.DataDir) }})
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Backup{}, err
	}
	b, err := describe(part)
	if err != nil {
		return b, err
	}
	if !b.Locked {
		if b.Manifest == nil {
			return b, &Problem{"not_a_backup", "This file is not an Acorn backup.", "Choose a file that ends in .acornbackup and that was saved from Acorn."}
		}
		if err := verify(ctx, part); err != nil {
			return b, &Problem{"damaged", "The backup is damaged or was not received completely.", "Send the file again."}
		}
	}
	id := newID(KindUploaded, s.Now())
	if replaces != "" {
		id = replaces
		old, err := s.path(replaces)
		if err != nil {
			return b, err
		}
		if err := os.Rename(part, old); err != nil {
			return b, err
		}
		return describe(old)
	}
	dst, err := place(dir, part, id)
	if err != nil {
		return b, err
	}
	s.prune(ctx, strings.TrimSuffix(filepath.Base(dst), FileExt))
	return describe(dst)
}

// Unlock takes the password off a stored backup.
func (s *Service) Unlock(ctx context.Context, id, password string) (Backup, error) {
	p, err := s.path(id)
	if err != nil {
		return Backup{}, err
	}
	b, err := describe(p)
	if err != nil || !b.Locked {
		return b, err
	}
	if _, err := s.begin("upload", "Unlocking the backup"); err != nil {
		return b, err
	}
	defer s.end()
	b, err = s.receive(ctx, func(w io.Writer) error {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		r, err := Decrypt(f, password)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		return err
	}, id)
	if errors.Is(err, ErrPassword) {
		return b, &Problem{"wrong_password", "The password does not fit this backup.", "Try again. Without the password nobody can open it, also not Acorn."}
	}
	return b, err
}

// --- disk and schedule ---

// Storage is the room on the server and what uses it.
type Storage struct {
	Disk  Disk   `json:"disk"`
	Parts []Part `json:"parts"`
}

// ReadStorage measures the data folder (at most every 5 minutes).
func (s *Service) ReadStorage() (Storage, error) {
	d, err := s.Disk(s.DataDir)
	if err != nil {
		return Storage{}, err
	}
	s.useMu.Lock()
	defer s.useMu.Unlock()
	if s.usage == nil || time.Since(s.usageAt) > 5*time.Minute {
		s.usage, s.usageAt = Usage(s.DataDir), time.Now()
	}
	return Storage{Disk: d, Parts: s.usage}, nil
}

// Run makes the scheduled backups and watches the disk until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for i := 0; ; i++ {
		if i%60 == 0 {
			sweepTemp(s.dir())
		}
		if i%5 == 0 {
			s.watchDisk(ctx)
		}
		if i > 0 { // not in the first minute: the server is busy starting
			s.Tick(ctx)
		}
		select {
		case <-ctx.Done():
			s.Cancel()
			return
		case <-t.C:
		}
	}
}

// Tick makes a backup when one is due. A time the server slept through is
// made up for once.
func (s *Service) Tick(ctx context.Context) {
	c := s.Settings(ctx)
	if c.Every == EveryOff {
		return
	}
	due := c.slot(s.Now(), usertz.Location(ctx, s.Store), true)
	if due.IsZero() || !s.attempt(ctx).Before(due) {
		return
	}
	jctx, err := s.begin("backup", "Copying the database")
	if err != nil {
		return // busy: the next minute tries again
	}
	defer s.end()
	s.setAttempt(ctx, s.Now())
	stop := context.AfterFunc(ctx, func() { s.Cancel() })
	defer stop()
	if _, err := s.record(jctx, KindAuto); err != nil && !errors.Is(err, context.Canceled) {
		body := sentence(err)
		var p *Problem
		if errors.As(err, &p) {
			body += " " + p.Hint
		}
		s.note(ctx, "The automatic backup failed", body)
	}
}

func (s *Service) note(ctx context.Context, title, body string) {
	if s.Notify != nil {
		if _, err := s.Notify.Notify(ctx, "", title, body, nil); err != nil {
			s.Log.Error("backup: tell the user", "err", err)
		}
	}
}

// watchDisk tells the user once when the disk gets low, and once more when
// it gets critical. It is ready to tell again when there is clearly more
// room.
func (s *Service) watchDisk(ctx context.Context) {
	d, err := s.Disk(s.DataDir)
	if err != nil {
		s.Log.Warn("backup: read the disk", "err", err)
		return
	}
	s.useMu.Lock()
	changed := !s.diskRead || s.disk.Level != d.Level
	s.disk, s.diskRead = d, true
	s.useMu.Unlock()
	if changed {
		s.Bus.Publish(events.TypeServerDisk, d)
	}
	told, _ := s.Store.Setting(ctx, diskKey)
	switch {
	case d.Level == DiskCritical && told != DiskCritical:
		_ = s.Store.SetSetting(ctx, diskKey, DiskCritical)
		s.note(ctx, "The server's disk is almost full", fmt.Sprintf("Only %s are free. When it is full, bots cannot save anything and Acorn may stop. Settings › Backup & Storage shows what takes the room.", size(d.Free)))
	case d.Level == DiskLow && told == "":
		_ = s.Store.SetSetting(ctx, diskKey, DiskLow)
		s.note(ctx, "The server's disk is getting full", fmt.Sprintf("%s of %s are free. Settings › Backup & Storage shows what takes the room.", size(d.Free), size(d.Total)))
	case d.Free > d.WarnBelow+d.WarnBelow/4 && told != "":
		_ = s.Store.DeleteSetting(ctx, diskKey)
	}
}

// LastDisk is the newest reading (nil before the first).
func (s *Service) LastDisk() *Disk {
	s.useMu.Lock()
	defer s.useMu.Unlock()
	if !s.diskRead {
		return nil
	}
	d := s.disk
	return &d
}

// Make makes a backup now and waits for it.
func (s *Service) Make(ctx context.Context) (Backup, error) {
	if err := s.roomFor(ctx); err != nil {
		return Backup{}, err
	}
	jctx, err := s.begin("backup", "Copying the database")
	if err != nil {
		return Backup{}, err
	}
	defer s.end()
	defer context.AfterFunc(ctx, func() { s.Cancel() })()
	return s.record(jctx, KindManual)
}

// ReadFile reads what a backup file holds and refuses one that cannot be
// restored here.
func ReadFile(path string) (Manifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	m, err := ReadManifest(f)
	if err != nil {
		return m, &Problem{"not_a_backup", "This file is not an Acorn backup, or it is damaged.", "Choose another file."}
	}
	return m, checkManifest(m)
}

// IsLocked says whether a file is locked with a password. It leaves the
// file at its start.
func IsLocked(f io.ReadSeeker) bool {
	head := make([]byte, len(cryptMagic))
	_, err := io.ReadFull(f, head)
	_, _ = f.Seek(0, io.SeekStart)
	return err == nil && Locked(head)
}

// Unlock writes the content of a locked backup to a new file.
func Unlock(f io.Reader, out, password string) error {
	r, err := Decrypt(f, password)
	if errors.Is(err, ErrPassword) {
		return &Problem{"wrong_password", "The password does not fit this backup.", "Try again."}
	}
	if err != nil {
		return err
	}
	w, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	return err
}

// LastRestore is how the last restore of a data folder ended (nil: none).
func LastRestore(dataDir string) *Outcome { return readOutcome(dataDir) }
