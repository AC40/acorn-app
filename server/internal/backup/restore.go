package backup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/store"
	"acorn/internal/vault"
)

// A restore has two halves. Prepare, while the server runs: the backup is
// unpacked beside the data and tried out; nothing in use is touched, and a
// backup that does not work is refused here. Apply, at the next start,
// before anything is opened: a safety copy of everything, then the folders
// change places by renames. A plan file remembers how far it is, so a crash
// in the middle is finished at the start after it.

const (
	planName    = ".restore.json"
	stagePrefix = ".restore-new-"
	oldPrefix   = ".restore-old-"
	outcomeName = "last-restore.json" // in the backup folder
)

type plan struct {
	BackupID string   `json:"backupId"`
	Stage    string   `json:"stage"` // folder name
	Old      string   `json:"old"`
	DataDir  string   `json:"dataDir"` // of the backup
	KeyID    string   `json:"keyId"`   // of the backup
	Swapping bool     `json:"swapping"`
	SafetyID string   `json:"safetyId"`
	Remove   []string `json:"remove"`  // folders the backup does not have
	Entries  []string `json:"entries"` // what moves in
}

func writeJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := name + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

// LastRestore is how the last restore of a data folder ended (nil: none).
func LastRestore(dataDir string) *Outcome {
	b, err := os.ReadFile(filepath.Join(dataDir, Folder, outcomeName))
	if err != nil {
		return nil
	}
	var o Outcome
	if json.Unmarshal(b, &o) != nil {
		return nil
	}
	return &o
}

// Restore prepares a backup in the background and then restarts the server
// into it.
func (s *Service) Restore(ctx context.Context, id string) error {
	if s.Restart == nil {
		return &Problem{"not_possible", "This server cannot restart itself.", "Run \"acorn restore\" on the server."}
	}
	p, err := s.Path(id)
	if err != nil {
		return err
	}
	b, err := describe(p)
	if err != nil {
		return err
	}
	switch {
	case b.Locked:
		return &Problem{"locked", "This backup is locked with a password.", "Unlock it first."}
	case b.Problem != "":
		return &Problem{"unusable", b.Problem, "Choose another backup."}
	}
	jctx, err := s.begin(s.life, JobRestore, "Unpacking the backup")
	if err != nil {
		return err
	}
	s.changed()
	s.running.Go(func() {
		if err := Prepare(jctx, PrepareOptions{DataDir: s.DataDir, File: p, ID: id, Disk: s.Disk, Step: s.step}); err != nil {
			o := Outcome{Kind: JobRestore, At: s.Now(), BackupID: id, Message: "Nothing was changed. " + sentence(err)}
			if errors.Is(err, context.Canceled) {
				o.Message = "The restore was cancelled. Nothing was changed."
			} else {
				s.Log.Error("backup: prepare the restore", "id", id, "err", err)
			}
			s.finish(ctx, o)
			s.end()
			return
		}
		s.mu.Lock()
		if jctx.Err() != nil { // cancelled at the last moment
			s.mu.Unlock()
			Discard(s.DataDir)
			s.finish(ctx, Outcome{Kind: JobRestore, At: s.Now(), BackupID: id, Message: "The restore was cancelled. Nothing was changed."})
			s.end()
			return
		}
		s.job.CanCancel = false
		s.mu.Unlock()
		s.step("Restarting the server", 1)
		s.Log.Info("backup: restarting into a backup", "id", id)
		s.Restart()
	})
	return nil
}

// PrepareOptions say which file to unpack where.
type PrepareOptions struct {
	DataDir, File, ID string
	Disk              func(string) (Disk, error)
	Step              func(string, float64)
}

// Discard forgets a prepared restore that has not begun.
func Discard(dataDir string) {
	p, err := readPlan(dataDir)
	if err == nil && p != nil && p.Swapping {
		return
	}
	_ = os.Remove(filepath.Join(dataDir, planName))
	sweepStages(dataDir)
}

func sweepStages(dataDir string) {
	des, _ := os.ReadDir(dataDir)
	for _, de := range des {
		if strings.HasPrefix(de.Name(), stagePrefix) || strings.HasPrefix(de.Name(), oldPrefix) {
			_ = files.RemoveTree(filepath.Join(dataDir, de.Name()))
		}
	}
}

func readPlan(dataDir string) (*plan, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, planName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p plan
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("read the restore plan: %w", err)
	}
	return &p, nil
}

