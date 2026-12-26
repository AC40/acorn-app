package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Upload stores a backup that comes from elsewhere. It counts against the
// limit like the others.
func (s *Service) Upload(ctx context.Context, r io.Reader) (Backup, error) {
	c, err := s.roomFor(ctx)
	if err != nil {
		return Backup{}, err
	}
	jctx, err := s.begin(ctx, JobUpload, "Receiving the backup")
	if err != nil {
		return Backup{}, err
	}
	defer s.end()
	b, err := s.receive(jctx, r, c.MaxBytes, 0, func(part string) (string, error) {
		return place(s.dir(), part, newID(KindUploaded, s.Now()))
	})
	if err == nil {
		s.prune(c, b.ID)
	}
	return b, err
}

// Unlock takes the password off a stored backup.
func (s *Service) Unlock(ctx context.Context, id, password string) (Backup, error) {
	p, err := s.Path(id)
	if err != nil {
		return Backup{}, err
	}
	b, err := describe(p)
	if err != nil || !b.Locked {
		return b, err
	}
	c, err := s.Settings(ctx)
	if err != nil {
		return b, err
	}
	jctx, err := s.begin(ctx, JobUpload, "Unlocking the backup")
	if err != nil {
		return b, err
	}
	defer s.end()
	f, err := os.Open(p)
	if err != nil {
		return b, err
	}
	defer f.Close()
	r, err := Decrypt(f, password)
	if err != nil {
		return b, err
	}
	open, err := s.receive(jctx, r, c.MaxBytes, b.Size, func(part string) (string, error) {
		if _, err := s.Path(id); err != nil { // deleted meanwhile
			return "", err
		}
		return p, os.Rename(part, p)
	})
	if errors.Is(err, ErrPassword) {
		return b, &Problem{"wrong_password", "The password does not fit this backup.", "Try again. Without the password nobody can open it, also not Acorn."}
	}
	return open, err
}

// untilDone is a reader that ends with its context.
type untilDone struct {
	ctx context.Context
	r   io.Reader
}

func (u untilDone) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.r.Read(p)
}

// receive writes a file beside the backups and checks that it is a backup.
// Then put gives it its place. freed is the size of the file that it replaces.
func (s *Service) receive(ctx context.Context, r io.Reader, limit, freed int64, put func(part string) (string, error)) (Backup, error) {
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
	fixed, err := s.fixed()
	if err != nil {
		return Backup{}, err
	}
	part := filepath.Join(tmp, "part")
	g := &guard{limit: limit, left: max(limit-fixed+freed, 0), disk: func() (Disk, error) { return s.Disk(s.DataDir) }}
	err = writeFile(part, g, func(w io.Writer) error {
		_, err := io.Copy(w, untilDone{ctx, r})
		return err
	})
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
		if err := verify(ctx, part); err != nil && ctx.Err() == nil {
			return b, &Problem{"damaged", "The backup is damaged or was not received completely.", "Send the file again."}
		}
	}
	if err := ctx.Err(); err != nil {
		return b, err
	}
	dst, err := put(part)
	if err != nil {
		return b, err
	}
	return describe(dst)
}
