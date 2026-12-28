package backup

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"acorn/internal/events"
)

const (
	mb = 1 << 20
	gb = 1 << 30
)

type Disk struct {
	Total     int64  `json:"total"`
	Free      int64  `json:"free"`
	Level     string `json:"level"`
	WarnBelow int64  `json:"warnBelow"`
}

const (
	DiskOK       = "ok"
	DiskLow      = "low"
	DiskCritical = "critical"
)

func ReadDisk(dir string) (Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return Disk{}, err
	}
	bs := int64(st.Bsize)
	return grade(int64(st.Blocks)*bs, int64(st.Bavail)*bs), nil
}

func grade(total, free int64) Disk {
	warn := min(max(total/20, gb), 10*gb)
	d := Disk{Total: total, Free: free, WarnBelow: warn, Level: DiskOK}
	switch {
	case free < critical(warn):
		d.Level = DiskCritical
	case free < warn:
		d.Level = DiskLow
	}
	return d
}

func critical(warn int64) int64 { return max(warn/5, 500*mb) }

func (d Disk) Reserve() int64 { return critical(d.WarnBelow) }

type Part struct {
	Kind  string `json:"kind"`
	Bytes int64  `json:"bytes"`
}

func partOf(name string) string {
	switch name {
	case "acorn.db", "acorn.db-wal", "acorn.db-shm":
		return "database"
	case "bots", "shared", "uploads", "agents", "archive", "voice":
		return name
	case Folder, "backup":
		return "backups"
	}
	return "other"
}

func Usage(dataDir string) []Part {
	sizes := map[string]int64{}
	_ = filepath.WalkDir(dataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dataDir, p)
		top, _, _ := strings.Cut(rel, string(filepath.Separator))
		sizes[partOf(top)] += onDisk(fi)
		return nil
	})
	out := []Part{}
	for k, n := range sizes {
		if n > 0 {
			out = append(out, Part{k, n})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

func onDisk(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}
	return fi.Size()
}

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

type guard struct {
	f       *os.File
	limit   int64
	left    int64
	check   int64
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

type Storage struct {
	Disk  Disk   `json:"disk"`
	Parts []Part `json:"parts"`
}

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

func (s *Service) watchDisk(ctx context.Context, was string) string {
	d, err := s.Disk(s.DataDir)
	if err != nil {
		s.Log.Warn("backup: read the disk", "err", err)
		return was
	}
	if was != d.Level {
		s.Bus.Publish(events.TypeServerDisk, d)
	}
	told, err := s.Store.Setting(ctx, diskKey)
	if err != nil {
		s.Log.Error("backup: read the last disk warning", "err", err)
		return d.Level
	}
	switch {
	case d.Level == DiskCritical && told != DiskCritical:
		_ = s.Store.SetSetting(ctx, diskKey, DiskCritical)
		s.note(ctx, "The server's disk is almost full", fmt.Sprintf("Only %s are free. When it is full, bots cannot save anything and Acorn may stop. Settings › Storage shows what takes the room.", size(d.Free)))
	case d.Level == DiskLow && told == "":
		_ = s.Store.SetSetting(ctx, diskKey, DiskLow)
		s.note(ctx, "The server's disk is getting full", fmt.Sprintf("%s of %s are free. Settings › Storage shows what takes the room.", size(d.Free), size(d.Total)))
	case d.Free > d.WarnBelow+d.WarnBelow/4 && told != "":
		_ = s.Store.DeleteSetting(ctx, diskKey)
	}
	return d.Level
}