// Prepare unpacks a backup beside the data and tries it out: the database
// must be whole, open with this version of Acorn, and its secrets must open
// with the key. Then it writes the plan that Apply follows.
func Prepare(ctx context.Context, o PrepareOptions) (err error) {
	if o.Disk == nil {
		o.Disk = ReadDisk
	}
	if o.Step == nil {
		o.Step = func(string, float64) {}
	}
	if p, err := readPlan(o.DataDir); err != nil {
		return err
	} else if p != nil && p.Swapping {
		return errors.New("a restore is half done. Restart the server to finish it")
	}
	Discard(o.DataDir)
	f, err := os.Open(o.File)
	if err != nil {
		return err
	}
	defer f.Close()
	m, err := ReadManifest(f)
	if err != nil {
		return err
	}
	if err := checkManifest(m); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if d, err := o.Disk(o.DataDir); err == nil && d.Free < d.Reserve()+m.Bytes {
		return &Problem{"disk_low", fmt.Sprintf("The backup needs %s to unpack, and only %s are free on the server.", size(m.Bytes), size(d.Free)), "Free some space on the server and try again."}
	}
	stage := stagePrefix + domain.NewID()
	dir := filepath.Join(o.DataDir, stage)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = files.RemoveTree(dir)
		}
	}()
	// Files that grew while they were saved make it a little larger.
	limit := m.Bytes + m.Bytes/4 + gb
	if d, derr := o.Disk(o.DataDir); derr == nil {
		limit = min(limit, max(d.Free-d.Reserve(), m.Bytes))
	}
	if err = extract(ctx, f, dir, o.DataDir, limit, func(done int64) {
		o.Step("Unpacking the backup", float64(done)/float64(max(m.Bytes, 1)))
	}); err != nil {
		return err
	}
	o.Step("Checking the backup", 1)
	db := filepath.Join(dir, dbName)
	if err = store.CheckFile(ctx, db); err != nil {
		return err
	}
	sealer, err := stagedSealer(o.DataDir, dir, m.KeyID)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, db, sealer) // also brings an old database up to date
	if err != nil {
		return err
	}
	total, broken, err := st.CheckSealed(ctx)
	if err == nil {
		err = st.Checkpoint(ctx)
	}
	if cerr := st.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if broken > 0 {
		return &Problem{"wrong_key", fmt.Sprintf("%d of %d stored secrets in the backup do not open with its key.", broken, total),
			"Choose another backup."}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	p := plan{BackupID: o.ID, Stage: stage, Old: oldPrefix + strings.TrimPrefix(stage, stagePrefix),
		DataDir: m.DataDir, KeyID: m.KeyID}
	return writeJSON(filepath.Join(o.DataDir, planName), p)
}

