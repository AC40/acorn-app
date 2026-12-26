package botlimits

import (
	"context"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"acorn/internal/domain"
)

// runDisk measures the folders of the bots, one at a time.
func (s *Service) runDisk(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, g := range s.list() {
			if s.diskDue(g, time.Now()) {
				s.checkDisk(ctx, g)
			}
		}
	}
}

// diskDue: often while a limit stops programs, seldom for the warning, and
// never when the bot ran nothing since. A large folder is measured less often.
func (s *Service) diskDue(g *group, now time.Time) bool {
	if g.id == groupReview {
		return false
	}
	s.mu.Lock()
	asked := now.Sub(s.asked) < time.Minute
	s.mu.Unlock()
	u := s.usage(g)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.disk < 0 {
		return true
	}
	wait := diskEvery
	switch {
	case *g.limits.DiskStop && *g.limits.Disk > 0:
		wait = diskHurry
	case asked:
		wait = diskOnAsk
	}
	return (u.Processes > 0 || g.used.After(g.diskAt)) && now.Sub(g.diskAt) > max(wait, 20*g.diskTook)
}

func (s *Service) checkDisk(ctx context.Context, g *group) {
	g.mu.Lock()
	dir, was, l := g.dir, g.disk, g.limits
	g.mu.Unlock()
	from := time.Now()
	n := folderSize(ctx, dir)
	if ctx.Err() != nil {
		return
	}
	g.mu.Lock()
	g.disk, g.diskAt, g.diskTook = n, time.Now(), time.Since(from)
	g.mu.Unlock()
	limit := *l.Disk
	// While it shrinks, the bot is tidying up.
	if limit > 0 && n > limit && *l.DiskStop && was >= 0 && n > was {
		if s.cg != nil {
			s.cg.kill(g.id)
		}
		s.w.kill(g.id)
		s.tell(ctx, g, reached{code: DiskStop, limit: limit})
	}
	if err := s.warnDisk(ctx, g, n, l); err != nil {
		s.cfg.Log.Warn("limits: keep in mind which users know about a full folder", "bot", g.id, "err", err)
	}
}

// warnDisk says once that a folder is too large. Who was warned is in the
// store, so that a restart does not say it again, and in the group: a disk
// that is full takes no such note.
func (s *Service) warnDisk(ctx context.Context, g *group, n int64, l domain.BotLimits) error {
	limit := *l.Disk
	ids, err := s.warned(ctx)
	if err != nil {
		return err
	}
	g.mu.Lock()
	known := g.warned || slices.Contains(ids, g.id)
	switch {
	case limit > 0 && n > limit:
		g.warned = true
	case n < limit/10*9:
		g.warned = false
	}
	now := g.warned
	g.mu.Unlock()
	switch {
	case now && !known:
		if !*l.DiskStop {
			s.tell(ctx, g, reached{code: OverDisk, limit: limit})
		}
		return s.setWarned(ctx, append(ids, g.id))
	case !now && known && n < limit/10*9:
		return s.setWarned(ctx, slices.DeleteFunc(ids, func(id string) bool { return id == g.id }))
	}
	return nil
}

// warned lists the bots whose user knows about a full folder.
func (s *Service) warned(ctx context.Context) ([]string, error) {
	var ids []string
	v, err := s.cfg.Store.Setting(ctx, warnedKey)
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), &ids)
	}
	return ids, err
}

func (s *Service) setWarned(ctx context.Context, ids []string) error {
	return s.cfg.Store.SetSetting(ctx, warnedKey, string(domain.MustJSON(domain.NonNil(ids))))
}

// folderSize is what a folder takes on the disk. Links are not followed.
func folderSize(ctx context.Context, dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				n += st.Blocks * 512
			}
		}
		return nil
	})
	return n
}
