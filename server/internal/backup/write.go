package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"acorn/internal/store"
	"acorn/internal/vault"
)

type writeOptions struct {
	dataDir, version, serverName string
	kind                         Kind
	now                          time.Time
	limit, left                  int64 // see guard
	noAudio                      bool
	disk                         func(string) (Disk, error)
	step                         func(string, float64)
}

// write makes a backup of a data folder. The server may be running or not.
// It returns the files and folders that it could not read.
func write(ctx context.Context, o writeOptions) (Backup, []string, error) {
	dir := filepath.Join(o.dataDir, Folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Backup{}, nil, fmt.Errorf("make the backup folder: %w", err)
	}
	_ = os.Chmod(dir, 0o700)
	sweepTemp(dir)
	tmp, err := os.MkdirTemp(dir, ".tmp-")
	if err != nil {
		return Backup{}, nil, err
	}
	defer os.RemoveAll(tmp)
	in, unread, err := o.gather(ctx, filepath.Join(tmp, dbName))
	if err != nil {
		return Backup{}, nil, err
	}
	part := filepath.Join(tmp, "part")
	var skipped []string
	g := &guard{limit: o.limit, left: o.left, disk: o.room}
	err = writeFile(part, g, func(w io.Writer) (err error) {
		skipped, err = writeArchive(ctx, w, in)
		return err
	})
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
	return b, append(unread, skipped...), err
}

func (o writeOptions) room() (Disk, error) { return o.disk(o.dataDir) }

// gather collects what one archive is made of: the database is copied to snap,
// the files are listed. unread are the folders that could not be read.
func (o writeOptions) gather(ctx context.Context, snap string) (in writeInput, unread []string, err error) {
	db := filepath.Join(o.dataDir, dbName)
	fi, err := os.Stat(db)
	if err != nil {
		return in, nil, fmt.Errorf("read the database: %w", err)
	}
	if d, err := o.room(); err == nil && d.Free < d.Reserve()+fi.Size()+guardEvery {
		return in, nil, diskFull(d)
	}
	// The database first: every file it names exists already then.
	o.step("Copying the database", 0)
	if err := store.Snapshot(ctx, db, snap); err != nil {
		return in, nil, err
	}
	totals, schema, err := store.CountFile(ctx, snap)
	if err != nil {
		return in, nil, fmt.Errorf("read the copy of the database: %w", err)
	}
	if fi, err = os.Stat(snap); err != nil {
		return in, nil, err
	}
	key, fromEnv, err := vault.CurrentKey(o.dataDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return in, nil, fmt.Errorf("read the master key: %w", err)
	}

	o.step("Looking through the files", 0)
	var leaveOut []string
	if o.noAudio {
		leaveOut = []string{AudioFolder}
	}
	files, bytes, unread, err := collect(ctx, o.dataDir, leaveOut...)
	if err != nil {
		return in, nil, err
	}
	bytes += fi.Size()
	count := 0
	for _, f := range files {
		if !f.info.IsDir() {
			count++
		}
	}
	host, _ := os.Hostname()
	in = writeInput{db: snap, files: files,
		manifest: Manifest{Format: formatVersion, CreatedAt: o.now, Kind: o.kind, ServerName: o.serverName, Hostname: host, Version: o.version,
			SchemaVersion: schema, DataDir: o.dataDir, Totals: totals, Files: count, Bytes: bytes,
			HasKey: len(key) > 0 && !fromEnv, KeyID: keyID(key)},
		progress: func(done int64) { o.step("Saving files", float64(done)/float64(max(bytes, 1))) }}
	if in.manifest.HasKey {
		in.key = key
	}
	return in, unread, nil
}

// writeFile makes a new private file through a guard and gets it safely onto
// the disk.
func writeFile(name string, g *guard, fill func(io.Writer) error) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	g.f, g.check = f, guardEvery
	err = fill(g)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// place moves a finished file to its name; a taken name gets a number.
func place(dir, part, id string) (string, error) {
	for i := 1; ; i++ {
		name := id
		if i > 1 {
			name = fmt.Sprintf("%s-%d", id, i)
		}
		dst := filepath.Join(dir, name+FileExt)
		if !exists(dst) {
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