// stagedSealer is the vault of a prepared backup: its own key, or the key
// of this server when the backup came without one. madeWith is the id of the
// key that the backup was made with.
func stagedSealer(dataDir, dir, madeWith string) (*vault.AESGCM, error) {
	cur, fromEnv, err := vault.CurrentKey(dataDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if b, err := os.ReadFile(filepath.Join(dir, keyName)); err == nil {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil {
			return nil, errors.New("the key in the backup is damaged")
		}
		if fromEnv && keyID(key) != keyID(cur) {
			// The variable would win at the next start.
			return nil, &Problem{"wrong_key", "The backup has another master key than this server, which reads its key from " + vault.EnvMasterKey + ".",
				"Take that variable out of the server's settings, start the server again, and restore then."}
		}
		return vault.New(key)
	}
	if madeWith != "" && keyID(cur) != madeWith {
		return nil, &Problem{"wrong_key", "The backup came from a server that kept its master key outside of the data folder, and this server has another key.",
			"Start this server with the same " + vault.EnvMasterKey + ", then restore."}
	}
	if cur == nil {
		return nil, errors.New("the backup has no master key and this server has none")
	}
	return vault.New(cur)
}

// currentSealer is the vault of the server as it is (nil: it has no key).
func currentSealer(dataDir string) store.Sealer {
	key, _, err := vault.CurrentKey(dataDir)
	if err != nil {
		return nil
	}
	v, err := vault.New(key)
	if err != nil {
		return nil
	}
	return v
}

// ApplyOptions connect Apply.
type ApplyOptions struct {
	DataDir string
	Version string
	Now     time.Time
	Log     *slog.Logger
	// Settle gets the restored database before it moves in: routines and
	// channels must not act on the time between the backup and now.
	Settle func(ctx context.Context, st *store.Store) error
}

// Apply finishes a prepared restore. Call it before the data folder is
// opened. It returns nil when there is nothing to do and when the restore
// was given up: then the data is as it was, and the outcome says why.
func Apply(ctx context.Context, o ApplyOptions) error {
	p, err := readPlan(o.DataDir)
	if err != nil || p == nil {
		if err == nil {
			sweepStages(o.DataDir) // of a prepare that crashed
		}
		return err
	}
	if !p.Swapping {
		if err := p.ready(ctx, o); err != nil {
			o.Log.Error("backup: the restore was given up", "err", err)
			Discard(o.DataDir)
			return writeOutcome(o.DataDir, Outcome{Kind: JobRestore, At: o.Now, BackupID: p.BackupID, SafetyID: p.SafetyID,
				Message: "Nothing was changed. " + sentence(err)})
		}
	}
	if err := p.swap(o.DataDir); err != nil {
		if berr := p.swapBack(o.DataDir); berr != nil {
			return fmt.Errorf("the restore stopped in the middle (%w) and could not be taken back: %v. The data from before is in the backup %s", err, berr, p.SafetyID)
		}
		_ = os.Remove(filepath.Join(o.DataDir, planName))
		sweepStages(o.DataDir)
		o.Log.Error("backup: the restore was taken back", "err", err)
		return writeOutcome(o.DataDir, Outcome{Kind: JobRestore, At: o.Now, BackupID: p.BackupID, SafetyID: p.SafetyID,
			Message: "Nothing was changed. " + sentence(err)})
	}
	err = writeOutcome(o.DataDir, Outcome{Kind: JobRestore, At: o.Now, OK: true, BackupID: p.BackupID, SafetyID: p.SafetyID,
		Message: "Everything is as it was at the time of the backup."})
	if rerr := os.Remove(filepath.Join(o.DataDir, planName)); err == nil {
		err = rerr
	}
	sweepStages(o.DataDir) // what was replaced is in the safety copy
	o.Log.Info("backup: restored", "id", p.BackupID, "safety", p.SafetyID)
	return err
}

func writeOutcome(dataDir string, o Outcome) error {
	if err := os.MkdirAll(filepath.Join(dataDir, Folder), 0o700); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dataDir, Folder, outcomeName), o)
}

// ready makes the safety copy and settles the restored database.
func (p *plan) ready(ctx context.Context, o ApplyOptions) error {
	stage := filepath.Join(o.DataDir, p.Stage)
	if _, err := os.Stat(filepath.Join(stage, dbName)); err != nil {
		return errors.New("the unpacked backup is gone")
	}
	current := filepath.Join(o.DataDir, dbName)
	if _, err := os.Stat(current); errors.Is(err, fs.ErrNotExist) {
		current = "" // a new server
	} else if err != nil {
		return err
	}
	offsite := ""
	if current != "" {
		// The tables of both must be the same: bring this one up to date.
		st, err := store.Open(ctx, current, currentSealer(o.DataDir))
		if err != nil {
			return err
		}
		name, _ := st.Setting(ctx, "server_name")
		if offsite, err = st.OpenSetting(ctx, offsiteSecretKey); err != nil {
			o.Log.Warn("backup: the sign-in for the copies in another place is lost", "err", err)
		}
		if err := st.Close(); err != nil {
			return err
		}
		b, skipped, err := write(ctx, writeOptions{noAudio: true, dataDir: o.DataDir, kind: KindSafety, version: o.Version, serverName: name, now: o.Now,
			disk: ReadDisk, step: func(string, float64) {}})
		if err != nil {
			return fmt.Errorf("the safety copy could not be made: %w", err)
		}
		if len(skipped) > 0 {
			// The restore takes away everything that the safety copy should hold.
			_ = os.Remove(filepath.Join(o.DataDir, Folder, b.ID+FileExt))
			return wouldLose(skipped)
		}
		p.SafetyID = b.ID
		pruneSafety(filepath.Join(o.DataDir, Folder))
	}
	sealer, err := stagedSealer(o.DataDir, stage, p.KeyID)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, filepath.Join(stage, dbName), sealer)
	if err != nil {
		return err
	}
	err = st.SettleRestored(ctx, o.Now, p.DataDir, o.DataDir, current)
	if err == nil && current != "" {
		// It stays, as all that is about the copies does, but the key changes.
		err = st.SealSetting(ctx, offsiteSecretKey, offsite)
	}
	if err == nil && o.Settle != nil {
		err = o.Settle(ctx, st)
	}
	if err == nil {
		err = st.Checkpoint(ctx)
	}
	if cerr := st.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	here, err := contentFolders(o.DataDir)
	if err != nil {
		return err
	}
	there, err := contentFolders(stage)
	if err != nil {
		return err
	}
	p.Entries = append([]string{dbName}, there...)
	if _, err := os.Stat(filepath.Join(stage, keyName)); err == nil {
		p.Entries = append(p.Entries, keyName)
	}
	for _, f := range here {
		if !slices.Contains(there, f) && f != AudioFolder {
			p.Remove = append(p.Remove, f)
		}
	}
	p.Swapping = true
	return writeJSON(filepath.Join(o.DataDir, planName), p)
}

// wouldLose refuses a restore that would lose files.
func wouldLose(skipped []string) error {
	const most = 5
	names := strings.Join(skipped[:min(most, len(skipped))], ", ")
	if n := len(skipped) - most; n > 0 {
		names += fmt.Sprintf(" and %d more", n)
	}
	return fmt.Errorf("the safety copy could not read %s, and the restore would delete that. Let Acorn read it or move it away, then restore again", names)
}

func pruneSafety(dir string) {
	bs, _ := list(dir)
	n := 0
	for _, b := range bs {
		if b.Kind == KindSafety {
			if n++; n > KeepSafety {
				_ = os.Remove(filepath.Join(dir, b.ID+FileExt))
			}
		}
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// addFolders moves the folders in src that dst does not have.
func addFolders(src, dst string) error {
	des, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, d := range des {
		if to := filepath.Join(dst, d.Name()); !exists(to) {
			if err := os.Rename(filepath.Join(src, d.Name()), to); err != nil {
				return err
			}
		}
	}
	return nil
}

// swap moves the old data out and the new data in. Every step can be done
// again: what has moved already is recognised.
func (p *plan) swap(dataDir string) error {
	stage, old := filepath.Join(dataDir, p.Stage), filepath.Join(dataDir, p.Old)
	if err := os.MkdirAll(old, 0o700); err != nil {
		return err
	}
	// These belong to the old database; SQLite would mix them into the new one.
	for _, x := range []string{dbName + "-wal", dbName + "-shm"} {
		if src := filepath.Join(dataDir, x); exists(filepath.Join(stage, dbName)) && exists(src) {
			if err := os.Rename(src, filepath.Join(old, x)); err != nil {
				return err
			}
		}
	}
	for _, x := range p.Entries {
		src, dst := filepath.Join(stage, x), filepath.Join(dataDir, x)
		if !exists(src) {
			if exists(dst) {
				continue // moved before a crash
			}
			return fmt.Errorf("%s is missing", x)
		}
		if x == AudioFolder && exists(dst) {
			if err := addFolders(src, dst); err != nil {
				return err
			}
			continue
		}
		if exists(dst) {
			if err := os.Rename(dst, filepath.Join(old, x)); err != nil {
				return err
			}
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	for _, x := range p.Remove {
		if src := filepath.Join(dataDir, x); exists(src) {
			if err := os.Rename(src, filepath.Join(old, x)); err != nil {
				return err
			}
		}
	}
	return nil
}

// swapBack undoes a swap that failed on the way.
func (p *plan) swapBack(dataDir string) error {
	stage, old := filepath.Join(dataDir, p.Stage), filepath.Join(dataDir, p.Old)
	for _, x := range slices.Concat(p.Entries, p.Remove, []string{dbName + "-wal", dbName + "-shm"}) {
		cur, was := filepath.Join(dataDir, x), filepath.Join(old, x)
		// New data that moved in without old data leaves again.
		if slices.Contains(p.Entries, x) && exists(cur) && !exists(filepath.Join(stage, x)) {
			if err := os.Rename(cur, filepath.Join(stage, x)); err != nil {
				return err
			}
		}
		if exists(was) {
			if err := os.Rename(was, cur); err != nil {
				return err
			}
		}
	}
	return nil
}
